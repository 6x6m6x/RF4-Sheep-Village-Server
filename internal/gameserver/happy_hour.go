package gameserver

import (
	"fmt"
	"math"
	"math/rand"
	"time"

	"rf4server/internal/store"
)

func (sess *Session) updateHappyHour(now time.Time, closing bool) store.HappyHourStatus {
	if sess == nil || sess.Srv == nil || sess.Srv.DB == nil {
		return store.HappyHourStatus{}
	}
	closing = closing || sess.Closed()
	return sess.advanceHappyHour(now, false, !closing)
}

// startHappyHour 由当天首次抛竿/挖饵/制作触发；已激活时等价于一次普通推进。
func (sess *Session) startHappyHour(now time.Time) store.HappyHourStatus {
	if sess == nil || sess.Srv == nil || sess.Srv.DB == nil || sess.Closed() {
		return store.HappyHourStatus{}
	}
	return sess.advanceHappyHour(now, true, true)
}

// startHappyHourForAction 在当天首次抛竿/挖饵/制作时激活欢乐时光；
// 返回 true 表示状态从"就绪"切到"进行中"，调用方应在应答后补推 307 并提示。
func (sess *Session) startHappyHourForAction() bool {
	if sess == nil {
		return false
	}
	before := sess.currentHappyHour().Started
	status := sess.startHappyHour(time.Now())
	return status.Started && !before
}

// announceHappyHour 在聊天框提示玩家欢乐时光已激活，避免无感知消耗。
func (sess *Session) announceHappyHour() {
	if sess == nil || sess.Srv == nil {
		return
	}
	sess.pushSystemChat(sess.Srv.chatText(msgHappyHourStarted))
}

// resetHappyHour 把玩家恢复到当天首次登录、尚未激活的状态，并补推 307。
func (sess *Session) resetHappyHour() {
	if sess == nil || sess.Srv == nil || sess.Srv.DB == nil {
		return
	}
	s := sess.Srv
	sess.happyOpMu.Lock()
	if err := s.DB.ResetHappyHour(s.dbCtx(), sess.Userid); err != nil {
		sess.happyOpMu.Unlock()
		s.log.Warn("欢乐时光重置失败", "err", err)
		return
	}
	status, err := s.DB.GetHappyHourStatus(s.dbCtx(), sess.Userid, time.Now())
	if err == nil {
		sess.happyMu.Lock()
		sess.happyStatus = status
		sess.happyMu.Unlock()
	}
	sess.happyOpMu.Unlock()
	if err != nil {
		s.log.Warn("欢乐时光重置后状态读取失败", "err", err)
		return
	}
	sess.Push2_1()
}

func (sess *Session) advanceHappyHour(now time.Time, start, online bool) store.HappyHourStatus {
	s := sess.Srv
	sess.happyOpMu.Lock()
	defer sess.happyOpMu.Unlock()
	owner := fmt.Sprintf("%d:%d", sess.ID, sess.startedAt.UnixNano())
	status, err := s.DB.AdvanceHappyHour(s.dbCtx(), sess.Userid, owner, now, start, online, online,
		max(30*time.Second, 3*s.cfg.KeepaliveInterval()))
	if err != nil {
		s.log.Warn("欢乐时光状态未保存", "err", err)
		return store.HappyHourStatus{}
	}
	sess.happyMu.Lock()
	sess.happyStatus = status
	sess.happyMu.Unlock()
	return status
}

func (sess *Session) currentHappyHour() store.HappyHourStatus {
	if sess == nil {
		return store.HappyHourStatus{}
	}
	sess.happyMu.RLock()
	defer sess.happyMu.RUnlock()
	return sess.happyStatus
}

// happyHourBiteChance 只提高已有吃饵概率，保留低兴趣上限及禁饵。
func happyHourBiteChance(interest, bonus float64) float64 {
	if interest <= 0 {
		return 0
	}
	chance := interest * (1 + clampFloat(bonus, 0, .1))
	if interest <= .1 {
		return math.Min(.1, chance)
	}
	return math.Min(1, chance)
}

func (c fishRollContext) acceptHappyHourBite(interest float64, activities ...float64) bool {
	roll := rand.Float64
	if c.biteRoll != nil {
		roll = c.biteRoll
	}
	chance := happyHourBiteChance(interest, c.happyBite)
	if len(activities) > 0 {
		chance *= clampFloat(activities[0], 0, 1)
	}
	return roll() < chance
}

func happyHourProficiencyRoll(current, roll float64, active bool) float64 {
	if !active {
		return roll
	}
	base := fishingProficiencyGainChance(current)
	chance := math.Min(.95, base*1.25)
	if chance > 0 {
		return roll * base / chance
	}
	return roll
}
