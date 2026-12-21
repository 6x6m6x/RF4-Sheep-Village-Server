package gameserver

import (
	"testing"
)

// 420/421/422 绑在制作事件上，熟练度若经后台改值/旧档到位就永不触发。
// 登录巡检要按当前熟练度补亮，且幂等（第二次登录不重复推送）。

func TestEnsureSkillLevelAchievements(t *testing.T) {
	const uid = int64(1000047)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 熟练度直接写到 100（模拟后台改值/旧档，没有制作事件）。
	if _, err := env.db.SQL.Exec(`INSERT INTO skill(uid,skill_id,points) VALUES(?,?,100)`, uid, craftCookSkillID); err != nil {
		t.Fatalf("设置烹饪熟练度失败: %v", err)
	}

	c1 := env.ctx(3, 1, nil)
	env.srv.ensureSkillLevelAchievements(c1)
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	for _, id := range []int64{420, 421, 422} {
		if !got[id].unlocked || !got[id].claimed {
			t.Errorf("熟练度100 应补亮 %d: %+v", id, got[id])
		}
	}
	// 巡检只补技能等级这三条，不能顺带点亮别的成就。
	if got[409].unlocked || got[411].unlocked || got[900].unlocked {
		t.Error("烹饪熟练度巡检不应点亮配方/连续/里程碑成就")
	}
}

func TestEnsureSkillLevelAchievementsIdempotent(t *testing.T) {
	const uid = int64(1000048)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)
	if _, err := env.db.SQL.Exec(`INSERT INTO skill(uid,skill_id,points) VALUES(?,?,100)`, uid, craftCookSkillID); err != nil {
		t.Fatal(err)
	}

	c1 := env.ctx(3, 1, nil)
	env.srv.ensureSkillLevelAchievements(c1)
	first := len(c1.afterResponse)

	c2 := env.ctx(3, 1, nil)
	env.srv.ensureSkillLevelAchievements(c2)
	second := len(c2.afterResponse)

	if first != 1 {
		t.Errorf("首次巡检应注册 1 批推送回调(含3条), got %d", first)
	}
	if second != 0 {
		t.Errorf("幂等复检不应再推弹窗, got %d", second)
	}
}

func TestEnsureSkillLevelAchievementsPartial(t *testing.T) {
	const uid = int64(1000049)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)
	if _, err := env.db.SQL.Exec(`INSERT INTO skill(uid,skill_id,points) VALUES(?,?,55)`, uid, craftCookSkillID); err != nil {
		t.Fatal(err)
	}

	c := env.ctx(3, 1, nil)
	env.srv.ensureSkillLevelAchievements(c)
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[420].unlocked {
		t.Error("熟练度55 应点亮 420(40级)")
	}
	if got[421].unlocked || got[422].unlocked {
		t.Error("熟练度55 不应点亮 421(70)/422(100)")
	}
}
