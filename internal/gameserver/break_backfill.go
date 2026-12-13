package gameserver

// 服务端补判过载断件（specs/changes/server-break-backfill/spec.md）。
//
// 客户端锁轮后把普通泄力写最大有限值，张力上限换成"此刻最弱环"；只要鱼力
// 不超过它，客户端本地就不判超载、也不发 17/9，服务端此前全程静默。这里按
// 14/8 负载帧自己记一笔超载积分，累积到断件类别的容忍值就按最弱环断件，
// 与 17/9 共用同一条四态收尾。
//
// 计量用积分而不是绝对秒表：14/8 实测每 1.8~2.0 秒一条，0.7 秒级的阈值
// 用秒表根本采不到样。

import (
	"context"
	"math"
)

const (
	// 默认基准：100% 超载时可以撑住的秒数。
	backfillBaseBraid  = 0.7
	backfillBaseFluoro = 1.0
	backfillBaseNylon  = 1.2
	backfillBaseLeader = 1.0
	backfillBaseHard   = 0.7
	// 超载深度上限：超过 200% 不再加速，避免一条迟到帧把整段间隔一次记满。
	backfillOverCap = 2.0
	// 磨损只做时间微调：强度通道已按耐久降低最弱环，再大幅缩短是双重惩罚。
	backfillWearFloor = 0.90
	backfillWearSpan  = 0.10
)

// loadOverloadRatio 用 14/8 帧内的剩余体力与钓组最弱环，算本帧的过载倍率。
// 返回 0 表示没有过载（或帧字段缺失/坏帧）——两者都不该触发补判。
//
// 分子是标定拉力 × 剩余体力，不是实测张力：实测张力已经被泄力削平，
// 拿它当分子永远判不出超载（见 gear_assistant_stamina.go 的口径说明）。
// cap 是超载深度上限（tunable server_break_over_cap），防止一条迟到帧瞬断。
func loadOverloadRatio(body []byte, pullKgf, cap float64) float64 {
	limit, ok := fishRigLimitFromLoad(body)
	if !ok || limit <= 0 {
		return 0
	}
	stamina, ok := fishStaminaFromLoad(body)
	if !ok {
		return 0
	}
	current := pullKgf * stamina
	if current <= limit {
		return 0
	}
	return math.Min(current/limit-1, cap)
}

// backfillTriggerFloor 是进入裁决前的最小门槛：所有基准里最宽松的一档再
// 乘磨损下限。低于它不可能触发断件，所以正常搏鱼不会为此查库。
func (s *Server) backfillTriggerFloor() float64 {
	floor := math.Inf(1)
	for _, v := range []float64{
		s.tunableF("server_break_base_braid", backfillBaseBraid),
		s.tunableF("server_break_base_fluoro", backfillBaseFluoro),
		s.tunableF("server_break_base_nylon", backfillBaseNylon),
		s.tunableF("server_break_base_leader", backfillBaseLeader),
		s.tunableF("server_break_base_hardware", backfillBaseHard),
	} {
		if v > 0 && v < floor {
			floor = v
		}
	}
	if math.IsInf(floor, 1) {
		return 0
	}
	return floor * backfillWearFloor
}

// backfillBaseSeconds 按断件类别给 100% 超载时的容忍时长：断哪一件就按哪一件
// 的材料算，硬件没有延展缓冲，统一取最短档。
func (s *Server) backfillBaseSeconds(ctx context.Context, dec *gearBreakDecision) float64 {
	switch dec.Part {
	case "line":
		return s.lineMaterialBackfillBase(ctx, dec.GUID)
	case "leader", "leadcore", "connector":
		// cat 13 成品前导与 cat 15 前导线材都没有材质枚举，先统一兜底，
		// 等实机抓到"前导先断"的样本再细分。
		return s.tunableF("server_break_base_leader", backfillBaseLeader)
	default:
		// 竿/轮/钩：硬连接件，没有延展缓冲，和编织线同档。
		return s.tunableF("server_break_base_hardware", backfillBaseHard)
	}
}

// lineMaterialBackfillBase 按主线的静态材质枚举取基准：
// 1=尼龙、2=碳线、3=编织（与 castLineMaterialFactor 同一套口径）。
// 未知或数据缺失按尼龙兜底，宁可多给一点缓冲。
func (s *Server) lineMaterialBackfillBase(ctx context.Context, lineGUID string) float64 {
	braid := s.tunableF("server_break_base_braid", backfillBaseBraid)
	fluoro := s.tunableF("server_break_base_fluoro", backfillBaseFluoro)
	nylon := s.tunableF("server_break_base_nylon", backfillBaseNylon)
	if lineGUID == "" || s.DB == nil {
		return nylon
	}
	row, err := s.DB.GetItemByGUID(ctx, lineGUID)
	if err != nil || row == nil {
		return nylon
	}
	def, derr := s.itemDefForRow(ctx, row)
	if derr != nil || def == nil {
		return nylon
	}
	switch itemDefInt(def, castAttrLineMaterial) {
	case 3:
		return braid
	case 2:
		return fluoro
	default:
		return nylon
	}
}

// backfillPartDurability 读断件实例的剩余耐久；读不到按满耐久处理，
// 不让一次读库失败把阈值压低。
func (s *Server) backfillPartDurability(ctx context.Context, guid string) float64 {
	if guid == "" || s.DB == nil {
		return 1
	}
	row, err := s.DB.GetItemByGUID(ctx, guid)
	if err != nil || row == nil {
		return 1
	}
	switch row.WireClass {
	case "cnolibojkao":
		fields, _ := FieldsFromJSON(row.FieldsJSON)
		return rodHandleDurabilityFromFields(fields)
	case "dgjinoebdop":
		_, _, durability := s.reelPartStateFromRow(ctx, row, reelPartCatBearing)
		return durability
	}
	return clampUnit(row.Durability)
}

// backfillThreshold 是本断件的容忍积分：基准秒数 × 磨损系数。
func (s *Server) backfillThreshold(ctx context.Context, dec *gearBreakDecision) float64 {
	base := s.backfillBaseSeconds(ctx, dec)
	if base <= 0 {
		return 0
	}
	wear := s.backfillPartDurability(ctx, dec.GUID)
	return base * (backfillWearFloor + backfillWearSpan*wear)
}

// tryOverloadBackfill 在一条 14/8 到达后尝试服务端补判。
// 开关关闭、助手保护开启、鱼已换/已结算、积分未到阈值时都静默返回。
func (s *Server) tryOverloadBackfill(ctx *Ctx, st *FishState, fish *RolledFish, gear string) {
	if s == nil || s.DB == nil || ctx == nil || ctx.Sess == nil || st == nil || fish == nil || gear == "" {
		return
	}
	if s.tunableF("server_break_backfill", 0) == 0 {
		return
	}
	uid := ctx.Sess.Userid
	bg := ctx.Sess.pushCtx()
	dec, err := s.resolveGearBreak(bg, uid, gear, "")
	if err != nil || dec.GUID == "" {
		return
	}
	threshold := s.backfillThreshold(bg, &dec)
	if threshold <= 0 {
		return
	}
	st.mu.Lock()
	if st.Pending != fish || st.GearGuid != gear || st.Resolved || st.reelWear.backfillDone {
		st.mu.Unlock()
		return
	}
	if st.reelWear.overloadDamage < threshold {
		st.mu.Unlock()
		return
	}
	st.reelWear.backfillDone = true
	lineOut := st.CastM
	st.mu.Unlock()

	outcome, err := s.breakLineOrRodWithLineOut(bg, uid, gear, "", lineOut)
	if err != nil || outcome == nil || outcome.OverloadProtected {
		// 处置失败或助手保护开启：撤销本尾的补判标记，让后续帧还能再试
		// （开关在搏鱼中途关掉时也要能立刻恢复规则）。
		st.mu.Lock()
		if st.Pending == fish && !st.Resolved {
			st.reelWear.backfillDone = false
		}
		st.mu.Unlock()
		return
	}
	pending := s.applyGearBreakState(ctx, st, outcome)
	s.pushGearBreakVisuals(ctx, outcome)
	if s.log != nil {
		s.log.Info("14/8 服务端补判断件", "rod", shortGUID(gear), "part", outcome.BreakPart,
			"broken", shortGUID(outcome.BrokenGUID), "line", outcome.LineBroken,
			"comp", outcome.ComponentBroken, "reel_broken", outcome.ReelBroken,
			"line_loss_m", outcome.LineLossM, "line_out_m", math.Round(lineOut*10)/10,
			"threshold_s", math.Round(threshold*100)/100)
	}
	if outcome.KeepFight {
		// 断轮：鱼还咬钩，等客户端断线或玩家剪线收尾，不推跑鱼。
		return
	}
	s.notifyFishEscape(ctx.Sess, pending, gearBreakEscapeReason(outcome))
}
