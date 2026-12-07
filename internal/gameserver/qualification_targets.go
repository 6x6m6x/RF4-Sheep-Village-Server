package gameserver

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// qualification_targets.json 保存 168 条资格任务的静态目标值（5007.Idx3 进度分母）。
// 客户端进度 = 已计数集合长度 / Idx3；分母为 0 会除零导致面板异常。
//
//go:embed assets/qualification_targets.json
var qualificationTargetsJSON []byte

var (
	qualificationTargetsOnce sync.Once
	qualificationTargetsMap  map[uint64]uint32
)

// qualificationTarget 返回规则的目标值；未收录时回退 1（保证分母 > 0）。
func qualificationTarget(ruleID uint64) uint32 {
	qualificationTargetsOnce.Do(func() {
		var doc struct {
			Targets map[uint64]uint32 `json:"targets"`
		}
		if err := json.Unmarshal(qualificationTargetsJSON, &doc); err == nil {
			qualificationTargetsMap = doc.Targets
		}
	})
	if v, ok := qualificationTargetsMap[ruleID]; ok && v > 0 {
		return v
	}
	return 1
}

// qualificationRuleIDs 返回静态目标表里收录的全部规则 id（用于推算资格分支
// 的阶段数与阶段完成情况；客户端「当前等级 N/7」就是按阶段算的）。
func qualificationRuleIDs() []uint64 {
	qualificationTarget(0) // 确保表已加载
	out := make([]uint64, 0, len(qualificationTargetsMap))
	for id := range qualificationTargetsMap {
		out = append(out, id)
	}
	return out
}
