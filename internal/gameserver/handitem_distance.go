package gameserver

import (
	"context"

	"rf4server/internal/store"
)

// #828 两张投距参考表，依次为未加点、1、2、3 点的最大投距（米）。
// 同一 hekefcaifjl 的不同型号也有差异，不能直接把该属性当作投距。
var handitemRangeM = map[string][4]float64{
	// 59 眼镜蛇
	"sim_ct_s":   {37, 48, 57, 67},
	"sim_ct_m":   {42, 53, 65, 76},
	"sim_ct_l":   {52, 69, 82, 96},
	"sim_ct_xl":  {63, 81, 99, 116},
	"wh_ts_20":   {35, 45, 55, 64},
	"wh_ts_25":   {48, 63, 75, 87},
	"wh_ts_30":   {59, 77, 91, 107},
	"hvz_ts_18":  {55, 69, 84, 99},
	"hvz_ts_30":  {76, 97, 119, 139},
	"mm_cs_20":   {60, 76, 92, 108},
	"mm_cs_26":   {70, 90, 110, 127},
	"kf_lts_s17": {33, 42, 51, 60},
	"kf_lts_m17": {55, 63, 76, 90},
	"kf_lts_l17": {77, 98, 119, 140},
	"kf_lts_s25": {33, 42, 51, 60},
	"kf_lts_m25": {50, 63, 76, 90},
	"kf_lts_l25": {77, 98, 119, 140},
	// 60 弹弓
	"wh_pc_gb":   {38, 43, 49, 53},
	"wh_pc_mt":   {42, 48, 54, 59},
	"sim_cat_fb": {41, 47, 53, 60},
	"sim_cat_sf": {45, 51, 58, 65},
}

// 4.0.25034 的 13/5 在 44、65、90 三种力度下均报 10 米，无法还原力度。
// 只替换该占位值，保留取消投掷、显式距离及调试覆盖。
func (s *Server) handitemThrowDistance(ctx context.Context, hand *store.Item, dist float64) float64 {
	if dist <= 0 {
		return 0
	}
	if forced := s.tunableF("handitem_throw_dist_force", 0); forced > 0 {
		return clampFloat(forced, 1, 150)
	}
	if dist != 10 || hand == nil {
		return dist
	}
	return s.handitemMaxDistance(ctx, hand, dist)
}

// 13/4、13/7 的 158.f1 和 13/5 的占位投距共用同一张型号、技能表。
func (s *Server) handitemMaxDistance(ctx context.Context, hand *store.Item, fallback float64) float64 {
	ranges, ok := handitemRangeM[hand.ItemID]
	if !ok {
		return fallback
	}
	// 客户端 ability_330/530 是底钓、浮钓的弹弓技能，331/531 是眼镜蛇。
	// 13/5 不区分钓法，同一工具取两条技能树的较高等级，最多 3 点。
	nodes, err := s.DB.ListSkillNodes(ctx, hand.UID)
	if err != nil {
		s.log.Warn("读取打窝工具技能失败，使用未加点投距", "err", err)
		return ranges[0]
	}
	var level int64
	switch hand.WireClass {
	case categoryWireClass[59].Class:
		level = max(nodes[331], nodes[531])
	case categoryWireClass[60].Class:
		level = max(nodes[330], nodes[530])
	default:
		return fallback
	}
	return ranges[min(3, max(0, level))]
}
