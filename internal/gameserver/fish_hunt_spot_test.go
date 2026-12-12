package gameserver

import (
	"testing"
	"time"
)

func rollHuntCast(t *testing.T, s *Server, c fishRollContext) *RolledFish {
	t.Helper()
	f := s.rollFishWithRules(c.loc, "ll_lure_16", 0, neutralFishingSkillBonus(), c)
	if f == nil || !f.HuntStageKnown {
		t.Fatalf("cast did not produce a hunt fish: %+v", f)
	}
	return f
}

func TestFishHuntMarineZoneContinuity(t *testing.T) {
	s, _ := seedLureLengthFixture(t)
	c := fishRollContext{uid: 731, loc: "level_900_rules", rigType: 50}
	for i, step := range []struct{ zone, bites int }{{15, 1}, {0, 2}, {15, 3}, {16, 1}, {15, 1}} {
		c.spot++
		c.runtime = &fishRollRuntime{levelChecked: true, chartKnown: true, zoneKnown: step.zone != 0, zone: step.zone}
		f := rollHuntCast(t, s, c)
		h := s.loadFishHuntState(t.Context(), c.uid, f.HuntLoc, f.HuntSpot)
		if !h.ZoneKnown || h.ValidBites != int64(step.bites) || (step.zone != 0 && h.Zone != int64(step.zone)) {
			t.Fatalf("cast %d: zone=%d known=%v bites=%d", i, h.Zone, h.ZoneKnown, h.ValidBites)
		}
	}
}

func TestFishHuntPoolSnapshot(t *testing.T) {
	s, _ := newRigTestServer(t)
	c := fishRollContext{uid: 731, loc: "unmapped-pool", hasPos: true, x: 11, z: 12, spot: 13}
	f := s.rollFishPoolsWithRules(c.loc, 0, neutralFishingSkillBonus(), c)
	if f == nil || f.HuntLoc != c.loc || f.HuntSpot == c.spot || f.HuntSpot == 0 {
		t.Fatalf("pool lost hunt location: %+v", f)
	}
	f.Grade = 3
	s.recordHuntEscape(t.Context(), c.uid, "another", 1, f)
	if h := s.loadFishHuntState(t.Context(), c.uid, f.HuntLoc, f.HuntSpot); h.BigMiss != 1 || h.ValidBites != 1 {
		t.Fatalf("pool hunt: %+v", h)
	}
}

func TestFishHuntConcurrentRods(t *testing.T) {
	s, _ := seedLureLengthFixture(t)
	c := fishRollContext{uid: 731, loc: "level_900_rules", rigType: 5, hasPos: true, x: 100, z: 100}
	f := rollHuntCast(t, s, c)
	start := make(chan struct{})
	done := make(chan *RolledFish, 8)
	for i := range cap(done) {
		go func(c fishRollContext) {
			<-start
			c.spot = uint64(i + 1)
			done <- s.rollFishWithRules(c.loc, "ll_lure_16", 0, neutralFishingSkillBonus(), c)
		}(c)
	}
	close(start)
	for range cap(done) {
		if got := <-done; got == nil || got.HuntSpot != f.HuntSpot {
			t.Errorf("unexpected rod result: %+v", got)
		}
	}
	if h := s.loadFishHuntState(t.Context(), c.uid, f.HuntLoc, f.HuntSpot); h.ValidBites != 9 {
		t.Fatalf("concurrent bites=%d, want 9", h.ValidBites)
	}
}

func TestFishHuntSettlementAfterMove(t *testing.T) {
	s, db := seedLureLengthFixture(t)
	ctx := t.Context()
	c := fishRollContext{uid: 731, loc: "level_900_rules", rigType: 5, x: 100, z: 100, hasPos: true, spot: 123}
	escaped := rolledFishFromStore(rolledFishToStore(rollHuntCast(t, s, c)))
	c.spot++
	caught := rolledFishFromStore(rolledFishToStore(rollHuntCast(t, s, c)))
	c.x = 200
	rollHuntCast(t, s, c)

	escaped.Grade = 3
	s.recordHuntEscape(ctx, c.uid, "other-loc", c.spot, escaped)
	caught.Grade, caught.HuntStage = 1, fishHuntGather
	s.recordHuntCatch(ctx, c.uid, c.loc, c.spot, caught)
	s.recordHuntCatch(ctx, c.uid, c.loc, c.spot, caught)
	var n, pity, misses, comp int
	if err := db.SQL.QueryRowContext(ctx,
		"SELECT count(*),sum(pity),sum(big_miss),sum(comp_fish) FROM fish_hunt_state WHERE uid=? AND loc=? AND anchor_x=100",
		c.uid, c.loc).Scan(&n, &pity, &misses, &comp); err != nil {
		t.Fatal(err)
	}
	if n != 1 || pity != 1 || misses != 1 || comp != 2 {
		t.Fatalf("original spot: rows=%d pity=%d misses=%d comp=%d", n, pity, misses, comp)
	}
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM fish_hunt_state WHERE uid=? AND (anchor_x!=100 OR loc!=?) AND (pity>0 OR big_miss>0)", c.uid, c.loc).Scan(&n); err != nil || n != 0 {
		t.Fatalf("credited another spot: rows=%d err=%v", n, err)
	}
}

func TestFishHuntRepeatedCastsAndMove(t *testing.T) {
	s, db := seedLureLengthFixture(t)
	ctx := t.Context()
	c := fishRollContext{uid: 731, loc: "level_900_rules", rigType: 5, x: 100, z: -100, hasPos: true}
	for i := range 50 {
		c.spot = uint64(5000 + i)
		rollHuntCast(t, s, c)
		if i == 0 {
			// Advance the interval without sleeping or depending on the wall clock tick.
			if _, err := db.SQL.ExecContext(ctx, "UPDATE fish_hunt_state SET last_active_ts=? WHERE uid=?", time.Now().Unix()-6, c.uid); err != nil {
				t.Fatal(err)
			}
		}
	}
	var rows, bites int
	var seconds float64
	if err := db.SQL.QueryRow("SELECT count(*),max(valid_bites),max(active_seconds) FROM fish_hunt_state WHERE uid=?", c.uid).Scan(&rows, &bites, &seconds); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || bites != 50 || seconds < 6 {
		t.Fatalf("50 casts at one spot: rows=%d bites=%d seconds=%v", rows, bites, seconds)
	}
	c.x = 120 // within the original anchor's radius, despite crossing a grid boundary
	rollHuntCast(t, s, c)
	c.x = 121 // same raw spot; must not follow a drifting anchor
	rollHuntCast(t, s, c)
	var minBites int
	if err := db.SQL.QueryRow("SELECT count(*),min(valid_bites),max(valid_bites) FROM fish_hunt_state WHERE uid=?", c.uid).Scan(&rows, &minBites, &bites); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || minBites != 1 || bites != 51 {
		t.Fatalf("after moving: rows=%d bites=%d/%d", rows, minBites, bites)
	}
}
