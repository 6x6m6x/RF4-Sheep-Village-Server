package gameserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

type dlineTestEnv struct {
	srv  *Server
	db   *store.DB
	sess *Session
}

func newDLineTestEnv(t *testing.T, uid int64) *dlineTestEnv {
	t.Helper()
	db := openMigratedTestDB(t)
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "dline"}}, logging.Discard(), nil)
	srv.SetDB(db)
	sess := &Session{ID: 1, Userid: uid, Srv: srv, log: logging.Discard()}
	return &dlineTestEnv{srv: srv, db: db, sess: sess}
}

func (e *dlineTestEnv) ctx(main, sub uint8, tree *proto.Value) *Ctx {
	return &Ctx{
		Sess: e.sess, Main: int(main), Sub: int(sub), Tree: tree,
		DecodeOK: tree != nil, ExpectResponse: true, Log: logging.Discard(),
	}
}

func (e *dlineTestEnv) invoke(t *testing.T, main, sub uint8, tree *proto.Value) *proto.Value {
	t.Helper()
	h := e.srv.dispatch.lookup(main, sub)
	if h == nil {
		t.Fatalf("handler %d/%d not registered", main, sub)
	}
	body, handled := h(e.ctx(main, sub, tree))
	if !handled {
		t.Fatalf("handler %d/%d not handled", main, sub)
	}
	v, n, err := proto.DecodeValue(body, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("decode %d/%d: %v", main, sub, err)
	}
	if n != len(body) {
		t.Fatalf("decode %d/%d consumed=%d len=%d", main, sub, n, len(body))
	}
	return v
}

func decodeWrappedBytes(t *testing.T, v *proto.Value) *proto.Value {
	t.Helper()
	if v.Kind != proto.KindBytes {
		t.Fatalf("expected bytes, got %s", v.Kind)
	}
	raw, err := hex.DecodeString(v.Hex)
	if err != nil {
		t.Fatal(err)
	}
	inner, _, err := proto.DecodeValue(raw, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("decode wrapped object: %v", err)
	}
	return inner
}

// singleListItem 断言响应是 args(code) 的单元素列表，并返回该元素。
func singleListItem(t *testing.T, v *proto.Value, code string) *proto.Value {
	t.Helper()
	if v.Kind != proto.KindArgs || v.Code == nil || *v.Code != code {
		t.Fatalf("expected args(%q), got kind=%s code=%v", code, v.Kind, v.Code)
	}
	if len(v.Items) != 1 {
		t.Fatalf("expected single item, got %d", len(v.Items))
	}
	return v.Items[0]
}

func TestAchievementsAndFishTrophiesAreDynamic(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 42)
	registerAchievementHandlers(env.srv.dispatch)
	ctx := context.Background()

	if err := env.db.UnlockAchievement(ctx, 42, 110, 0.75, 100); err != nil {
		t.Fatal(err)
	}
	v := env.invoke(t, 3, 3, nil)
	if v.Kind != proto.KindArgs || v.Code == nil || *v.Code != "114" || len(v.Items) != 130 {
		t.Fatalf("unexpected 3/3 shape: kind=%s code=%v len=%d", v.Kind, v.Code, len(v.Items))
	}
	var achieved *proto.Value
	for _, item := range v.Items {
		if item.Fields[0].Num != nil && *item.Fields[0].Num == 110 {
			achieved = item
			break
		}
	}
	if achieved == nil || achieved.Fields[1].Num == nil || *achieved.Fields[1].Num != 1 {
		t.Fatalf("achievement 110 state missing: %+v", achieved)
	}
	if achieved.Fields[2].Num == nil || proto.F32FromBits(uint32(*achieved.Fields[2].Num)) != 0.75 {
		t.Fatalf("progress=%v", achieved.Fields[2].Num)
	}
	if achieved.Fields[4].Num == nil || *achieved.Fields[4].Num != unixToFiletime100ns(100) {
		t.Fatalf("filetime=%v", achieved.Fields[4].Num)
	}

	for _, row := range []struct {
		fish     string
		weight   int64
		grade    int64
		locLevel string
	}{
		// 3/17 是「渔夫稀有鱼」陈列面板，只收上星（3）及以上；下面这条 grade 1 的
		// c.roach 必须被过滤掉，所以该鱼种在面板里只剩下 grade 3 的那尾。
		{"c.roach", 100, 1, "level_a"},
		{"c.roach", 300, 3, "level_a"},
		{"perch", 900, 3, "level_a"},
		{"pike", 500, 3, "level_b"},
	} {
		if err := env.db.CatchLogInsert(ctx, 42, "loc", row.weight, row.fish, row.fish, row.weight,
			0.3, "keep", "worm", row.grade, 10, 20, row.locLevel); err != nil {
			t.Fatal(err)
		}
	}
	v = env.invoke(t, 3, 17, nil)
	if v.Kind != proto.KindArgs || v.Code == nil || *v.Code != "132" || len(v.Items) != 2 {
		t.Fatalf("unexpected 3/17 shape: %+v", v)
	}
	if v.Items[0].Fields[0].Str == nil || *v.Items[0].Fields[0].Str != "level_a" {
		t.Fatalf("first trophy group=%+v", v.Items[0].Fields[0])
	}
	if v.Items[0].Fields[1].Val.Code == nil || *v.Items[0].Fields[1].Val.Code != "129" {
		t.Fatalf("fish card list container code=%v, want 129", v.Items[0].Fields[1].Val.Code)
	}
	cards := v.Items[0].Fields[1].Val.Items
	if len(cards) != 2 {
		t.Fatalf("level_a should contain one best card per fish: %+v", cards)
	}
	if cards[0].Fields[0].Str == nil || *cards[0].Fields[0].Str != "c.roach" || *cards[0].Fields[2].Num != 300 {
		t.Fatalf("c.roach best card=%+v", cards[0])
	}
	if cards[1].Fields[0].Str == nil || *cards[1].Fields[0].Str != "perch" || *cards[1].Fields[2].Num != 900 {
		t.Fatalf("perch card=%+v", cards[1])
	}
	if v.Items[1].Fields[0].Str == nil || *v.Items[1].Fields[0].Str != "level_b" {
		t.Fatalf("second trophy group=%+v", v.Items[1].Fields[0])
	}
}

func TestSocialHandlerRegistrations(t *testing.T) {
	d := NewDispatch(nil)
	registerHandlers(d)

	for _, tc := range []struct {
		sub  uint8
		want Handler
	}{
		{1, hSocialMove},
		{2, hSocialCurrent},
		{3, hSocialCurrent},
		{4, hSocialMembers},
		{10, hSocialPublic},
		{12, hU32ArrEmpty},
		{18, hSocialUserProfile},
		{19, hSocialUserCard},
		{20, hSocialMostExp},
		{21, hSocialAbsoluteRecords},
		{22, hSocialRecordFish},
		{24, hSocialNamedFish},
	} {
		got := d.lookup(24, tc.sub)
		if got == nil || reflect.ValueOf(got).Pointer() != reflect.ValueOf(tc.want).Pointer() {
			t.Errorf("24/%d handler = %p, want %p", tc.sub, got, tc.want)
		}
	}
}

func TestSocialHandlersUseRequestedUIDAndWater(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 100)
	registerSocialHandlers(env.srv.dispatch)
	ctx := context.Background()

	if _, err := env.db.EnsureProfile(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.EnsureProfile(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE profile SET name='target-player', level=37, region='CN' WHERE uid=200`); err != nil {
		t.Fatal(err)
	}

	v := env.invoke(t, 24, 18, proto.Args524(proto.U32(200)))
	card := decodeWrappedBytes(t, v)
	if card.Class != "feaidppnpch" ||
		card.Fields[0].Num == nil || *card.Fields[0].Num != 200 {
		t.Fatalf("24/18 card=%+v", card)
	}
	v = env.invoke(t, 24, 19, proto.Args524(proto.U32(200)))
	card = decodeWrappedBytes(t, v)
	if card.Class != "dgbmlekfpbg" || *card.Fields[0].Num != 200 ||
		card.Fields[1].Str == nil || *card.Fields[1].Str != "target-player" || *card.Fields[4].Num != 37 {
		t.Fatalf("24/19 card=%+v", card)
	}
	// 24/19.f5 与 307.f16 同字段：按稀有鱼种去重，而不是按稀有渔获条数。
	if err := env.db.CatchLogInsert(ctx, 200, "level_a", 1, "rare_a", "稀有 A", 900, 0.3, "keep", "worm", 3, 10, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, 200, "level_a", 1, "rare_a", "稀有 A", 950, 0.31, "keep", "worm", 3, 10, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, 200, "level_a", 1, "rare_b", "稀有 B", 1200, 0.35, "release", "worm", 4, 10, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	v = env.invoke(t, 24, 19, proto.Args524(proto.U32(200)))
	card = decodeWrappedBytes(t, v)
	if got := u32Of(card.Fields[5].Num); got != 2 {
		t.Fatalf("24/19.f5 should count 2 rare species, got %d", got)
	}

	if err := env.db.CatchLogInsert(ctx, 100, "level_a", 1, "c.roach", "蟑螂", 400, 0.2, "keep", "worm", 1, 5, 10, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, 100, "level_a", 2, "c.roach", "蟑螂", 800, 0.4, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	v = env.invoke(t, 24, 22, proto.Args524(proto.StrVal("level_a")))
	if v.Kind != proto.KindObj || v.Class != "kijhfkcpngc" || *v.Fields[1].Num != 800 {
		t.Fatalf("24/22 best=%+v", v)
	}
	v = env.invoke(t, 24, 22, proto.Args524(proto.StrVal("missing")))
	if v.Kind != proto.KindNull {
		t.Fatalf("24/22 missing should be null, got %s", v.Kind)
	}

	v = env.invoke(t, 24, 21, proto.Args524(proto.StrVal("absolute"), proto.U32(7), proto.StrVal("FULL"), proto.StrVal("zh-CN")))
	var board map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &board); err != nil {
		t.Fatal(err)
	}
	if board["id"] != "absolute" || board["type"] != "FULL" || board["locale"] != "zh-CN" {
		t.Fatalf("24/21 board=%v", board)
	}
	v = env.invoke(t, 24, 24, proto.Args524(proto.StrVal("level_x")))
	var named map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &named); err != nil {
		t.Fatal(err)
	}
	// 空水域也要返回官服完整 4 键，namedfish 是空数组而不是 null。
	arr, ok := named["namedfish"].([]any)
	if len(named) != 4 || named["success"] != true || named["placeid"] != "level_x" ||
		named["modified"] == nil || !ok || len(arr) != 0 {
		t.Fatalf("24/24 empty named=%v", named)
	}
}

func mustHex(t *testing.T, h string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestSocialUserCardAvatarURL 回归测试：24/19 资料卡 f2 必须下发 profile.avatar 中
// 后台设置的完整头像 URL；此前写死为 null 串，导致其他玩家显示默认头像。
func TestSocialUserCardAvatarURL(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 100)
	registerSocialHandlers(env.srv.dispatch)
	ctx := context.Background()

	if _, err := env.db.EnsureProfile(ctx, 200); err != nil {
		t.Fatal(err)
	}
	const avatarURL = "http://x/a.png"
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE profile SET avatar=? WHERE uid=200`, avatarURL); err != nil {
		t.Fatal(err)
	}

	v := env.invoke(t, 24, 19, proto.Args524(proto.U32(200)))
	card := decodeWrappedBytes(t, v)
	if card.Class != "dgbmlekfpbg" {
		t.Fatalf("24/19 card class=%q", card.Class)
	}
	if card.Fields[2].Str == nil || *card.Fields[2].Str != avatarURL {
		t.Fatalf("24/19.f2 avatar=%v，期望 %q", card.Fields[2].Str, avatarURL)
	}
}

func TestCompetitionHandlerLifecycleAndResults(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 1)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	v := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("Cup"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	if v.Class != "idmlhhjaepi" || v.Fields[0].Str == nil || v.Fields[3].Num == nil || *v.Fields[3].Num != uint64(store.CompetitionRegistration) {
		t.Fatalf("6/4 create=%+v", v)
	}
	compID := *v.Fields[0].Str
	list := env.invoke(t, 6, 1, nil)
	if list.Code == nil || *list.Code != "3" || len(list.Items) != 1 || *list.Items[0].Fields[0].Str != compID {
		t.Fatalf("6/1 list=%+v", list)
	}
	loaded := env.invoke(t, 6, 2, nil)
	if loaded.Class != "idmlhhjaepi" || *loaded.Fields[0].Str != compID {
		t.Fatalf("6/2 load=%+v", loaded)
	}
	env.sess.Userid = 2
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	c, err := env.db.GetCompetition(ctx, compID)
	if err != nil || len(c.Members) != 2 {
		t.Fatalf("idempotent join members=%d err=%v", len(c.Members), err)
	}
	env.invoke(t, 6, 10, proto.Args524(proto.StrVal(compID)))
	env.invoke(t, 6, 10, proto.Args524(proto.StrVal(compID)))
	env.invoke(t, 6, 12, proto.Args524(proto.StrVal(compID)))
	c, _ = env.db.GetCompetition(ctx, compID)
	if c.State != store.CompetitionRegistration {
		t.Fatalf("non-owner changed state to %d", c.State)
	}

	env.sess.Userid = 1
	env.invoke(t, 6, 12, proto.Args524(proto.StrVal(compID)))
	c, _ = env.db.GetCompetition(ctx, compID)
	if c.State != store.CompetitionRunning {
		t.Fatalf("owner start state=%d", c.State)
	}
	if err := env.db.CatchLogInsert(ctx, 1, "level_a", 1, "c.roach", "蟑螂", 500, 0.2, "keep", "worm", 1, 5, 10, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, 2, "level_a", 2, "perch", "鲈鱼", 900, 0.3, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	v = env.invoke(t, 6, 3, nil)
	if v.Class != "kabpkpdlcbc" || v.Fields[0].Val == nil || len(v.Fields[0].Val.Items) != 2 {
		t.Fatalf("6/3 result shape=%+v", v)
	}
	first := v.Fields[0].Val.Items[0]
	// 2026-11-27 有分数实包定案：f0=名次、f2=奖励数额（无奖池数据源填 0），
	// f5=uid。旧的 f2=重量 900 口径已废弃。
	if *first.Fields[0].Num != 1 || *first.Fields[5].Num != 2 || *first.Fields[2].Num != 0 {
		t.Fatalf("6/3 ranking first=%+v", first)
	}
}

// insertNamedFishCatchLog 写入一条明星居民钓获历史（00113 后权威数据源是
// star_resident_catch，不再是 catch_log 反推）。guid 即明星鱼 FishID；
// source=admin_record_restore 的后台虚拟纪录不落历史，保持"排除虚拟纪录"语义。
func insertNamedFishCatchLog(t *testing.T, db *store.DB, uid int64, guid string, ts float64,
	source, bait string, weightG int64, lengthM float64) {
	t.Helper()
	if source == "admin_record_restore" {
		return
	}
	_, err := db.SQL.ExecContext(context.Background(), `
		INSERT INTO star_resident_catch(fish_id,uid,caught_ts,weight_g,length_m,bait)
		VALUES(?,?,?,?,?,?)`, guid, uid, ts, weightG, lengthM, bait)
	if err != nil {
		t.Fatal(err)
	}
}

// TestSocialNamedFishOfficialWireFields 24/24 的 JSON 结构按官方抓包逐字段
// 断言：顶层 4 键 success/modified/placeid/namedfish；条目含
// id(GUID)/systemID/name/history；history 是数组，条目含
// id/catched/weight(公斤)/length(米)/baitID；catched 必须是钓获时刻而非命名时刻。
func TestSocialNamedFishOfficialWireFields(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := context.Background()
	const guid = "4a1b2c3d9e0f1a2b3c4d5e6f7a8b9c0d"
	const catchTS = 1700000000.0
	const nameTS = 1800000000.0
	if err := env.db.NamedFishInsert(ctx, &store.NamedFish{
		FishID: guid, Species: "chan_m", Name: "胖鲶", Owner: "阿海",
		Place: "level_016_yama", WeightG: 3235, LengthM: 0.655, Grade: 4, TS: nameTS, UID: 100,
	}); err != nil {
		t.Fatal(err)
	}
	insertNamedFishCatchLog(t, env.db, 100, guid, catchTS, "catch", "spinnerbaits_2238", 3235, 0.655)

	v := env.invoke(t, 24, 24, proto.Args524(proto.StrVal("level_016_yama")))
	var payload map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &payload); err != nil {
		t.Fatal(err)
	}
	// 官服实包顶层固定 4 键（2026-11-25 实抓；旧假设"只有 namedfish 一键"已被证伪）。
	if len(payload) != 4 {
		t.Fatalf("顶层应有 success/modified/placeid/namedfish 四个键，实得 %v", payload)
	}
	if payload["success"] != true {
		t.Fatalf("success 应为 true，实得 %v", payload["success"])
	}
	modified, ok := payload["modified"].(float64)
	if !ok || modified < 1700000000 || modified > float64(time.Now().Unix())+60 {
		t.Fatalf("modified 应为响应时刻 Unix 秒，实得 %v", payload["modified"])
	}
	if payload["placeid"] != "level_016_yama" {
		t.Fatalf("placeid 应回显请求水域，实得 %v", payload["placeid"])
	}
	arr, ok := payload["namedfish"].([]any)
	if !ok {
		t.Fatalf("namedfish 应是数组，实得 %T", payload["namedfish"])
	}
	if len(arr) != 1 {
		t.Fatalf("应返回 1 条命名鱼，实得 %d", len(arr))
	}
	entry, ok := arr[0].(map[string]any)
	if !ok {
		t.Fatalf("namedfish 元素应是对象，实得 %T", arr[0])
	}
	// id 是带连字符的 GUID。
	if entry["id"] != "4a1b2c3d-9e0f-1a2b-3c4d-5e6f7a8b9c0d" {
		t.Fatalf("id 应为 GUID 格式，实得 %v", entry["id"])
	}
	if entry["systemID"] != "chan_m" {
		t.Fatalf("systemID 应为鱼种 key，实得 %v", entry["systemID"])
	}
	if entry["name"] != "胖鲶" {
		t.Fatalf("name 应为自定义名，实得 %v", entry["name"])
	}
	hist, ok := entry["history"].([]any)
	if !ok {
		t.Fatalf("history 应是数组，实得 %T", entry["history"])
	}
	if len(hist) != 1 {
		t.Fatalf("history 应有 1 条，实得 %d", len(hist))
	}
	h, ok := hist[0].(map[string]any)
	if !ok {
		t.Fatalf("history 元素应是对象，实得 %T", hist[0])
	}
	if len(h) != 5 {
		t.Fatalf("history 条目应含 id/catched/weight/length/baitID 五个字段，实得 %v", h)
	}
	// history.id 是钓获玩家 UID（客户端据此显示是谁钓到/放生），不是
	// catch_log 的自增行号。
	if id, ok := h["id"].(float64); !ok || int64(id) != 100 {
		t.Fatalf("history.id 应为玩家 UID 100，实得 %v", h["id"])
	}
	// catched 是钓获时刻（Unix 秒），不是命名时刻。
	if int64(h["catched"].(float64)) != int64(catchTS) {
		t.Fatalf("catched 应为钓获时刻 %v，实得 %v", int64(catchTS), h["catched"])
	}
	if int64(h["catched"].(float64)) == int64(nameTS) {
		t.Fatalf("catched 错用了命名时刻")
	}
	// weight 是公斤（克重 3235 → 3.235 公斤）。
	if w, ok := h["weight"].(float64); !ok || w != 3.235 {
		t.Fatalf("weight 应为公斤 3.235，实得 %v", h["weight"])
	}
	// length 是米。
	if l, ok := h["length"].(float64); !ok || l != 0.655 {
		t.Fatalf("length 应为米 0.655，实得 %v", h["length"])
	}
	if h["baitID"] != "spinnerbaits_2238" {
		t.Fatalf("baitID 应来自 catch_log.bait，实得 %v", h["baitID"])
	}
}

// TestSocialNamedFishHistoryMultipleEntries history 是数组：命名鱼被不同
// 玩家钓到会累积多条记录，应按钓获时间升序全部下发。
func TestSocialNamedFishHistoryMultipleEntries(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := context.Background()
	const guid = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := env.db.NamedFishInsert(ctx, &store.NamedFish{
		FishID: guid, Species: "chan_m", Name: "众鱼", Owner: "阿海",
		Place: "level_016_yama", WeightG: 3235, LengthM: 0.655, Grade: 4, TS: 1800000000, UID: 100,
	}); err != nil {
		t.Fatal(err)
	}
	insertNamedFishCatchLog(t, env.db, 101, guid, 1700000300.0, "catch", "bait_c", 3300, 0.70)
	insertNamedFishCatchLog(t, env.db, 102, guid, 1700000100.0, "catch", "bait_a", 3000, 0.60)
	insertNamedFishCatchLog(t, env.db, 103, guid, 1700000200.0, "catch", "bait_b", 3100, 0.65)

	v := env.invoke(t, 24, 24, proto.Args524(proto.StrVal("level_016_yama")))
	var payload map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &payload); err != nil {
		t.Fatal(err)
	}
	arr := payload["namedfish"].([]any)
	entry := arr[0].(map[string]any)
	hist := entry["history"].([]any)
	if len(hist) != 3 {
		t.Fatalf("history 应有 3 条，实得 %d", len(hist))
	}
	want := []string{"bait_a", "bait_b", "bait_c"}
	for i, w := range want {
		h := hist[i].(map[string]any)
		if h["baitID"] != w {
			t.Fatalf("history[%d] 应为 %s（按钓获时间升序），实得 %v", i, w, h["baitID"])
		}
	}
}

// TestSocialNamedFishIgnoresVirtualRecords 关联 catch_log 时必须约束
// source：后台「恢复纪录」的虚拟纪录不该出现在捕钓历史里。
//
// 注意：其他玩家的同 GUID 记录**要**出现 —— 命名鱼是投放到水域里的公共
// 「明星居民」，任何玩家钓到都进它的捕钓历史。
func TestSocialNamedFishIgnoresVirtualRecords(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := context.Background()
	const guid = "cccccccccccccccccccccccccccccccc"
	if err := env.db.NamedFishInsert(ctx, &store.NamedFish{
		FishID: guid, Species: "chan_m", Name: "隔离", Owner: "阿海",
		Place: "level_016_yama", WeightG: 3235, LengthM: 0.655, Grade: 4, TS: 1800000000, UID: 100,
	}); err != nil {
		t.Fatal(err)
	}
	// 本玩家的真实钓获。
	insertNamedFishCatchLog(t, env.db, 100, guid, 1700000100.0, "catch", "bait_own", 1000, 0.50)
	// 别人的同 GUID 记录（公共明星居民，进历史）。
	insertNamedFishCatchLog(t, env.db, 999, guid, 1700000200.0, "catch", "bait_foreign", 2000, 0.90)
	// 本玩家的虚拟纪录（后台恢复纪录），不该出现。
	insertNamedFishCatchLog(t, env.db, 100, guid, 1700000300.0, "admin_record_restore", "bait_fake", 3000, 1.20)

	v := env.invoke(t, 24, 24, proto.Args524(proto.StrVal("level_016_yama")))
	var payload map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &payload); err != nil {
		t.Fatal(err)
	}
	arr := payload["namedfish"].([]any)
	entry := arr[0].(map[string]any)
	hist := entry["history"].([]any)
	if len(hist) != 2 {
		t.Fatalf("应保留两条真实钓获、排除虚拟纪录，实得 %d：%v", len(hist), hist)
	}
	// 每条历史都要带真实玩家 UID，客户端才能显示"谁钓到/放生"。
	wantUIDs := map[float64]bool{100: true, 999: true}
	for _, item := range hist {
		h := item.(map[string]any)
		if h["baitID"] == "bait_fake" {
			t.Fatalf("后台恢复纪录不该出现在捕钓历史里：%v", hist)
		}
		uid, ok := h["id"].(float64)
		if !ok || !wantUIDs[uid] {
			t.Fatalf("history.id 应为钓获玩家 UID(100/999)，实得 %v", h["id"])
		}
		delete(wantUIDs, uid)
	}
	if len(wantUIDs) != 0 {
		t.Fatalf("历史应覆盖两位玩家，缺失 %v", wantUIDs)
	}
}

// TestSocialNamedFishLegacyPlaceStillVisible 旧口径的命名鱼（place 存
// 客户端场景名）在按 level key 查询时也要能返回，否则升级前的命名鱼会
// 在明星居民面板上消失。
func TestSocialNamedFishLegacyPlaceStillVisible(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := context.Background()
	if err := env.db.NamedFishInsert(ctx, &store.NamedFish{
		FishID: "dddddddddddddddddddddddddddddddd", Species: "chan_m", Name: "老鱼",
		Owner: "老王", Place: "loc16_31", WeightG: 3235, LengthM: 0.655, Grade: 4, TS: 1700000000, UID: 100,
	}); err != nil {
		t.Fatal(err)
	}
	v := env.invoke(t, 24, 24, proto.Args524(proto.StrVal("level_016_yama")))
	var payload map[string]any
	if err := json.Unmarshal(mustHex(t, v.Hex), &payload); err != nil {
		t.Fatal(err)
	}
	arr := payload["namedfish"].([]any)
	if len(arr) != 1 {
		t.Fatalf("旧 place 的命名鱼应仍能查到，实得 %d 条", len(arr))
	}
	entry := arr[0].(map[string]any)
	if entry["name"] != "老鱼" {
		t.Fatalf("应返回旧记录，实得 %v", entry["name"])
	}
}

func TestAvatarRelativePathBecomesAbsoluteURL(t *testing.T) {
	for _, tc := range []struct{ raw, base, want string }{
		{"/avatars/1000003-abc.png", "https://api.rf4game.ru", "https://api.rf4game.ru/avatars/1000003-abc.png"},
		{"/avatars/1000003-abc.png", "http://127.0.0.1:7515/", "http://127.0.0.1:7515/avatars/1000003-abc.png"},
		{"http://x/a.png", "https://api.rf4game.ru", "http://x/a.png"},
		{"", "https://api.rf4game.ru", ""},
	} {
		if got := publicAvatarURL(tc.raw, tc.base); got != tc.want {
			t.Fatalf("publicAvatarURL(%q,%q)=%q want %q", tc.raw, tc.base, got, tc.want)
		}
	}
}

func TestProfile307F9AvatarURL(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := context.Background()
	uid := int64(101)
	if _, err := env.db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE profile SET avatar='/avatars/101-test.png' WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	env.srv.cfg.AvatarBaseURL = "https://api.rf4game.ru"
	p, err := env.srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if p.Fields[9].Str == nil || *p.Fields[9].Str != "https://api.rf4game.ru/avatars/101-test.png" {
		t.Fatalf("307.f9 avatar=%v", p.Fields[9].Str)
	}
}

func TestAvatarURLForGlobalFallback(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	const base = "http://26.218.106.164:7515"
	const global = base + "/avatars/avatar.png"
	env.srv.cfg.AvatarBaseURL = base
	env.srv.cfg.AvatarURL = global
	if got := env.srv.avatarURLFor(""); got != global {
		t.Fatalf("全局头像回退=%q want %q", got, global)
	}
	if got := env.srv.avatarURLFor("/avatars/101-test.png"); got != base+"/avatars/101-test.png" {
		t.Fatalf("玩家头像优先=%q", got)
	}
	env.srv.cfg.AvatarURL = ""
	if got, want := env.srv.avatarURLFor(""), base+defaultAvatarPath; got != want {
		t.Fatalf("未设置头像应回退内置默认=%q want %q", got, want)
	}
}
