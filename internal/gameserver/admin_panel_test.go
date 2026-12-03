package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"rf4server/internal/store"
	"rf4server/internal/tunnel"
)

func TestAdminCommandsModifyItemsAndKeepnet(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	it, err := srv.CreateItem(ctx, uid, "worm_01", "backpack", 3)
	if err != nil {
		t.Fatal(err)
	}
	srv.execAdminCmd(&AdminCommand{Op: "delete_item", UID: uid, GUIDs: []string{it.GUID}})
	if row, _ := db.GetItemByGUID(ctx, it.GUID); row != nil {
		t.Fatalf("后台删除物品失败: %+v", row)
	}

	srv.execAdminCmd(&AdminCommand{Op: "add_keepnet", UID: uid, Keepnet: &store.KeepnetEntry{
		Species: "c.roach", WeightG: 680, Cat: 3, KeepLoc: "loc1_02",
		KeepLevel: "level_001_lake", KeepBait: "worm_01",
	}})
	list, err := db.KeepnetList(ctx, uid)
	if err != nil || len(list) != 1 {
		t.Fatalf("后台加护网失败: n=%d err=%v", len(list), err)
	}
	guid := list[0].EchoGUID
	if len(guid) != 32 || list[0].LengthM <= 0 {
		t.Fatalf("后台护网页 GUID/体长非法: %+v", list[0])
	}
	srv.execAdminCmd(&AdminCommand{Op: "delete_keepnet", UID: uid, KeepnetGUIDs: []string{guid}})
	if list, _ = db.KeepnetList(ctx, uid); len(list) != 0 {
		t.Fatalf("后台删护网失败: %+v", list)
	}
}

func TestAdminDeleteProfileCommand(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000003)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 受理审计：gameserver 删除成功后写完成审计，按受理数去重。
	if err := db.AuditLogWrite(ctx, "admin", "delete_player", strconv.FormatInt(uid, 10), "player"); err != nil {
		t.Fatal(err)
	}
	// 注册一个在线会话：execAdminCmd 必须先关闭会话再删档案。
	// Close 会回写欢乐时光/酒兴/钓鱼游等玩家行，顺序反了会把数据写回来。
	sess := newSession(srv, 903, "admin-delete", uid, nil)
	srv.sessions[sess.ID] = sess
	// 模拟旧档案在进程内的钓鱼/地图缓存；删除后必须清掉，不能留给重登的新档。
	srv.fishMu.Lock()
	srv.fishStates[uid] = map[string]*FishState{"old-rod": srv.newFishState(uid, nil)}
	srv.heldFishingRods[uid] = "old-rod"
	srv.fishMu.Unlock()
	srv.setLevel(uid, "level_old_place")
	// 会话语义相关行先落库：Close 会回写欢乐时光/酒兴/钓鱼游。顺序反了
	// （先删档案再关会话）时这些写入会把刚删的数据重新插回来，下面的
	// COUNT=0 断言必须变红。
	for _, q := range []string{
		`INSERT INTO happy_hour_state(uid,local_day,last_tick,active) VALUES(?,'2026-12-03',1,1)`,
		`INSERT INTO drink_bonus_clock(uid,owner,last_tick,online) VALUES(?,'run',1,1)`,
		`INSERT INTO drink_bonus_effect(uid,category,remaining_millis,duration_millis) VALUES(?,'wine',60000,120000)`,
		`INSERT INTO trip_state(uid,place,remaining_sec,last_consume_ts,updated_ts) VALUES(?,'loc1_02',60,1,1)`,
		`INSERT INTO trip_grant(uid,place,guid,item_id,recalled,granted_ts) VALUES(?,'loc1_02','grant-x','rod_1',0,1)`,
	} {
		if _, err := db.SQL.Exec(q, uid); err != nil {
			t.Fatalf("预置会话回写行失败: %v", err)
		}
	}

	srv.execAdminCmd(&AdminCommand{Op: "delete_profile", UID: uid, Admin: "admin"})
	if !sess.Closed() {
		t.Fatal("delete_profile 未关闭目标玩家的在线会话")
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("delete_profile 指令未删除玩家档案")
	}
	var tombstone int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM kv WHERE k=?`, store.PlayerDeletedKey(uid)).Scan(&tombstone); err != nil {
		t.Fatal(err)
	}
	if tombstone != 1 {
		t.Fatalf("删除后应留下墓碑，实得 %d", tombstone)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureProfileTx(ctx, tx, uid); !errors.Is(err, store.ErrPlayerDeleted) {
		_ = tx.Rollback()
		t.Fatalf("墓碑存在时在途经济请求应被拒绝，实得 %v", err)
	}
	_ = tx.Rollback()
	if _, ok := srv.fishStates[uid]; ok {
		t.Fatal("删除后旧 fishStates 未清理")
	}
	if _, ok := srv.heldFishingRods[uid]; ok {
		t.Fatal("删除后旧 heldFishingRods 未清理")
	}
	if lvl, ok := srv.levelByUID(uid); ok {
		t.Fatalf("删除后旧地图缓存未清理: %s", lvl)
	}
	var done int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='delete_player_done' AND target=?`,
		strconv.FormatInt(uid, 10)).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if done != 1 {
		t.Fatalf("删除成功后应写 1 条完成审计，实得 %d", done)
	}
	// 先关会话再删：Close 的回写行必须全部随删除消失。
	for _, table := range []string{"happy_hour_state", "drink_bonus_clock", "drink_bonus_effect", "trip_state", "trip_grant"} {
		var n int
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE uid=?`, uid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("删除后 %s 应清空（会话回写被写回？），实得 %d 行", table, n)
		}
	}
}

// TestAdminDeleteProfileRetriesOnce 覆盖删除执行失败后的重试：
// QueuePop 已出队，瞬时失败必须重新入队一次，成功后仍写完成审计。
func TestAdminDeleteProfileRetriesOnce(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000006)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.AuditLogWrite(ctx, "admin", "delete_player", strconv.FormatInt(uid, 10), "player"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_delete_profile BEFORE DELETE ON profile
		BEGIN SELECT RAISE(ABORT,'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	srv.execAdminCmd(&AdminCommand{Op: "delete_profile", UID: uid, Admin: "admin"})
	if _, err := db.GetProfile(ctx, uid); err != nil {
		t.Fatalf("第一次失败不应删除档案: %v", err)
	}
	raw, ok, err := db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("删除失败后应重新入队: ok=%v err=%v", ok, err)
	}
	var retry AdminCommand
	if err := json.Unmarshal([]byte(raw), &retry); err != nil {
		t.Fatal(err)
	}
	if retry.Op != "delete_profile" || retry.UID != uid || retry.Attempt != 1 {
		t.Fatalf("重试指令不符: %+v", retry)
	}
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_delete_profile`); err != nil {
		t.Fatal(err)
	}
	srv.execAdminCmd(&retry)
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("重试成功后档案应已删除")
	}
	var done int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='delete_player_done' AND target=?`,
		strconv.FormatInt(uid, 10)).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if done != 1 {
		t.Fatalf("重试成功后应写 1 条完成审计，实得 %d", done)
	}
}

// TestOpenSessionReconnectRebuildsDeletedProfile 覆盖重连兜底：档案被删后
// 旧 token 以重连方式接入时，必须清掉旧进程内状态并建立全新档案。
func TestOpenSessionReconnectRebuildsDeletedProfile(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000004)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	srv.fishMu.Lock()
	srv.fishStates[uid] = map[string]*FishState{"old-rod": srv.newFishState(uid, nil)}
	srv.heldFishingRods[uid] = "old-rod"
	srv.fishMu.Unlock()
	srv.setLevel(uid, "level_old_place")

	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(tunnel.OpenPayload{Token: "reconnect-deleted", Userid: uid, Reconnect: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.openSession(nil, 904, payload)
	if sess := srv.byID(904); sess != nil {
		sess.Close("test")
	}

	if _, err := db.GetProfile(ctx, uid); err != nil {
		t.Fatalf("重连后未建立新档案: %v", err)
	}
	srv.fishMu.Lock()
	_, oldFish := srv.fishStates[uid]["old-rod"]
	oldRod := srv.heldFishingRods[uid] == "old-rod"
	srv.fishMu.Unlock()
	if oldFish || oldRod {
		t.Fatal("重连建号前未清理旧钓鱼状态")
	}
	if lvl, ok := srv.levelByUID(uid); ok && lvl == "level_old_place" {
		t.Fatalf("重连建号前未清理旧地图缓存: %s", lvl)
	}
}

// TestOpenSessionNewLoginAfterDeleteClearsCaches 覆盖删除后拿到新 token 的
// 新连接分支：同样必须先清旧 uid 的进程内状态，再建全新档案。
func TestOpenSessionNewLoginAfterDeleteClearsCaches(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000005)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	srv.fishMu.Lock()
	srv.fishStates[uid] = map[string]*FishState{"old-rod": srv.newFishState(uid, nil)}
	srv.heldFishingRods[uid] = "old-rod"
	srv.fishMu.Unlock()
	srv.setLevel(uid, "level_old_place")

	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(tunnel.OpenPayload{Token: "new-login-deleted", Userid: uid})
	if err != nil {
		t.Fatal(err)
	}
	srv.openSession(nil, 905, payload)
	if sess := srv.byID(905); sess != nil {
		sess.Close("test")
	}

	if _, err := db.GetProfile(ctx, uid); err != nil {
		t.Fatalf("新登录后未建立新档案: %v", err)
	}
	srv.fishMu.Lock()
	_, oldFish := srv.fishStates[uid]["old-rod"]
	oldRod := srv.heldFishingRods[uid] == "old-rod"
	srv.fishMu.Unlock()
	if oldFish || oldRod {
		t.Fatal("新登录建号前未清理旧钓鱼状态")
	}
	if lvl, ok := srv.levelByUID(uid); ok && lvl == "level_old_place" {
		t.Fatalf("新登录建号前未清理旧地图缓存: %s", lvl)
	}
}

func TestAdminFishConfigChangesRollAndBite(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const level = "level_admin_test"
	const loc = "loc_admin_test"
	if _, err := db.SQL.Exec(`INSERT INTO loc_alias(alias,loc,note) VALUES(?,?,?)`, level, loc, "admin test"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ key, name string }{{"c.roach", "蟑螂"}, {"perch", "鲈鱼"}} {
		if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO loc_fish(loc,fish_key,name_zh,catches) VALUES(?,?,?,?)`,
			loc, f.key, f.name, 100); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES(?,?,?,1,1)`,
			loc, f.key, f.name); err != nil {
			t.Fatal(err)
		}
	}
	cfg := store.FishConfigSave{
		Area: loc,
		Setting: store.FishBiteSetting{
			BiteProbability: 0.35, BiteDelayFixed: 1.25, BiteDelayScale: 0.8,
			BiteDelayMax: 9, BiteDelayLureMax: 4,
		},
		Fish: []store.FishConfigRow{
			{FishKey: "c.roach", Weight: 0, Enabled: false},
			{FishKey: "perch", Weight: 5, Enabled: true},
		},
	}
	if err := db.SaveAdminFishConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		f := srv.rollFishFromDB(level, "worm_01")
		if f == nil || f.Species != "perch" {
			t.Fatalf("鱼口覆盖后应只 roll 出 perch，实测 %+v", f)
		}
	}
	if got := srv.biteProbabilityForLoc(level); got != 0.35 {
		t.Fatalf("水域上鱼概率=%v，期望 0.35", got)
	}
	st := &FishState{Loc: level, RigType: 1}
	if got := srv.biteDelay(st, neutralFishingSkillBonus()); got != 1.25 {
		t.Fatalf("水域固定发鱼延迟=%v，期望 1.25", got)
	}
}
