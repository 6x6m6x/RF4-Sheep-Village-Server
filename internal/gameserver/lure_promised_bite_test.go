package gameserver

import (
	"context"
	"testing"
)

// 路亚"一杆一口"旋钮是整杆出鱼率的承诺：抛投掷中就必须给口，
// 后面的接受骰不能再否决已经选中的鱼，否则玩家看到的是两个概率的乘积。
func TestLurePromisedBiteSkipsAcceptanceRoll(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	const uid = int64(1000002)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
		VALUES('rules-test','c.roach',1,1,'test',0)`); err != nil {
		t.Fatal(err)
	}
	setBaitRuleSwitch(t, s, "1")
	setWeatherTestTunable(t, s, "fish_weather_enabled", "1")
	base := fishRollContext{baits: []string{"rule_other"}, now: weatherTimeAt(12),
		weather: weatherActivitySample(fishingWeatherThunderstorm, 22), rigType: rigTypeLureTest}
	// 这个随机值高于接受率：没有承诺时必须被拒。
	c := base
	c.biteRoll = func() float64 { return .99 }
	if f := s.rollFishForRig(ctx, uid, "", "level_900_rules", "rule_other", neutralFishingSkillBonus(), c); f != nil {
		t.Fatalf("接受骰未命中时不应给口，得到 %+v", f)
	}
	// 同样的随机值，只要这一杆是掷中的路亚杆就必须给口。
	c = base
	c.lurePromised = true
	c.biteRoll = func() float64 { return .99 }
	if f := s.rollFishForRig(ctx, uid, "", "level_900_rules", "rule_other", neutralFishingSkillBonus(), c); f == nil {
		t.Fatal("lurePromised 时接受骰不应否决已经承诺的杆")
	}
}
