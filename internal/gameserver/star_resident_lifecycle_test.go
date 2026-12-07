package gameserver

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// TestStarResidentReleaseGrowthAndKeep 端到端锁住二次捕捞结算链：
// 放生走 NoteCatch（写历史+增重+回池），入护走 NoteKeep（写历史+state=0）。
func TestStarResidentReleaseGrowthAndKeep(t *testing.T) {
	s, db := newRigTestServer(t)
	sess := newProbeSess(s)
	uid := sess.Userid
	ctx := context.Background()
	forceStarTunables(t, s, db, "1", "0.12")
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	const starID = "star-lifecycle-1"
	if err := db.StarResidentInsert(ctx, &store.StarResident{
		FishID: starID, Species: "perch", Name: "老兵", Owner: "tester", UID: uid,
		Place: "level_019_american_pond", Grade: 4, WeightG: 10000, LengthM: 1.0,
	}, &store.StarResidentCatch{
		ID: uid, CaughtAt: 1700000000, WeightG: 10000, LengthM: 1.0, Bait: "bait_a",
	}); err != nil {
		t.Fatal(err)
	}

	// —— 放生（14/6）——
	fish := &RolledFish{
		FishGUID: strings.Repeat("a", 32), Species: "perch", Grade: 4,
		WeightG: 10000, LengthM: 1.0, XP: 10,
		LocLevel: "level_019_american_pond", NamedID: starID, StarRecatch: true,
		BiteUnix: 1700000100, BaitItem: "bait_b",
	}
	st := s.stateFor(uid)
	st.mu.Lock()
	st.Pending = fish
	st.Hooked = true
	st.mu.Unlock()
	log := slog.New(slog.NewTextHandler(&strings.Builder{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tree := proto.Args524(proto.Guid(strings.Repeat("0", 32)), proto.Guid(fish.FishGUID))
	c := &Ctx{Sess: sess, CallID: 73, Main: 14, Sub: 6, Tree: tree, DecodeOK: true, ExpectResponse: true, Log: log}
	if body, handled := s.fishingRelease(c); !handled || len(body) == 0 {
		t.Fatalf("放生未处理: handled=%v body=%x", handled, body)
	}
	got, err := db.StarResidentGet(ctx, starID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WeightG != 11200 || got.State != store.StarResidentInPool || got.Catches != 2 {
		t.Fatalf("放生后状态错: %+v", got)
	}
	h, _ := db.StarResidentHistoryList(ctx, starID)
	if len(h) != 2 || h[0].WeightG != 10000 || h[1].Bait != "bait_b" {
		t.Fatalf("放生历史错: %+v", h)
	}

	// —— 入护（14/5）——
	fish2 := &RolledFish{
		FishGUID: strings.Repeat("b", 32), Species: "perch", Grade: 4,
		WeightG: 11200, LengthM: 1.04, XP: 10,
		LocLevel: "level_019_american_pond", NamedID: starID, StarRecatch: true,
		BiteUnix: 1700000200, BaitItem: "bait_c",
	}
	st.mu.Lock()
	st.Pending = fish2
	st.Hooked = true
	st.mu.Unlock()
	tree2 := proto.Args524(proto.Guid(strings.Repeat("0", 32)), proto.Guid(fish2.FishGUID))
	c2 := &Ctx{Sess: sess, CallID: 74, Main: 14, Sub: 5, Tree: tree2, DecodeOK: true, ExpectResponse: true, Log: log}
	if body, handled := s.fishingKeep(c2); !handled || len(body) == 0 {
		t.Fatalf("入护未处理: handled=%v body=%x", handled, body)
	}
	got, _ = db.StarResidentGet(ctx, starID)
	if got.State != store.StarResidentRemoved {
		t.Fatalf("入护后 state=%d want 0", got.State)
	}
	list, _ := db.StarResidentList(ctx, "level_019_american_pond")
	if len(list) != 0 {
		t.Fatalf("入护后应出榜: %d", len(list))
	}
	h, _ = db.StarResidentHistoryList(ctx, starID)
	if len(h) != 3 {
		t.Fatalf("入护应写一条历史: %d", len(h))
	}
}

// TestStarResidentFirstNamingWritesOneHistory 首次命名：同事务写本体 + 首条
// history，catches=1；本次放生不再额外 NoteRecatch（手册 §6.1/§7）。
func TestStarResidentFirstNamingWritesOneHistory(t *testing.T) {
	s, db := newRigTestServer(t)
	sess := newProbeSess(s)
	uid := sess.Userid
	ctx := context.Background()
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	fid := strings.Repeat("d", 32)
	fish := &RolledFish{
		FishGUID: fid, Species: "perch", Grade: superTrophyGrade,
		WeightG: 5000, LengthM: 0.9, XP: 10,
		LocLevel: "level_019_american_pond", BiteUnix: 1700000000, BaitItem: "worm",
	}
	st := s.stateFor(uid)
	st.mu.Lock()
	st.Pending = fish
	st.Hooked = true
	st.mu.Unlock()
	log := slog.New(slog.NewTextHandler(&strings.Builder{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tree := proto.Args524(proto.Guid(strings.Repeat("0", 32)), proto.Guid(fid), proto.StrVal("Old Soldier"))
	c := &Ctx{Sess: sess, CallID: 73, Main: 14, Sub: 6, Tree: tree, DecodeOK: true, ExpectResponse: true, Log: log}
	if body, handled := s.fishingRelease(c); !handled || len(body) == 0 {
		t.Fatalf("命名放生未处理: handled=%v body=%x", handled, body)
	}
	got, err := db.StarResidentGet(ctx, fid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Old Soldier" || got.Catches != 1 || got.State != store.StarResidentInPool {
		t.Fatalf("首次命名状态错: %+v", got)
	}
	h, _ := db.StarResidentHistoryList(ctx, fid)
	if len(h) != 1 || h[0].ID != uid || h[0].Bait != "worm" {
		t.Fatalf("首条 history 错: %+v", h)
	}
}

// TestStarResidentReleaseReplayIdempotent 重放同一 FishGUID 的放生不重复增重/写历史。
func TestStarResidentReleaseReplayIdempotent(t *testing.T) {
	s, db := newRigTestServer(t)
	sess := newProbeSess(s)
	ctx := context.Background()
	forceStarTunables(t, s, db, "0", "0.12")
	if _, err := db.EnsureProfile(ctx, sess.Userid); err != nil {
		t.Fatal(err)
	}
	const starID = "star-replay-1"
	if err := db.StarResidentInsert(ctx, &store.StarResident{
		FishID: starID, Species: "perch", Name: "replay", Grade: 4, WeightG: 10000,
	}, &store.StarResidentCatch{ID: sess.Userid, CaughtAt: 1700000000, WeightG: 10000}); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{
		FishGUID: strings.Repeat("c", 32), Species: "perch", Grade: 4, WeightG: 10000,
		XP: 10, LocLevel: "level_019_american_pond", NamedID: starID, StarRecatch: true,
		BiteUnix: 1700000100,
	}
	st := s.stateFor(sess.Userid)
	log := slog.New(slog.NewTextHandler(&strings.Builder{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	run := func() {
		st.mu.Lock()
		st.Pending = fish
		st.Hooked = true
		st.mu.Unlock()
		tree := proto.Args524(proto.Guid(strings.Repeat("0", 32)), proto.Guid(fish.FishGUID))
		c := &Ctx{Sess: sess, CallID: 73, Main: 14, Sub: 6, Tree: tree, DecodeOK: true, ExpectResponse: true, Log: log}
		s.fishingRelease(c)
	}
	run()
	run() // 重放
	got, _ := db.StarResidentGet(ctx, starID)
	h, _ := db.StarResidentHistoryList(ctx, starID)
	if got.WeightG != 11200 || got.Catches != 2 || len(h) != 2 {
		t.Fatalf("重放不应重复记账: weight=%d catches=%d history=%d", got.WeightG, got.Catches, len(h))
	}
}
