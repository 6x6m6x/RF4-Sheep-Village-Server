package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestFishDistributionPeriodQueryMap(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	ctx := t.Context()
	req := FishQueryRequest{UID: 1000001, Map: "level_015_tunguska", Fish: "c.roach", Grade: 1, Bait: "rule_worm"}
	if _, err := db.EnsureProfile(ctx, req.UID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec("UPDATE loc_alias SET alias=? WHERE alias='level_900_rules'", req.Map); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"fish_distribution_enabled": "1", store.FishDistributionPeriodKey: "0.5"} {
		if err := db.TunableSet(ctx, key, value, "test"); err != nil {
			t.Fatal(err)
		}
	}
	s.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
	c := fishRollContext{cache: newFishingRollCache(), now: time.Unix(worldDayEpochUnix+1800, 0)}
	s.prepareFishRollRuntime(ctx, &c, "rules-test")
	maps, err := s.fishQueryMaps(ctx, req, c)
	if err != nil || len(maps) != 1 || maps[0].regions == nil {
		t.Fatalf("maps=%d err=%v", len(maps), err)
	}
	g := maps[0].regions
	factors, err := g.distributionFactors(ctx, req.Fish, 1)
	if err != nil || len(factors) == 0 {
		t.Fatalf("query factors=%d err=%v", len(factors), err)
	}
	// 半小时配置的第 1800 秒应与默认配置的第 43200 秒处于同一哈希期。
	want := distributionMultiplier(g.areas[0], req.Fish, time.Unix(worldDayEpochUnix+43200, 0), 1)
	if factors[0] != want {
		t.Fatalf("query weight=%v, want %v", factors[0], want)
	}
}

func TestFishDistributionPeriodReload(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := t.Context()
	const loc = "rules-test"
	const fish = "c.roach" // 昼夜中性，隔离聚散周期。
	type sample struct{ distribution, bait float64 }
	at := func(seconds int64) sample {
		t.Helper()
		now := time.Unix(worldDayEpochUnix+seconds, 0)
		c := fishRollContext{now: now, hasPos: true, x: 50, z: 70}
		s.prepareFishRollRuntime(ctx, &c, loc)
		weights := []float64{1}
		applyFishDistribution(loc, []string{fish}, weights, c)
		g := fishQueryRegions{
			areas: []string{fishArea(loc, c)}, now: now, distributionSeconds: c.distributionSeconds,
			factors: map[string][]float64{},
		}
		factors, err := g.distributionFactors(ctx, fish, 1)
		if err != nil || len(factors) != 1 || factors[0] != weights[0] {
			t.Fatalf("at %ds: query=%v roll=%v err=%v", seconds, factors, weights, err)
		}
		_, bait := s.filterFishBaitSet(loc, []string{"rule_worm"}, []string{fish}, []float64{1}, now, c)
		if len(bait) != 1 {
			t.Fatalf("at %ds: missing bait weight", seconds)
		}
		return sample{weights[0], bait[0]}
	}
	first, second := at(0), at(43200)
	if at(600) != first || at(43199) != first || first.distribution == second.distribution || first.bait == second.bait {
		t.Fatalf("default 12h boundary: %+v -> %+v", first, second)
	}
	for _, tc := range []struct {
		raw     string
		seconds int64
	}{
		{"0.5", 1800}, {"0.53375", 1922}, {"168", 604800}, {"1abc", 43200}, {"NaN", 43200}, {"12", 43200},
	} {
		if err := db.TunableSet(ctx, store.FishDistributionPeriodKey, tc.raw, "test"); err != nil {
			t.Fatal(err)
		}
		s.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
		if at(tc.seconds-1) != first || at(tc.seconds) != second {
			t.Fatalf("period %q: expected second school and bait weights at %ds", tc.raw, tc.seconds)
		}
	}
}
