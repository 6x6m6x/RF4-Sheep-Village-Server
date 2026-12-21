package gameserver

import (
	"context"
	"strings"

	"rf4server/internal/store"
)

// 106「没有再多的饵了」/ 108「浮光一闪」的判定依据，均取自静态库与技能树：
//
// 能力节点（skill_def，cat=1 浮钓技能）：
//   ability_509 用三明治鱼饵钓鱼：unlock_pct=80（浮钓熟练度 80% 学会）
//   ability_512 发光浮标：        unlock_pct=25（浮钓熟练度 25% 学会）
// 两个节点 max_level=0/enabled=0，是不可加点的「学会即生效」能力，玩家靠
// 熟练度自动获得，不进 skill_node 表——所以判定用熟练度阈值，不查节点等级。
//
// 三明治：浮钓族钓组 + 同一钩上挂 ≥2 种普通饵（虫饵等），且浮钓熟练度 ≥80。
// 夜光浮标：浮钓族钓组 + 竿上浮漂带 neolnaefemk=true（Bob Lamp / Firefly /
//   LED / Magic / Sphere 等 46 种发光浮标），且浮钓熟练度 ≥25。

// 三明治/夜光能力所需的浮钓熟练度阈值（= skill_def.unlock_pct）。
const (
	achSandwichMastery   = float64(80) // ability_509
	achGlowBobberMastery = float64(25) // ability_512
)

// floatBobberIsGlow 判断浮漂定义是否带发光标记 neolnaefemk=true。
func floatBobberIsGlow(def *store.ItemDef) bool {
	m := defAttrs(def)
	if m == nil {
		return false
	}
	b, _ := m["neolnaefemk"].(bool)
	return b
}

// rodGlowBobber 读竿上 catFloat(28) 槽的浮漂，判断是不是发光浮标。
func (s *Server) rodGlowBobber(ctx context.Context, rodGUID string) bool {
	if s == nil || s.DB == nil || rodGUID == "" {
		return false
	}
	comps := s.storedRigComponents(ctx, rodGUID)
	for _, key := range rigCompKeysOfCategory(comps, catFloat) {
		g := comps[key].GUID
		if g == "" {
			continue
		}
		row, err := s.DB.GetItemByGUID(ctx, g)
		if err != nil || row == nil {
			continue
		}
		def, err := s.DB.GetItemDef(ctx, row.NumericID)
		if err != nil || def == nil {
			continue
		}
		if floatBobberIsGlow(def) {
			return true
		}
	}
	return false
}

// rodSandwichBaits 判断本竿是否挂了「三明治」：浮钓族钓组 + 同一钩上 ≥2 种饵。
// 只认浮钓族（rigmeta.floatRigTypes），发丝鲤鱼族（30/31）虽也在浮钓族里，
// 但它是专钓组，官方不按普通三明治算——这里沿用 c.baits 的多饵口径，
// 由调用方传入本次参与判鱼的饵列表（≥2 即三明治）。
func isSandwichBaits(baits []string) bool {
	n := 0
	seen := map[string]bool{}
	for _, id := range baits {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		n++
	}
	return n >= 2
}

// sandwichBaitsForCatch 在 14/4 扣饵前读取本尾鱼实际钩位上的天然饵。
// 扣饵会删除最后一份饵实例，若等收竿结算后再读竿上组件，三明治会只剩一种饵。
func (s *Server) sandwichBaitsForCatch(ctx context.Context, fish *RolledFish) bool {
	if s == nil || s.DB == nil || fish == nil {
		return false
	}
	ids := make([]string, 0, 4)
	for _, guid := range strings.Fields(fish.BaitGUIDs) {
		row, err := s.DB.GetItemByGUID(ctx, guid)
		if err != nil || row == nil {
			continue
		}
		def, err := s.itemDefForRow(ctx, row)
		if err != nil || def == nil || def.Category != catBait {
			continue
		}
		id := row.ItemID
		if id == "" {
			id = def.ItemID
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return isSandwichBaits(ids)
}
