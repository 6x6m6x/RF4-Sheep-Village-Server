package gameserver

import (
	"time"
)

// 技能等级成就（420/421/422）的登录巡检。
//
// 这三条成就绑在 evCraftOK 上，只在「制作成功」那一刻用当前烹饪熟练度判定。
// 但熟练度有多个合法来源会绕过制作事件：后台直接改技能点、旧档迁移、
// 早期版本没接制作事件时攒下的等级。结果就是熟练度早就满了、图标却一直不亮。
//
// 这里沿用项目既有的 ensure* 幂等巡检模式（ensureDeckLaminatePoints /
// ensureRarityMilestones / ensureWaterwayTrophies）：登录 3/1 时按当前熟练度
// 再判一次，只补「已达标却没点亮」的，已解锁的跳过，不重复推送。
//
// 复用 evaluateAchievements 的同一判定入口语义：用空 RecipeID 的 evCraftOK
// 事件，所有配方类规则（recipeIs/prefix、全集、连续、连续做菜）都不匹配，
// 只有 cookAtLeast 三条会命中，不会在这里另起一套判定。

func (s *Server) ensureSkillLevelAchievements(ctx *Ctx) {
	if s == nil || s.DB == nil || ctx == nil || ctx.Sess == nil {
		return
	}
	cc, cancel := newDBContext()
	defer cancel()
	uid := ctx.Sess.Userid
	cookPoints, err := s.DB.GetSkillPoints(cc, uid, craftCookSkillID)
	if err != nil {
		return
	}
	states, err := s.DB.PlayerAchievementStates(cc, uid)
	if err != nil {
		return
	}
	ev := achievementEvent{Kind: evCraftOK, CookPoints: cookPoints}
	now := float64(time.Now().Unix())
	newly := make([]int64, 0, 3)
	for _, r := range achievementRules {
		if r.Event != ev.Kind || r.ID < 420 || r.ID > 422 {
			continue
		}
		if !r.Check(ev) {
			continue
		}
		if st := states[r.ID]; st.Unlocked && st.Claimed {
			continue
		}
		claimed, err := s.DB.UnlockAndClaimAchievement(cc, uid, r.ID, 1, now)
		if err == nil && claimed {
			newly = append(newly, r.ID)
		}
	}
	// 与正常解锁链路一致：2/8 弹窗排在应答之后，登录时补亮也会弹一次。
	s.queueAchievementUnlockPushes(ctx, newly)
}
