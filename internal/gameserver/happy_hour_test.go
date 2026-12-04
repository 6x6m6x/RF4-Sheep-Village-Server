package gameserver

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func grantHappyHourTestProfile(t *testing.T, db *store.DB, uid int64) {
	t.Helper()
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,membership) VALUES(?,'player',?)
		ON CONFLICT(uid) DO UPDATE SET membership=?,membership_exp=0`,
		uid, store.HappyHourUnlimited, store.HappyHourUnlimited); err != nil {
		t.Fatal(err)
	}
}

func registerHappyHourTestSession(t *testing.T, s *Server, sid uint64) *Session {
	t.Helper()
	addFishingRecoverySession(s, 1000001, sid)
	sess := s.byID(sid)
	gsSessionsActive.Add(1)
	t.Cleanup(func() { sess.Close("test_finished") })
	return sess
}

func TestHappyHourXPAddsToBaseAndReplaysOnce(t *testing.T) {
	s, db := newProgressSrv(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	st := s.stateFor(uid)
	f := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2, WeightG: 642, HappyHour: true, HappyHourKnown: true}
	r, err := s.settleCatchOnce(ctx, uid, f, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := r.baseXP + int64(math.Round(float64(r.baseXP)*.5))
	if r.totalXP != want || len(r.bonuses) != 1 || r.bonuses[0].Kind != 57 {
		t.Fatalf("breakdown %+v", r)
	}
	entry := s.buildSettle813(ctx, uid, f, r).Field(8).Val.Field(6).Val.ArgItem(0)
	if u32Of(entry.Field(4).Num) != 57 {
		t.Fatalf("native happy-hour entry %+v", entry)
	}
	replayed, err := s.settleCatchOnce(ctx, uid, f, 1)
	if err != nil || !replayed.replayed || replayed.totalXP != want {
		t.Fatalf("replay %+v %v", replayed, err)
	}
	p, err := db.GetProfile(ctx, uid)
	if err != nil || p.XP != want {
		t.Fatalf("duplicate XP %+v %v", p, err)
	}
	second := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2, WeightG: 642, HappyHour: true, HappyHourKnown: true}
	st.mu.Lock()
	st.Pending = second
	st.mu.Unlock()
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_happy_settlement BEFORE UPDATE ON profile
		BEGIN SELECT RAISE(ABORT,'test settlement failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.settleCatchOnce(ctx, uid, second, 1); err == nil {
		t.Fatal("failed settlement did not roll back")
	}
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_happy_settlement`); err != nil {
		t.Fatal(err)
	}
	fresh := newFishingRecoveryServer(t, db)
	saved := fresh.fishingState(uid).Pending
	if saved == nil || !saved.HappyHourKnown || !saved.HappyHour {
		t.Fatalf("happy qualification lost on restart: %+v", saved)
	}
	retry, err := fresh.settleCatchOnce(ctx, uid, saved, 1)
	if err != nil || retry.totalXP != want || len(retry.bonuses) != 1 {
		t.Fatalf("retry lost original bonus: %+v %v", retry, err)
	}
}

func TestHappyHourLowBaitInterestAtDefaultWaterProbability(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	setBaitRuleSwitch(t, s, "1")
	ctx, now := context.Background(), time.Now()
	if _, err := db.SQL.Exec(`INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
 VALUES('rules-test','c.roach',1,1,'test',0),('rules-test','frog',0,0,'test',0)`); err != nil {
		t.Fatal(err)
	}
	if got := s.biteProbabilityForLoc("level_900_rules"); got != 1 {
		t.Fatalf("default water probability=%v", got)
	}
	keys, weights := s.filterFishBaitSet("rules-test", []string{"rule_other"}, []string{"c.roach"}, []float64{1}, now)
	if len(keys) != 1 {
		t.Fatal("low-interest bait unexpectedly excluded")
	}
	interest := weights[0] / maxBaitPreference
	if interest <= 0 || interest >= .1 {
		t.Fatalf("expected low interest, got %v", interest)
	}
	c := fishRollContext{baits: []string{"rule_other"}, now: now, biteRoll: func() float64 { return interest * 1.05 }}
	if fish := s.rollFishForRig(ctx, 1000001, "", "level_900_rules", "rule_other", neutralFishingSkillBonus(), c); fish != nil {
		t.Fatal("inactive hour accepted the injected low-interest roll")
	}
	c.happyBite = .1
	if fish := s.rollFishForRig(ctx, 1000001, "", "level_900_rules", "rule_other", neutralFishingSkillBonus(), c); fish == nil || fish.Species != "c.roach" {
		t.Fatalf("active hour did not reach final bait gate: %+v", fish)
	}
	c.baits = []string{"rule_lure"}
	if fish := s.rollFishForRig(ctx, 1000001, "", "level_900_rules", "rule_lure", neutralFishingSkillBonus(), c); fish != nil {
		t.Fatal("happy hour bypassed explicit forbidden bait")
	}
	if happyHourBiteChance(.1, .1) != .1 || happyHourBiteChance(0, .1) != 0 {
		t.Fatal("happy hour exceeded low-interest limit or enabled forbidden bait")
	}
}

func TestHappyHourProficiencyChanceAndPermanentCap(t *testing.T) {
	for _, tc := range []struct {
		current, roll float64
		want          bool
	}{{0, .94, true}, {0, .96, false}, {50, .35, true}, {50, .38, false}, {100, 0, false}} {
		gain := fishingProficiencyGainForRoll(tc.current, happyHourProficiencyRoll(tc.current, tc.roll, true), 0)
		if (gain > 0) != tc.want {
			t.Fatalf("current=%v roll=%v gain=%v", tc.current, tc.roll, gain)
		}
		if got := happyHourProficiencyRoll(tc.current, tc.roll, false); got != tc.roll {
			t.Fatal("inactive hour changed proficiency roll")
		}
	}
}

func TestHappyHourStartsOnActionAndCloseFence(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	grantHappyHourTestProfile(t, db, uid)
	sess := registerHappyHourTestSession(t, s, 828)
	now := time.Now()
	if r := sess.updateHappyHour(now, false); r.Started || r.Active {
		t.Fatal("idle session activated happy hour")
	}
	if r := sess.startHappyHour(now); !r.Started || !r.Active {
		t.Fatal("first action did not activate happy hour")
	}
	if r := sess.updateHappyHour(now.Add(10*time.Second), false); r.RemainingSeconds != store.HappyHourDefaultDailyMinutes*60-10 {
		t.Fatalf("daily quota not consumed: %+v", r)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() { defer wg.Done(); sess.updateHappyHour(now.Add(11*time.Second), false) }()
	}
	sess.Close("happy-hour-test")
	wg.Wait()
	var active bool
	if err := db.SQL.QueryRowContext(ctx, `SELECT active FROM happy_hour_state WHERE uid=?`, uid).Scan(&active); err != nil || active {
		t.Fatalf("closed session resumed happy time: %v %v", active, err)
	}
}

func TestHappyHourBiteQualificationPersistsBeforeFailedPush(t *testing.T) {
	s, db := newRigTestServer(t)
	const uid = int64(1000001)
	grantHappyHourTestProfile(t, db, uid)
	rod := baitTestRod(t, s)
	baitTestMount(t, s, rod, "worm_01", 2, 350)
	sess := registerHappyHourTestSession(t, s, 829)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2, WeightG: 642}
	st := s.fishingState(uid)
	st.mu.Lock()
	st.GearGuid = rod
	st.CastActive, st.InWater = true, true
	st.Resolved = false
	st.CastTs = time.Now().Add(-time.Minute)
	st.Armed = fish
	st.mu.Unlock()
	sess.startHappyHour(time.Now())
	s.onBiteTimer(sess.Userid)
	st.mu.Lock()
	if st.Pending != fish || !fish.HappyHour || !fish.HappyHourKnown {
		t.Errorf("bite qualification missing: %+v", st.Pending)
	}
	st.mu.Unlock()
	saved, err := db.LoadFishingState(context.Background(), uid)
	if err != nil || saved == nil || saved.Pending == nil || !saved.Pending.HappyHourKnown || !saved.Pending.HappyHour {
		t.Fatalf("qualification not persisted: %+v %v", saved, err)
	}
	restored := rolledFishFromStore(saved.Pending)
	if restored.FishGUID != fish.FishGUID || !restored.HappyHour || !restored.HappyHourKnown {
		t.Fatal("recovery changed original qualification")
	}
}

func TestProfile307HappyHourState(t *testing.T) {
	db := connectTestDB(t)
	srv := NewServerForGearTest(t, db)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	setMembership := func(kind, exp int64) {
		t.Helper()
		if _, err := db.SQL.Exec(`UPDATE profile SET membership=?,membership_exp=? WHERE uid=?`, kind, exp, uid); err != nil {
			t.Fatal(err)
		}
	}
	clear := func() {
		t.Helper()
		if _, err := db.SQL.Exec(`DELETE FROM happy_hour_state WHERE uid=?`, uid); err != nil {
			t.Fatal(err)
		}
	}
	start := func() {
		t.Helper()
		if _, err := db.AdvanceHappyHour(ctx, uid, "test", time.Now(), true, true, true, 0); err != nil {
			t.Fatal(err)
		}
	}
	build := func(wNow int64) (state, minutes uint32, end uint64) {
		t.Helper()
		p, err := srv.BuildProfile307W(ctx, uid, wNow)
		if err != nil {
			t.Fatal(err)
		}
		f24 := p.Fields[24].Val
		return u32Of(f24.Field(0).Num), u32Of(f24.Field(1).Num), u64Of(f24.Field(2).Num)
	}

	setMembership(store.HappyHourNone, 0)
	if state, minutes, end := build(0); state != 0 || minutes != 0 || end != pass745F2 {
		t.Fatalf("非会员 f24=%d/%d/%d", state, minutes, end)
	}

	clear()
	setMembership(store.HappyHourUnlimited, 0)
	if state, minutes, end := build(0); state != 1 || minutes != 0 || end != pass745F2 {
		t.Fatalf("永久会员就绪 f24=%d/%d/%d", state, minutes, end)
	}
	start()
	if state, minutes, end := build(0); state != 3 || minutes != 60*24 || end != pass745F2 {
		t.Fatalf("永久会员激活 f24=%d/%d/%d", state, minutes, end)
	}

	clear()
	exp := time.Now().Unix() + 7200
	setMembership(store.HappyHourLimited, exp)
	const wNow = 1000
	if state, minutes, end := build(wNow); state != 1 || minutes != 0 || end != pass745F2 {
		t.Fatalf("限时会员就绪 f24=%d/%d/%d", state, minutes, end)
	}
	start()
	state, minutes, end := build(wNow)
	if state != 3 || minutes != wNow+60*24 {
		t.Fatalf("限时会员激活 f24=%d/%d/%d", state, minutes, end)
	}
	if end != uint64(proto.UnixToFiletime(exp)) {
		t.Fatalf("限时会员 f2=%d 期望 %d", end, proto.UnixToFiletime(exp))
	}

	clear()
	if err := db.TunableSet(ctx, "happy_hour_enabled", "0", "test"); err != nil {
		t.Fatal(err)
	}
	setMembership(store.HappyHourUnlimited, 0)
	if state, minutes, end := build(0); state != 4 || minutes != 0 || end != pass745F2 {
		t.Fatalf("总开关关闭 f24=%d/%d/%d", state, minutes, end)
	}
}

func TestProfile307HappyHourStateDailyExhausted(t *testing.T) {
	db := connectTestDB(t)
	srv := NewServerForGearTest(t, db)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET membership=?,membership_exp=0 WHERE uid=?`, store.HappyHourUnlimited, uid); err != nil {
		t.Fatal(err)
	}
	local := time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60))
	if _, err := db.SQL.Exec(`INSERT INTO happy_hour_state(uid,local_day,used_millis,last_tick,session_key,active)
		VALUES(?,?,3600000,0,'',0)`, uid, local.Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	p, err := srv.BuildProfile307W(ctx, uid, 1000)
	if err != nil {
		t.Fatal(err)
	}
	f24 := p.Fields[24].Val
	if state, minutes, end := u32Of(f24.Field(0).Num), u32Of(f24.Field(1).Num), u64Of(f24.Field(2).Num); state != 4 || minutes != 0 || end != pass745F2 {
		t.Fatalf("额度用完 f24=%d/%d/%d", state, minutes, end)
	}
}

func TestResetHappyHourAdminCommand(t *testing.T) {
	s, db := newRigTestServer(t)
	const uid = int64(1000001)
	grantHappyHourTestProfile(t, db, uid)
	sess := registerHappyHourTestSession(t, s, 830)
	if r := sess.startHappyHour(time.Now()); !r.Started || !r.Active {
		t.Fatalf("activation setup %+v", r)
	}
	s.execAdminCmd(&AdminCommand{Op: "reset_happy_hour", UID: uid})
	if r := sess.currentHappyHour(); r.Started || r.Active {
		t.Fatalf("reset command did not return to ready %+v", r)
	}
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM happy_hour_state WHERE uid=?`, uid).Scan(&n); err != nil || n != 0 {
		t.Fatalf("reset command left state rows=%d err=%v", n, err)
	}
}
