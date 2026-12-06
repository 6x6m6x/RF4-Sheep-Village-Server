package gameserver

import "time"

// biteWatchdogPeriod 是咬钩链停摆兜底的巡检间隔。
const biteWatchdogPeriod = 2 * time.Second

// biteChainStalledLocked 判断一根竿是否真的「咬钩链停摆」：已抛竿、未结算、
// 钓组已在水里，且咬钩 timer、在途鱼/推送一个都没有。调用方需持 st.mu。
//
// 为什么必须要求 InWater：timer 到点但钓组还没入水时，fishing.go 的
// `if !st.InWater` 分支会把 NeedBite 置 true 后返回，这是**有意的等待态**
// （等 14/7 / 14/3 的入水动画位；打窝竿更是一直靠「永不入水」挡住发鱼定时器）。
// 把这种状态当停摆去补 arm，会让 timer 每 2 秒空转一次、BiteAt 反复前移，
// 还会刷出本 PR 自己要求为 0 的「巡检补 arm」日志。
func biteChainStalledLocked(st *FishState) bool {
	// PushSent 单独不作为「在途」：它只在存在当前鱼（Pending != nil）时才有意义。
	// Pending=nil + PushSent=true 是迟到 14/12 f0=6 留下的非法残留（修复前会
	// 永久静默），这里必须把它当停摆去重排——正常排竿会顺手把 PushSent 清回 false。
	return st.CastActive && !st.Resolved && st.InWater && !st.NeedBite &&
		st.biteTimer == nil && st.Pending == nil && st.pushing == nil
}

// logWatchdogSkip 记录一次巡检让出（轮损 / 无饵 / 排竿被守卫拒）。同一根竿同一原因
// 60 秒内只记一次：这根竿可能会在水里躺很久，不节流就会每 2 秒刷一行 WARN。
func (s *Server) logWatchdogSkip(st *FishState, uid int64, gear, reason string) {
	if s == nil || s.log == nil || st == nil {
		return
	}
	now := time.Now()
	st.mu.Lock()
	last, lastReason := st.watchdogSkipAt, st.watchdogSkipReason
	if lastReason == reason && !last.IsZero() && now.Sub(last) < time.Minute {
		st.mu.Unlock()
		return
	}
	st.watchdogSkipAt, st.watchdogSkipReason = now, reason
	st.mu.Unlock()
	s.log.Warn("咬钩链停摆巡检让出", "uid", uid, "rod", shortGUID(gear), "reason", reason)
}

// runBiteWatchdog 定期巡检所有钓竿：真停摆时走正常排竿补 arm，避免任何遗漏路径
// 留下永久静默。
func (s *Server) runBiteWatchdog(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(biteWatchdogPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.recoverStalledBites(time.Now())
		}
	}
}

// recoverStalledBites 只为真停摆的竿补排。补排条件与 scheduleBiteStateWithHook
// 的守卫逐条对齐：
//   - 渔线轮已损坏时一律让出：timer 到点也推不出鱼（pushPendingBite 直接 return、
//     不装 pendingTimer），补 arm 只会留下无法恢复的悬空 Pending；
//   - 钩上无饵属正常空竿，不补排；
//   - 补排放走 scheduleBiteState（正常排竿），而不是直接装 now+1s 的裸 timer：
//     档位延迟、Bonus/pace、饵优先预抽、检查点、castGeneration 递增、旧 timer
//     与 Extra/Batch 清理都在正常路径里，兜底不另起一套咬钩节奏。
func (s *Server) recoverStalledBites(now time.Time) {
	_ = now // 巡检时刻只用于日志语义，补排延迟由正常排竿按档位计算
	if s != nil && s.tunableF(tunableBiteWatchdogEnabled, 1) == 0 {
		return
	}
	type rodRef struct {
		uid int64
		st  *FishState
	}
	s.fishMu.Lock()
	refs := make([]rodRef, 0)
	for uid, rods := range s.fishStates {
		for _, st := range rods {
			refs = append(refs, rodRef{uid: uid, st: st})
		}
	}
	s.fishMu.Unlock()

	for _, ref := range refs {
		// 离线会话的 CastActive 会保留，巡检不得替它 arm；重连由 resumeFishingState 接管。
		sess := s.liveSessionByUID(ref.uid)
		if sess == nil {
			continue
		}
		st := ref.st
		st.mu.Lock()
		if !biteChainStalledLocked(st) {
			st.mu.Unlock()
			continue
		}
		gear := st.GearGuid
		st.mu.Unlock()

		if reelGUID := s.rigBrokenReelGUID(sess.pushCtx(), ref.uid, gear); reelGUID != "" {
			s.logWatchdogSkip(st, ref.uid, gear, "渔线轮已损坏("+shortGUID(reelGUID)+")")
			continue
		}
		if !s.canFishWithBait(sess.pushCtx(), ref.uid, gear) {
			s.logWatchdogSkip(st, ref.uid, gear, "钩上无饵")
			continue // 钩上无饵：咬钩到点本来就会按空竿处理，不补排
		}
		if s.scheduleBiteState(sess, st, false, false) {
			if s.log != nil {
				s.log.Info("咬钩链停摆巡检补 arm", "uid", ref.uid, "rod", shortGUID(gear))
			}
			continue
		}
		s.logWatchdogSkip(st, ref.uid, gear, "排竿守卫拒绝")
	}
}

// rescueRejectedBiteSchedule 在 scheduleBiteState 被守卫拒绝后做一次自愈：
// 先按同一套守卫复查，再走正常排竿重排一次。仍被拒就交出，由 2 秒巡检兜底。
//
// 不接受裸 arm：直接装 now+1s 的 timer 会绕过档位延迟、饵优先预抽、castGeneration
// 递增与 Extra/Batch 清理，等于给这根竿另设一套咬钩节奏；轮损时更会留下推不出去
// 的悬空 Pending（pushPendingBite 在轮损时直接 return，不装 pendingTimer）。
func (s *Server) rescueRejectedBiteSchedule(sess *Session, st *FishState) bool {
	if s == nil || sess == nil || st == nil {
		return false
	}
	st.mu.Lock()
	gear := st.GearGuid
	stalled := biteChainStalledLocked(st)
	st.mu.Unlock()
	if !stalled {
		return false
	}
	if reelGUID := s.rigBrokenReelGUID(sess.pushCtx(), sess.Userid, gear); reelGUID != "" {
		if s.log != nil {
			s.log.Warn("嘬饵否决后自愈 arm 跳过：渔线轮已损坏", "rod", shortGUID(gear),
				"reel", shortGUID(reelGUID))
		}
		return false
	}
	// 钩上已无饵（典型：嘬饵否决把最后一份饵扣光）：排上去的 timer 到点只会走
	// 空竿分支，等于每次自愈都给这根竿添一次无意义空转，且留下「补排被拒」的噪声。
	if !s.canFishWithBait(sess.pushCtx(), sess.Userid, gear) {
		if s.log != nil {
			s.log.Warn("嘬饵否决后自愈 arm 跳过：钩上无饵", "rod", shortGUID(gear))
		}
		return false
	}
	return s.scheduleBiteState(sess, st, false, false)
}
