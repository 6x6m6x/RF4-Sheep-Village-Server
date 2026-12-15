package gameserver

import (
	"context"
	"testing"
	"time"
)

// PR789 回归：启用的后台覆盖即使 allow 为空也必须替换整条规则。
// 旧逻辑用 allow 长度判断是否命中，导致窝料规则投票把空 allow 的覆盖
// 当成"未收录"，整条后台规则被静默丢弃，鱼权重/冻结结果因此改变。
func TestLookupOverrideEmptyAllowStillWins(t *testing.T) {
	srv := &Server{}
	srv.baitOvCache = map[string]baitOverrideEntry{
		ruleName("测试鱼"): {rule: fishBaitRule{bottomOnly: []string{"worm"}}, rot: baitRotation{}},
	}
	srv.baitOvAt = time.Now()
	rule, _, ok := srv.lookupOverrideOrBuiltinRule(context.Background(), []string{"测试鱼"})
	if !ok {
		t.Fatal("allow 为空的后台覆盖应视为命中")
	}
	if len(rule.bottomOnly) != 1 || rule.bottomOnly[0] != "worm" {
		t.Fatalf("应返回后台覆盖的规则本体, got %+v", rule)
	}
}

// 覆盖查找应先查完所有名字，再查内置规则：全局名覆盖优先于档案名内置规则。
func TestLookupOverrideGlobalNameBeatsBuiltin(t *testing.T) {
	srv := &Server{}
	srv.baitOvCache = map[string]baitOverrideEntry{
		ruleName("全局名"): {rule: fishBaitRule{bottomOnly: []string{"override"}}},
	}
	srv.baitOvAt = time.Now()
	rule, _, ok := srv.lookupOverrideOrBuiltinRule(context.Background(), []string{"档案名", "全局名"})
	if !ok {
		t.Fatal("应命中全局名的后台覆盖")
	}
	if len(rule.bottomOnly) != 1 || rule.bottomOnly[0] != "override" {
		t.Fatalf("全局名覆盖应优先于档案名内置规则, got %+v", rule)
	}
}
