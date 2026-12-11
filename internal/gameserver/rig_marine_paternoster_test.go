package gameserver

// 海钓链斗式（57 = rig_MarineBottomPaternoster）装配回归。
//
// 实机证据（logs/gameserver.log 2026-11-14 17:13–18:08，杆 914e9495）：
//
//	17:13:15 竿钓组类型更新 rig_type=57
//	17:13:17 装配 slot=29 extra=200   ← 沉子
//	17:13:20 装配 slot=13 extra=150   ← 第一组海引线
//	17:13:25 装配 slot=12 extra=250   ← 第一组海钩
//	18:02:48 装配 slot=17 extra=300   ← 第一组拟饵（客户端索引 300）
//	18:02:59 装配 slot=17 extra=327   ← 吸引成分 Fire stick（客户端索引 327）
//
// 旧模板把拟饵族(17)只声明成 325/326/327（那是吸引成分的槽位），
// canonicalIndexForOrdinal 于是把拟饵的 300/301/302 改写成 325~327：
// 装拟饵先把吸引成分挤回背包，三个拟饵又在同一组槽位里互相顶掉，
// 而客户端仍按自己的 300~302 渲染，看到的是「拟饵装不上/不显示」。
// 13 与 12 的旧问题同理（13/150 被改写成 175、12/250 被改写成 252）。

import (
	"context"
	"testing"
)

// TestPaternosterTemplateHasIndependentBranchSlots 锁定模板声明：三组支线
// 各自的引线/钩索引互不重复；拟饵段(300–302)与吸引成分段(325–327)分组独立；
// 钩位(250–252)同时接受海钩与弓角软饵（客户端的「海钩或 Gummi Makk」）；
// 天然饵落在拟饵/海饵段(300–302)，不得回落到 350。
func TestPaternosterTemplateHasIndependentBranchSlots(t *testing.T) {
	want := map[int64][]int64{
		catLead: {175, 150, 151, 152},
		29:      {200},
		catLure: {300, 301, 302, 325, 326, 327, 250, 251, 252},
		catBait: {300, 301, 302},
		catHook: {250, 251, 252},
	}
	for cat, expected := range want {
		got := slotIndicesFor(57, cat)
		if len(got) != len(expected) {
			t.Fatalf("rig57 品类 %d 槽位 = %v，期望 %v", cat, got, expected)
		}
		for i := range expected {
			if got[i] != expected[i] {
				t.Fatalf("rig57 品类 %d 槽位 = %v，期望 %v", cat, got, expected)
			}
		}
	}
	hookIdx := map[int64]bool{}
	for _, idx := range slotIndicesFor(57, catHook) {
		hookIdx[idx] = true
	}
	// 拟饵段（300–302）不能和钩位同索引，否则会被去重互相顶掉。
	for _, idx := range []int64{300, 301, 302} {
		if hookIdx[idx] {
			t.Fatalf("rig57 拟饵槽位 %d 与钩位重叠", idx)
		}
	}
}

// paternosterTestRod 建一根船竿并切到链斗式。
func paternosterTestRod(t *testing.T, s *Server) string {
	t.Helper()
	rod, err := s.CreateItem(context.Background(), 1000001, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(context.Background(), 1000001, rod.GUID, 57) {
		t.Fatal("rigSetType(57) 失败")
	}
	return rod.GUID
}

// paternosterMount 按客户端上报的槽位索引装一件组件，返回装配后的 f5 组件表。
func paternosterMount(t *testing.T, s *Server, rod string, slot int64, itemID string, extra int64) {
	t.Helper()
	ctx := context.Background()
	item, err := s.CreateItem(ctx, 1000001, itemID, "backpack", 1)
	if err != nil {
		t.Fatalf("造 %s 失败: %v", itemID, err)
	}
	res := s.rigSetComponent(ctx, 1000001, rod, slot, item.GUID, extra,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true})
	if res.Rejected || res.MountedGUID == "" {
		t.Fatalf("装配 slot=%d extra=%d 被拒: %+v", slot, extra, res)
	}
}

// paternosterComps 读取当前 f5 组件表。
func paternosterComps(t *testing.T, s *Server, rod string) map[int64]rigComp {
	t.Helper()
	return s.storedRigComponents(context.Background(), rod)
}

func TestPaternosterMountKeepsClientReportedIndices(t *testing.T) {
	s, _ := newRigTestServer(t)
	rod := paternosterTestRod(t, s)

	// 与实机日志同序：沉子、三组引线/钩、三个吸引成分，最后三个拟饵。
	paternosterMount(t, s, rod, 29, "pyrsinker_30026", 200)
	paternosterMount(t, s, rod, 13, "sh_leader_40815", 150)
	paternosterMount(t, s, rod, 12, "clas_20163", 250)
	paternosterMount(t, s, rod, 17, "fire_stick_003", 325)
	paternosterMount(t, s, rod, 13, "sh_leader_40815", 151)
	paternosterMount(t, s, rod, 12, "clas_20163", 251)
	paternosterMount(t, s, rod, 17, "fire_tube_006", 326)
	paternosterMount(t, s, rod, 13, "sh_leader_40815", 152)
	paternosterMount(t, s, rod, 12, "clas_20163", 252)
	paternosterMount(t, s, rod, 17, "color_bead_006", 327)
	paternosterMount(t, s, rod, 17, "shr_21107_1", 300)
	paternosterMount(t, s, rod, 17, "shr_21108_1", 301)
	paternosterMount(t, s, rod, 17, "shr_21109_1", 302)

	comps := paternosterComps(t, s, rod)
	byIndex := map[int64]map[int64]int{}
	for _, c := range comps {
		if byIndex[c.Category] == nil {
			byIndex[c.Category] = map[int64]int{}
		}
		byIndex[c.Category][c.Extra]++
	}
	want := map[int64][]int64{
		29:      {200},
		catLead: {150, 151, 152},
		catHook: {250, 251, 252},
		catLure: {300, 301, 302, 325, 326, 327},
	}
	for cat, idxs := range want {
		for _, idx := range idxs {
			if n := byIndex[cat][idx]; n != 1 {
				t.Fatalf("品类 %d 槽位 %d 应有且仅有 1 条组件，实得 %d 条；全部 = %v",
					cat, idx, n, byIndex[cat])
			}
		}
	}
	// 装三组海引线后沉子必须仍在（旧模板下会被自动切类型退回背包）。
	if n := byIndex[29][200]; n != 1 {
		t.Fatalf("装完海引线后沉子丢了：29 槽位 = %v", byIndex[29])
	}
}

// TestPaternosterLureDoesNotEjectAttractant 复现实机现象「装第一个拟饵，
// 吸引成分被取下、拟饵还装不上」：拟饵(300)与吸引成分(325)是两组独立槽位，
// 装拟饵不得改写索引、也不得把吸引成分退回背包。
func TestPaternosterLureDoesNotEjectAttractant(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	rod := paternosterTestRod(t, s)

	paternosterMount(t, s, rod, 17, "fire_stick_003", 325)
	paternosterMount(t, s, rod, 17, "shr_21107_1", 300)

	comps := paternosterComps(t, s, rod)
	itemAt := func(extra int64) string {
		for _, c := range comps {
			if c.Category == catLure && c.Extra == extra {
				row, err := db.GetItemByGUID(ctx, c.GUID)
				if err != nil || row == nil {
					t.Fatalf("槽位 %d 的组件 %s 不在库中", extra, shortGUID(c.GUID))
				}
				if row.Container != "rig" || row.RigGUID != rod {
					t.Fatalf("槽位 %d 的组件 %s 没挂在杆上：container=%s rig=%s",
						extra, shortGUID(c.GUID), row.Container, shortGUID(row.RigGUID))
				}
				return row.ItemID
			}
		}
		return ""
	}
	if got := itemAt(325); got != "fire_stick_003" {
		t.Fatalf("吸引成分槽位 325 = %q，期望 fire_stick_003（被拟饵挤掉了）", got)
	}
	if got := itemAt(300); got != "shr_21107_1" {
		t.Fatalf("拟饵槽位 300 = %q，期望 shr_21107_1（拟饵没装上）", got)
	}

	// 第二、第三个拟饵各就各位，不能互相顶掉。
	paternosterMount(t, s, rod, 17, "shr_21108_1", 301)
	paternosterMount(t, s, rod, 17, "shr_21109_1", 302)
	comps = paternosterComps(t, s, rod)
	for extra, want := range map[int64]string{300: "shr_21107_1", 301: "shr_21108_1", 302: "shr_21109_1", 325: "fire_stick_003"} {
		if got := itemAt(extra); got != want {
			t.Fatalf("装完三个拟饵后槽位 %d = %q，期望 %q", extra, got, want)
		}
	}
}

// TestSwitchToPaternosterDropsStaleArmSlots 复现「第三组海钩未装配却出现」：
// 倒钓臂展开后的 1000+ 子槽属于旧钓组的运行时状态，切类型时必须退回背包。
func TestSwitchToPaternosterDropsStaleArmSlots(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	rod, err := s.CreateItem(ctx, 1000001, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(ctx, 1000001, rod.GUID, 50) {
		t.Fatal("rigSetType(50) 失败")
	}

	// rig50 上展开倒钓臂：主钩 250 + 三个 1000+ 钩位与拟饵子槽。
	paternosterMount(t, s, rod.GUID, 12, "clas_20163", 250)
	for _, extra := range []int64{1001, 1005, 1009} {
		paternosterMount(t, s, rod.GUID, 12, "clas_20163", extra)
	}
	for _, extra := range []int64{1002, 1006, 1010} {
		paternosterMount(t, s, rod.GUID, 17, "pilkerlures_2630", extra)
	}
	before := paternosterComps(t, s, rod.GUID)
	if n := len(rigCompKeysOfCategory(before, catHook)); n != 4 {
		t.Fatalf("切类型前钩组件 = %d，期望 4（主钩 + 三个倒钓臂钩位）", n)
	}

	// 切到链斗式，残留必须清干净，250 主钩也随钓组卸下。
	if !s.rigSetType(ctx, 1000001, rod.GUID, 57) {
		t.Fatal("rigSetType(57) 失败")
	}
	after := paternosterComps(t, s, rod.GUID)
	for _, c := range after {
		if hookSlotIndexNamespace(c.Category, c.Extra) {
			t.Fatalf("切到 rig57 后仍有倒钓臂残留子槽：cat=%d extra=%d guid=%s",
				c.Category, c.Extra, shortGUID(c.GUID))
		}
	}
	hooks := rigCompKeysOfCategory(after, catHook)
	if len(hooks) != 0 {
		t.Fatalf("切到 rig57 后钩位应清空，实得 %d 条: %v", len(hooks), after)
	}
	// rig_component 派生表也不能留残留：它与 f5 一起下发给客户端。
	rows, err := db.SQL.Query(`SELECT slot, extra FROM rig_component WHERE rig_guid=? AND extra>=1000`, rod.GUID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var slot, extra int64
		if err := rows.Scan(&slot, &extra); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("rig_component 仍有倒钓臂残留：slot=%d extra=%d", slot, extra)
	}
}

// paternosterMountRet 装一件组件并返回挂载实例 GUID。
func paternosterMountRet(t *testing.T, s *Server, rod string, slot int64, itemID string, extra int64) string {
	t.Helper()
	ctx := context.Background()
	item, err := s.CreateItem(ctx, 1000001, itemID, "backpack", 1)
	if err != nil {
		t.Fatalf("造 %s 失败: %v", itemID, err)
	}
	res := s.rigSetComponent(ctx, 1000001, rod, slot, item.GUID, extra,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true})
	if res.Rejected || res.MountedGUID == "" {
		t.Fatalf("装配 slot=%d extra=%d %s 被拒: %+v", slot, extra, itemID, res)
	}
	return res.MountedGUID
}

// TestPaternosterGummiKeepsHookSlotIndex 复现 2026-12-11 实机：客户端把弓角软饵
// 报在钩位索引 250（「海钩或 Gummi Makk」位）。旧实现按 ordinal 兜底到 326，
// 与吸引成分同索引互顶——表现为装弓角失败且吸引成分被退回背包。
func TestPaternosterGummiKeepsHookSlotIndex(t *testing.T) {
	s, _ := newRigTestServer(t)
	rod := paternosterTestRod(t, s)

	paternosterMount(t, s, rod, 13, "sh_leader_40815", 150)
	paternosterMount(t, s, rod, 12, "clas_20163", 250)
	paternosterMount(t, s, rod, 17, "fire_stick_003", 325)
	gummi := paternosterMountRet(t, s, rod, 17, "gmh_20952_1", 250)

	comps := paternosterComps(t, s, rod)
	if key, comp, ok := rigCompKeyForGUID(comps, gummi); !ok {
		t.Fatalf("弓角没挂到竿上")
	} else if comp.Extra != 250 {
		t.Fatalf("弓角落库索引 = %d，期望 250（钩位）；整组 = %v", comp.Extra, comps)
	} else if rigCompCategory(key) != catLure {
		t.Fatalf("弓角品类 = %d，期望 17", rigCompCategory(key))
	}
	// 吸引成分不能被推走。
	found := false
	for _, c := range comps {
		if c.Category == catLure && c.Extra == 325 {
			found = true
		}
	}
	if !found {
		t.Fatalf("装弓角把 325 的吸引成分挤掉了：%v", comps)
	}
	// 同一钩位的海钩被弓角替换（客户端一位二选一）。
	for _, c := range comps {
		if c.Category == catHook && c.Extra == 250 {
			t.Fatalf("钩位 250 上同时存在海钩与弓角")
		}
	}
}

// TestPaternosterBaitKeepsClientIndexes 复现另一条实机缺陷：天然饵上报 300–302
// （「拟饵或海饵」位），旧实现无条件写成 350，客户端在 300 段看不到这一行，
// 饵既装不上也拆不掉。
func TestPaternosterBaitKeepsClientIndexes(t *testing.T) {
	s, _ := newRigTestServer(t)
	rod := paternosterTestRod(t, s)
	for _, extra := range []int64{151, 251, 301, 326} {
		_ = extra
	}
	// 故意打乱顺序：先第二支线，再第一、第三，验证不是按序号顺推。
	for _, extra := range []int64{301, 300, 302} {
		paternosterMount(t, s, rod, catBait, "bait_dreissena", extra)
	}
	comps := paternosterComps(t, s, rod)
	got := map[int64]string{}
	for _, c := range comps {
		if c.Category == catBait {
			got[c.Extra] = c.GUID
		}
	}
	for _, extra := range []int64{300, 301, 302} {
		if _, ok := got[extra]; !ok {
			t.Fatalf("饵没有落在客户端索引 %d 上，实得 %v", extra, got)
		}
	}
	if _, bad := got[350]; bad {
		t.Fatalf("饵仍被写到 350，客户端看不到：%v", got)
	}
	if len(got) != 3 {
		t.Fatalf("三个饵位应各有一份饵，实得 %v", got)
	}
}

// TestPaternosterRemoveLeaderCascadesBranch 复现「拆掉支线引线后，该支线的钩和
// 吸引成分拆不下来」：客户端在无锚点时不再发 17/3，服务端必须级联拆掉子件。
func TestPaternosterRemoveLeaderCascadesBranch(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	rod := paternosterTestRod(t, s)

	paternosterMount(t, s, rod, 29, "pyrsinker_30026", 200)
	paternosterMount(t, s, rod, 13, "sh_leader_40815", 175)

	// 第二支线整套。
	leader2 := paternosterMountRet(t, s, rod, 13, "sh_leader_40815", 151)
	hook2 := paternosterMountRet(t, s, rod, 12, "clas_20163", 251)
	bait2 := paternosterMountRet(t, s, rod, catBait, "bait_dreissena", 301)
	tube2 := paternosterMountRet(t, s, rod, 17, "fire_stick_003", 326)
	// 第三支线留一组作对照。
	leader3 := paternosterMountRet(t, s, rod, 13, "sh_leader_40815", 152)
	hook3 := paternosterMountRet(t, s, rod, 12, "clas_20163", 252)

	if res := s.rigRemoveComponentInstance(ctx, 1000001, rod, catLead, leader2, 151); res == nil {
		t.Fatal("拆引线失败")
	}
	comps := paternosterComps(t, s, rod)
	for _, g := range []string{hook2, bait2, tube2, leader2} {
		if _, _, ok := rigCompKeyForGUID(comps, g); ok {
			t.Fatalf("拆引线后支线子件 %s 仍挂在竿上", shortGUID(g))
		}
		row, err := db.GetItemByGUID(ctx, g)
		if err != nil || row == nil {
			t.Fatalf("支线子件 %s 不在库中", shortGUID(g))
		}
		if row.Container != "backpack" {
			t.Fatalf("支线子件 %s 没有退回背包：container=%s", shortGUID(g), row.Container)
		}
	}
	// 其他支线不受影响。
	for _, g := range []string{leader3, hook3} {
		if _, _, ok := rigCompKeyForGUID(comps, g); !ok {
			t.Fatalf("拆第二支线的引线误伤了其他支线：%s", shortGUID(g))
		}
	}
}

// TestNormalizeLegacyPaternosterBaitIndex 锁定旧档归一：rig57 上历史遗留的
// 350 饵位要改写到 300 段；rig55/56 的 350/351 本身合法，不得改写。
func TestNormalizeLegacyPaternosterBaitIndex(t *testing.T) {
	comps := map[int64]rigComp{
		rigCompKey(catBait, 0): {Category: catBait, Ordinal: 0, GUID: "a", Extra: 350},
		rigCompKey(catBait, 1): {Category: catBait, Ordinal: 1, GUID: "b", Extra: 350},
	}
	if !normalizeBaitIndexes(rigTypeMarinePaternoster, comps) {
		t.Fatal("旧档 350 饵位没有被归一")
	}
	if got := comps[rigCompKey(catBait, 0)].Extra; got != 300 {
		t.Fatalf("第一份饵 = %d，期望 300", got)
	}
	if got := comps[rigCompKey(catBait, 1)].Extra; got != 301 {
		t.Fatalf("第二份饵 = %d，期望 301", got)
	}

	marine := map[int64]rigComp{
		rigCompKey(catBait, 0): {Category: catBait, Ordinal: 0, GUID: "c", Extra: 350},
		rigCompKey(catBait, 1): {Category: catBait, Ordinal: 1, GUID: "d", Extra: 351},
	}
	if normalizeBaitIndexes(55, marine) {
		t.Fatal("rig55 的 350/351 是合法饵位，不应被改写")
	}
}

// TestNormalizeLegacyBaitSkipsOccupiedSlot 旧档归一必须让开已被拟饵/弓角占用的
// 300：否则饵和弓角落在同一索引，会被去重当重复槽退回背包（2026-12-11 实机）。
func TestNormalizeLegacyBaitSkipsOccupiedSlot(t *testing.T) {
	comps := map[int64]rigComp{
		rigCompKey(catLure, 0): {Category: catLure, Ordinal: 0, GUID: "lure300", Extra: 300},
		rigCompKey(catBait, 0): {Category: catBait, Ordinal: 0, GUID: "bait350", Extra: 350},
	}
	if !normalizeBaitIndexes(rigTypeMarinePaternoster, comps) {
		t.Fatal("旧档 350 饵位没有被归一")
	}
	if got := comps[rigCompKey(catBait, 0)].Extra; got != 301 {
		t.Fatalf("饵位 = %d，期望 301（300 已被弓角占用）", got)
	}
}
