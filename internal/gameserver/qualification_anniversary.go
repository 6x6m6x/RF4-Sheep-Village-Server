package gameserver

import (
	"math"
	"slices"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 九周年 28/1 的 5007 条件。面板和结算共用名单及阈值，重量在此统一用克。
// 竿型、硬度和钓组大类仍由活动公共表维护。
type anniversaryCondition struct {
	waters, species, baits                  []string
	reelTypes, reelSizes, lureTypes, grades []int64
	minG                                    int64
	maxLineKG                               float64
	bySpecies                               bool
}

var anniversaryConditions = map[int64]anniversaryCondition{
	19101: {waters: []string{evLocKomarino, evLocVyunok, evLocBelaya}, baits: []string{"muckworm"}, bySpecies: true},
	19103: {waters: []string{evLocKomarino, evLocVyunok, evLocOstrog}, species: []string{"carp"}, minG: 1000},
	19202: {waters: []string{evLocKomarino, evLocVyunok, evLocOstrog, evLocBelaya, evLocElk}, lureTypes: []int64{19}, bySpecies: true},
	19301: {waters: []string{evLocKomarino, evLocVyunok, evLocOstrog}, species: []string{"s.bream"}, minG: 600},
	19603: {waters: []string{evLocVolkhov, evLocSura, evLocSevDon}, reelTypes: []int64{1}, reelSizes: []int64{1, 2, 3}, minG: 5000},
	20002: {waters: []string{evLocKomarino, evLocVyunok, evLocBelaya, evLocElk}, minG: 5000},
	20101: {waters: []string{evLocKomarino, evLocVyunok, evLocBelaya}, species: []string{"s.orfe"}, minG: 2000},
	20102: {waters: []string{evLocKomarino, evLocVyunok, evLocBelaya}, species: []string{"e.chub"}, minG: 3000},
	20104: {waters: []string{evLocKuori, evLocVolkhov, evLocSura, evLocBelaya, evLocElk}, minG: 1500, maxLineKG: 3, bySpecies: true},
	20203: {waters: []string{evLocKomarino, evLocVyunok, evLocOstrog, evLocElk}, grades: []int64{3, 4}},
	20401: {waters: []string{evLocLadoga, evLocLadogaIs}, species: []string{"sig", "sig_vouksa", "sig_ludoga", "sig_valaam"}, bySpecies: true},
}

func anniversaryRule(id int64) qualificationRuleDef {
	c := anniversaryConditions[id]
	filters := []qFilter{qLocLevelIn(c.waters...)}
	if len(c.species) > 0 {
		filters = append(filters, qSpeciesIn(c.species...))
	}
	if c.minG > 0 {
		filters = append(filters, qWeightAtLeast(c.minG))
	}
	if types := eventRodTypes[id]; len(types) > 0 {
		filters = append(filters, qRodIn(types...)) // 未知竿型不能满足指定竿型
	}
	switch id {
	case 19101:
		filters = append(filters, qBaitCategory(27), qBaitIn(c.baits...))
	case 19202:
		filters = append(filters, qLureTypeIn(c.lureTypes...))
	case 19603:
		filters = append(filters, qBottomRig(), func(ev qualificationEvent) bool {
			return slices.Contains(c.reelTypes, ev.ReelType) && slices.Contains(c.reelSizes, ev.ReelSize)
		})
	case 20104:
		filters = append(filters, qMediumLightOrLight(), qLineStrengthAtMost(c.maxLineKG))
	case 20203:
		filters = append(filters, func(ev qualificationEvent) bool { return slices.Contains(c.grades, ev.Grade) })
	}
	counted := qCountSingle(filters...)
	if c.bySpecies {
		counted = qCountSpecies(filters...)
	}
	return qualificationRuleDef{ID: id, Event: qevFishLanded, Counted: counted}
}

func (c anniversaryCondition) wire(id int64) qualificationRuleWire {
	w := qualificationRuleWire{
		F3: qualificationTarget(uint64(id)), F4: uint32(eventRigClass[id]),
		F5: u32Values(eventRodTypes[id]), F6: u32Values(eventRodPowers[id]),
		F7: u32Values(c.reelTypes), F8: u32Values(c.reelSizes),
		F11: u32Values(c.lureTypes), F12: u32Values(c.grades),
		F16: c.species, F17: c.waters, F19: c.baits, F23: proto.F32Bits(float32(c.maxLineKG)),
	}
	if c.bySpecies {
		w.F1 = 4
	}
	if c.minG > 0 {
		w.F14, w.F15 = proto.F32Bits(float32(c.minG)/1000), proto.F32Bits(math.MaxFloat32)
	}
	return w
}

// 20101/20102 属于同一个 5019。仅记录实际命中的规则，任一路径达标即停止计数并可领奖。
func qualificationTaskCompleted(states map[int64]store.QualificationState, id int64) bool {
	if id == 20101 || id == 20102 {
		return states[20101].CompletedTS > 0 || states[20102].CompletedTS > 0
	}
	return states[id].CompletedTS > 0
}
