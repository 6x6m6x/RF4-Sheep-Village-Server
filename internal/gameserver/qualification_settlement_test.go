package gameserver

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// 咬钩快照必须发生在 14/11 扣饵之前：天然饵子实例被 consumeHookedBait 删除后，
// 14/4 不能再按 BaitGUIDs 反查（旧实现会得到零值，天然饵/饵类/味型/尺寸全不计数）。
func TestQualificationBiteSnapshotSurvivesBaitConsumption(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hook := mountHookForBaitTest(t, s, rod.GUID, 0)
	_, baitChild := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)
	if gotRodType, _, _ := s.qualificationRod(t.Context(), rod.GUID); gotRodType != rodTypeTelescope {
		t.Fatalf("测试竿应为手竿(%d)，实得 %d", rodTypeTelescope, gotRodType)
	}

	fish := &RolledFish{
		FishGUID: newFishGUID(), Species: "crucian", Grade: 1,
		WeightG: 500, LengthM: .25, HookGUID: hook,
	}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.RigType, st.CastActive, st.InWater = 1, true, true
	st.CastTs = time.Now().Add(-20 * time.Second)
	st.CastM = 28.5
	st.Armed = fish
	st.persist.sessionID = sess.ID
	ticket := fishingTimerTicket{st.castGeneration, st.biteTicket}
	st.mu.Unlock()

	// 走真实咬钩路径产生 pending 鱼，验证生产代码在扣饵前写入快照。
	s.onRodBiteTimerTicket(uid, st, ticket)
	st.mu.Lock()
	pending := st.Pending
	st.mu.Unlock()
	if pending != fish {
		t.Fatalf("咬钩未生成 pending 鱼: %+v", pending)
	}
	if pending.QualBait.ID != "worm_01" || pending.QualBait.Cat != 27 {
		t.Fatalf("咬钩饵快照 = %+v，期望 worm_01/27", pending.QualBait)
	}
	if pending.CastM != 28.5 {
		t.Fatalf("咬钩抛投距离 = %g，期望本杆实际 28.5", pending.CastM)
	}
	nowNight := worldIsNight(time.Now().Unix())
	if pending.IsNight != nowNight {
		t.Fatalf("咬钩夜间标记 = %v，期望 %v", pending.IsNight, nowNight)
	}

	// 14/11 中鱼确认不再扣饵（扣饵挪到搏鱼终局，specs/changes/bait-consume-fight-end）：
	// 天然饵子实例仍挂在钩上，让客户端搏鱼 ctor 读到完整挂载态。
	hFishingHooked(miscCtx(sess, 14, 11, rigRequestTree(t, proto.Guid(rod.GUID))))
	if row, _ := db.GetItemByGUID(t.Context(), baitChild); row == nil {
		t.Fatal("14/11 中鱼确认不应扣饵，天然饵子实例应仍在钩上")
	}

	// 14/4 结算即搏鱼终局：终局扣饵删除子实例，结算仍按快照累计「使用天然饵」任务 4003。
	ctx14 := &Ctx{Sess: sess, Main: 14, Sub: 4, ExpectResponse: true, Log: logging.Discard()}
	if body, ok := s.fishingEndSettle(ctx14); !ok || len(body) == 0 {
		t.Fatalf("14/4 未处理: ok=%v bytes=%d", ok, len(body))
	}
	if row, _ := db.GetItemByGUID(t.Context(), baitChild); row != nil {
		t.Fatalf("14/4 终局扣饵后天然饵子实例应已删除: %+v", row)
	}
	states, err := db.QualificationStates(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(states[4003].Counted); got != 1 {
		t.Fatalf("4003 天然饵计数 = %d，期望 1（旧实现扣饵后反查 GUID 会得到 0）", got)
	}
}

func mustQualificationRod(t *testing.T, s *Server, rodGUID string) (int64, string, int64) {
	t.Helper()
	rodType, _, testMax := s.qualificationRod(t.Context(), rodGUID)
	return rodType, "", int64(testMax)
}

// 14/2 记录的是本杆实际落点，不是钓具理论最大距离。
func TestCastSnapshotsRequestedDistance(t *testing.T) {
	srv, db := newRigTestServer(t)
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	rod, err := srv.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(srv)
	fields := make([]proto.Field, 8)
	for i := range fields {
		fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
	}
	fields[0] = proto.Field{Op: "U32", Num: ptrU64(uint64(proto.F32Bits(5)))}
	tree := proto.Args524(proto.Guid(rod.GUID), proto.Obj("olieodeoaof", 0, fields...))
	c := &Ctx{Sess: sess, Main: 14, Sub: 2, Tree: tree,
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}
	if body, handled := hCast(c); !handled || len(body) == 0 {
		t.Fatalf("14/2 未处理: handled=%v len=%d", handled, len(body))
	}
	st := srv.stateFor(uid)
	st.mu.Lock()
	castM := st.CastM
	st.mu.Unlock()
	if castM != 5 {
		t.Fatalf("14/2 后 CastM = %g，期望本次实际落点 5（旧实现用钓具最大值）", castM)
	}
}

func TestWorldIsNightBoundaries(t *testing.T) {
	atHour := func(h int64) int64 { return worldDayEpochUnix + h*realSecPerGameHour }
	cases := map[int64]bool{0: true, 5: true, 6: false, 18: false, 19: true, 23: true}
	for hour, want := range cases {
		if got := worldIsNight(atHour(hour)); got != want {
			t.Fatalf("%02d:00 夜间 = %v，期望 %v", hour, got, want)
		}
	}
}

// 资格判定与经验/回执同事务：资格表写失败必须回滚整笔结算；重放从回执补发
// 本尾鱼的资格变化，但不会重复计数。
func TestQualificationSettlementAtomicAndReplayable(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{
		FishGUID: newFishGUID(), Species: "perch", Grade: 1, WeightG: 500, LengthM: .2,
		QualBait: qualificationBait{ID: "worm_01", Cat: 27},
	}
	ev := qualificationEvent{Kind: qevFishLanded, Species: fish.Species, WeightG: fish.WeightG, RodType: 1}

	// 资格表不可用时，整笔结算（含经验与回执）必须回滚。
	if _, err := db.SQL.ExecContext(ctx, `ALTER TABLE player_qualifications RENAME TO player_qualifications_bak`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settleCatchOnceWithQualification(ctx, uid, fish, 1, &ev); err == nil {
		t.Fatal("资格写入失败时结算应返回错误")
	}
	if _, err := db.SQL.ExecContext(ctx, `ALTER TABLE player_qualifications_bak RENAME TO player_qualifications`); err != nil {
		t.Fatal(err)
	}
	key := catchSettlementKey(uid, fish.FishGUID)
	if _, _, err := db.KVGet(ctx, key); err == nil {
		t.Fatal("资格写入失败后不应留下结算回执")
	}
	profile, err := db.EnsureProfile(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if profile.XP != 0 {
		t.Fatalf("资格写入失败后经验已入账: xp=%d", profile.XP)
	}

	// 重试成功后资格与回执同时提交。
	first, err := s.settleCatchOnceWithQualification(ctx, uid, fish, 1, &ev)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.qualChanges[1001].Counted) != 1 {
		t.Fatalf("首轮结算应写入 1001 进度，实得 %+v", first.qualChanges)
	}
	states, err := db.QualificationStates(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(states[1001].Counted); got != 1 {
		t.Fatalf("1001 进度 = %d，期望 1", got)
	}

	// 新进程重放同一尾鱼：返回回执里的资格变化，但计数不增加。
	fresh := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "replay"}}, logging.Discard(), nil)
	fresh.SetDB(db)
	replay, err := fresh.settleCatchOnceWithQualification(ctx, uid, fish, 1, &ev)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.replayed {
		t.Fatal("同一尾鱼第二次结算应走重放")
	}
	if len(replay.qualChanges[1001].Counted) != 1 {
		t.Fatalf("重放应从回执补发 1001 变化，实得 %+v", replay.qualChanges)
	}
	states, err = db.QualificationStates(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(states[1001].Counted); got != 1 {
		t.Fatalf("重放后 1001 进度 = %d，期望仍为 1", got)
	}
}

func catchSettlementKey(uid int64, fishGUID string) string {
	return fmt.Sprintf("catch-settlement:%d:%s", uid, strings.ToLower(fishGUID))
}

func qualificationMemberServer(t *testing.T) (*Server, int64) {
	t.Helper()
	srv, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE profile SET membership=1,membership_exp=? WHERE uid=?`, time.Now().Unix()+3600, uid); err != nil {
		t.Fatal(err)
	}
	return srv, uid
}

func TestQualification4402UsesSettledBaseXP(t *testing.T) {
	srv, uid := qualificationMemberServer(t)
	ctx := t.Context()
	// bream 官服锚：g3 c=1.4999（记录卡），g2 缺档=锚÷档乘 6.25=0.239984/g；会员加成翻倍。
	// 完成线 qBaseXPAtLeast(7000) → 用 30kg 让 base 过线覆盖 complete 分支。
	for _, tc := range []struct {
		weight, base, total int64
		complete            bool
	}{{10000, 2399, 4798, false}, {30000, 7199, 14398, true}} {
		fish := &RolledFish{FishGUID: newFishGUID(), Species: "bream", Grade: 2, WeightG: tc.weight, LocLevel: evLocBelaya}
		ev := qualificationEvent{Kind: qevFishLanded, CatchGUID: fish.FishGUID, Species: fish.Species, WeightG: fish.WeightG, RigType: 1, RodType: 3}
		result, err := srv.settleCatchOnceWithQualification(ctx, uid, fish, 1, &ev)
		if err != nil {
			t.Fatal(err)
		}
		if result.baseXP != tc.base || result.totalXP != tc.total {
			t.Fatalf("unexpected fixture XP: base=%d total=%d", result.baseXP, result.totalXP)
		}
		if complete := result.qualChanges[4402].CompletedTS > 0; complete != tc.complete {
			t.Fatalf("base XP %d, total XP %d: completed=%v", tc.base, tc.total, complete)
		}
		replay, err := srv.settleCatchOnceWithQualification(ctx, uid, fish, 1, &ev)
		if err != nil || !replay.replayed {
			t.Fatalf("settlement replay failed: %+v %v", replay, err)
		}
	}
}

func TestQualificationBaseXPThresholdsWithMembership(t *testing.T) {
	srv, uid := qualificationMemberServer(t)
	for _, tc := range []struct {
		id, rod, rig, threshold int64
	}{
		{5402, rodTypeMatch, 21, 10000},
		{6402, rodTypePicker, 12, 15000},
		{7302, rodTypeCarp, 24, 40000},
	} {
		t.Run(fmt.Sprint(tc.id), func(t *testing.T) {
			// 先结算差 1 点的鱼，再结算恰好达标的鱼。两次的会员总经验都超过门槛。
			for _, base := range []int64{tc.threshold - 1, tc.threshold} {
				weight := int64(math.Ceil(float64(base) / fishXPRateFor("bream", 2)))
				fish := &RolledFish{FishGUID: newFishGUID(), Species: "bream", Grade: 2, WeightG: weight, LocLevel: evLocBelaya}
				ev := qualificationEvent{
					Kind: qevFishLanded, CatchGUID: fish.FishGUID, Species: fish.Species, WeightG: weight,
					RodType: tc.rod, RigType: tc.rig, CastM: 30,
				}
				result, err := srv.settleCatchOnceWithQualification(t.Context(), uid, fish, tc.rig, &ev)
				if err != nil {
					t.Fatal(err)
				}
				if result.baseXP != base || result.totalXP != 2*base {
					t.Fatalf("结算经验不符，基础 %d，总计 %d，期望 %d/%d", result.baseXP, result.totalXP, base, 2*base)
				}
				st, advanced := result.qualChanges[tc.id]
				want := base == tc.threshold
				if advanced != want || (st.CompletedTS > 0) != want {
					t.Fatalf("基础经验 %d，总经验 %d，进度变化=%v，完成时间=%g", base, result.totalXP, advanced, st.CompletedTS)
				}
			}
		})
	}
}
