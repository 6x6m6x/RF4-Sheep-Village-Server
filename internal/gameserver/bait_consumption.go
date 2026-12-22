package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"rf4server/internal/store"
)

type baitChange struct {
	castSlots []rigComp // 仅本次入水推送使用，重放回执不能重新挂回旧图标（978）
	retired   []string  // 收竿时先更新竿的引用，再移除旧挂件
	Updated   []string `json:"updated,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	// Groundbait 是本次入水被消耗的窝料/食笼/PVA 份数，用于把它们记进落点格子。
	Groundbait []groundbaitUse `json:"groundbait,omitempty"`
	// unfilledHook 补挂时有有效空饵位但库存不足（如双颗玉米只剩一颗）。
	unfilledHook bool
}

// groundbaitUse 一次入水消耗掉的窝料明细。
type groundbaitUse struct {
	ItemID   string  `json:"item_id"`
	Units    float64 `json:"units"`
	Category int64   `json:"category"`
	// GUID 是这份窝料的物品实例。自制窝料没有独立 item_id，能不能吸引对口的鱼
	// 全看这个实例当初是用什么原料做的。
	GUID string `json:"guid,omitempty"`
	// PVA 制作账只记干混合和网袋。入水时随回执保留棒内的实际用料。
	Materials []string `json:"materials,omitempty"`
}

// baitSourceConsume 是「来源堆扣减」的回执（补饵机制手册 §2）。
// 计件饵挂到钓组时是带 csSplitSource 的子实例；消耗时优先扣背包里那份原始来源堆，
// 保留竿上挂载实例的 GUID——客户端不会因为「新增/替换挂载物」重新挑一堆挂上。
type baitSourceConsume struct {
	consumed   bool
	sourceGUID string
	remaining  int64
}

// consumeBaitFromSourceStackTx 从挂载子实例溯源到背包原始堆并扣 1 份。
// 五项校验（UID/NumericID/container/rig_guid/数量）任一失败即视为来源堆失效，
// 调用方走「消耗当前挂载实例」兜底；绝不按 item_id 另找同款堆（配方串味风险）。
func (s *Server) consumeBaitFromSourceStackTx(ctx context.Context, tx *sql.Tx, uid int64, row *store.Item) (baitSourceConsume, error) {
	var out baitSourceConsume
	if row == nil {
		return out, nil
	}
	sourceGUID := splitSourceGUID(row)
	if sourceGUID == "" || sourceGUID == row.GUID {
		return out, nil
	}
	source, err := getOwnedItemTx(ctx, tx, uid, sourceGUID)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if source.UID != uid || source.NumericID != row.NumericID ||
		source.Container != "backpack" || source.RigGUID != "" ||
		baitQuantity(source) <= 0 {
		return out, nil
	}
	if _, err := consumeItemQtyTx(ctx, tx, source, 1); err != nil {
		return out, err
	}
	out.consumed = true
	out.sourceGUID = source.GUID
	out.remaining = baitQuantity(source)
	return out, nil
}

type baitedHookSet struct {
	ordinal   int64
	hookGUID  string
	baits     []string
	baitGUIDs []string
}

type rebaitRequest struct {
	ItemID   string `json:"item"`
	HookGUID string `json:"hook"`
}

// 单钩双饵保留组合，多钩按组件 ordinal 各自判鱼和消耗。
func (s *Server) baitedHookSets(ctx context.Context, rod string) []baitedHookSet {
	if s == nil || s.DB == nil || rod == "" {
		return nil
	}
	comps := s.storedRigComponents(ctx, rod)
	rigType := s.rigTypeForWrite(ctx, rod)
	// 钩位数按运行时实际钩组件算：倒钓臂展开后 rig 50/51 会有 250/1001/1005/1009
	// 多条钩，只看模板会把多钩当单钩，饵全部并进第一枚钩。
	count := hookPositionsIn(rigType, comps)
	assignments, err := s.baitHookAssignments(ctx, rod, comps, count <= 1)
	if err != nil {
		return nil
	}
	groups := map[int64]*baitedHookSet{}
	// 27 类天然饵在 rig 50-54 上只是吸引成分，但仍要挂在钩位上参与
	// 分组、扣饵和补饵；判鱼候选由 rollFishForRig 里的 marineLureBaits
	// 过滤，不能在这里整类跳过，否则多钩的饵分组会全部丢失。
	categories := []int64{catBait, catLure}
	for _, category := range categories {
		for _, key := range rigCompKeysOfCategory(comps, category) {
			comp := comps[key]
			row, err := s.DB.GetItemByGUID(ctx, comp.GUID)
			if err != nil || row == nil || s.itemBrokenForMount(ctx, row) || category == catBait && baitQuantity(row) <= 0 {
				continue
			}
			ordinal := rigCompOrdinal(key)
			if count <= 1 {
				ordinal = 0
			} else {
				hook := assignments[row.GUID]
				found := false
				for _, hk := range rigCompKeysOfCategory(comps, catHook) {
					if comps[hk].GUID == hook {
						ordinal, found = rigCompOrdinal(hk), true
						break
					}
				}
				if !found && category == catLure && s.lureActiveHookGUID(ctx, row.GUID) == hook && hook != "" {
					found = true
				}
				if !found {
					continue
				}
			}
			group := groups[ordinal]
			if group == nil {
				group = &baitedHookSet{ordinal: ordinal}
				groups[ordinal] = group
			}
			id := row.ItemID
			if id == "" {
				if def, err := s.itemDefForRow(ctx, row); err == nil && def != nil {
					id = def.ItemID
				}
			}
			if id == "" {
				continue
			}
			group.baits = append(group.baits, id)
			group.baitGUIDs = append(group.baitGUIDs, row.GUID)
			// 同一钩位可能挂了多个组件（钩 + 软饵/珠子），钩位只认第一个
			// 分到钩上的那个，不能被后面拟饵自带的钩覆盖。
			if group.hookGUID == "" {
				group.hookGUID = assignments[row.GUID]
				if group.hookGUID == "" && category == catLure {
					group.hookGUID = s.lureActiveHookGUID(ctx, row.GUID)
				}
			}
		}
	}
	var out []baitedHookSet
	for _, group := range groups {
		if len(group.baits) > 0 && group.hookGUID != "" {
			out = append(out, *group)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ordinal < out[j].ordinal })
	return out
}

const (
	// 客户端 RigMarineBase 的钩位子槽：钩位从 1001 起每 4 个索引一组
	// （1001/1005/1009），组内 1002/1003/1004 是挂在该钩位上的拟饵与珠子。
	hookSlotBaseIndex = 1001
	hookSlotStride    = 4
)

// hookAnchorTable 把钩组件的扩展槽位（extra）映射成钩位，用于把饵归到真实钩位。
//
// 只在杆上确实存在海钓钩位子槽（extra ≥ 1001）时可用：钩位 extra 唯一，
// 饵的 extra 落在哪个钩位的组内就属于哪个钩位。主线上的饵（extra < 1001，
// 例如 300/325/326）没有子槽结构，区分不了同一层上的多枚钩，继续沿用
// bait_hook 记录与既有补齐规则。
type hookAnchorTable struct {
	byExtra map[int64]string
}

// hookAnchorsFromComps 在钩位 extra 完整且唯一时构造映射；否则 ok=false。
func hookAnchorsFromComps(comps map[int64]rigComp, hooks []int64) (hookAnchorTable, bool) {
	t := hookAnchorTable{byExtra: map[int64]string{}}
	if len(hooks) < 2 {
		return t, false
	}
	sub := 0
	for _, key := range hooks {
		comp := comps[key]
		if comp.Extra <= 0 {
			return t, false
		}
		if _, dup := t.byExtra[comp.Extra]; dup {
			return t, false
		}
		t.byExtra[comp.Extra] = comp.GUID
		if comp.Extra >= hookSlotBaseIndex {
			sub++
		}
	}
	if sub == 0 {
		return t, false
	}
	return t, true
}

// anchorOf 返回该扩展槽位所属的钩位 GUID；主线槽位（extra < 1001）不在此表内。
func (t hookAnchorTable) anchorOf(extra int64) (string, bool) {
	if extra < hookSlotBaseIndex {
		return "", false
	}
	band := hookSlotBaseIndex + (extra-hookSlotBaseIndex)/hookSlotStride*hookSlotStride
	hook, ok := t.byExtra[band]
	return hook, ok
}

// mainHook 返回主线钩位（extra < 1001，实机是 250）的 GUID；没有则返回空。
func (t hookAnchorTable) mainHook() string {
	best, hook := int64(-1), ""
	for extra, guid := range t.byExtra {
		if extra >= hookSlotBaseIndex {
			continue
		}
		if best < 0 || extra < best {
			best, hook = extra, guid
		}
	}
	return hook
}

// isMainLureSlot 判断组件是否落在该钓组的主线拟饵槽（模板里 17 类的第一个索引）。
// 只用于海钓拟饵族 50-54：300 是柳叶亮片/铁板主饵，325/326 是吸引成分。
func isMainLureSlot(rigType, extra int64) bool {
	idx := slotIndicesFor(rigType, catLure)
	return len(idx) > 0 && extra == idx[0]
}

// baitHookAssignments 把已挂载的饵/拟饵分到钓组钩位上，返回 饵GUID → 钩GUID。
//
// 分配优先级：
//  1. 海钓钩位子槽：钩位 extra ≥ 1001 时按 extra 所属钩位归组（见 hookAnchorTable）；
//  2. bait_hook 记录：客户端上饵时写下的钩位。组件数组删除后会紧缩，
//     记录才是原始钩位的可靠来源；
//  3. 结构配对：记录缺失时，第 N 个饵位对应第 N 个钩位；
//  4. 拟饵自带的钩：上面都没有时用，且该钩必须属于本钓组的钩组件。
//
// 必须处理的坑：装配是逐组件进行的，钩组件通常比饵晚装上。此时
// hookPositionsIn 只看到模板声明的 1 个钩位（rig 50 模板只有 250），
// 旧逻辑会把每条饵都兜底绑到第一枚钩并持久化；等钩装到 4 个，4 条记录
// 仍全指向钩 0，多钩判鱼只看到 1 个有饵的钩位
// （logs/gameserver.log 2026-11-13 07:17 "钩位=4 已挂饵钩位=1"）。
// 因此"多钩钓组里记录全指向同一枚钩、而饵位序号跨越多个钩位"判为中间态，
// 整批作废改用结构配对，并把纠正结果回写。
func (s *Server) baitHookAssignments(ctx context.Context, rod string, comps map[int64]rigComp, single bool) (map[string]string, error) {
	assigned := map[string]string{}
	rigType := s.rigTypeForWrite(ctx, rod)
	hooks := rigCompKeysOfCategory(comps, catHook)
	mounted, rigHook := map[string]bool{}, map[string]bool{}
	for _, key := range hooks {
		rigHook[strings.ToLower(comps[key].GUID)] = true
	}
	keysByCat := map[int64][]int64{}
	validHook := map[string]bool{}
	for h := range rigHook {
		validHook[h] = true
	}
	for _, cat := range []int64{catBait, catLure} {
		keysByCat[cat] = rigCompKeysOfCategory(comps, cat)
		for _, key := range keysByCat[cat] {
			bait := comps[key].GUID
			mounted[bait] = true
			if cat == catLure {
				if hook := s.lureActiveHookGUID(ctx, bait); hook != "" {
					validHook[strings.ToLower(hook)] = true
				}
			}
		}
	}

	explicit := map[string]string{}
	rows, err := s.DB.SQL.QueryContext(ctx, `SELECT key,value FROM rod_setting WHERE guid=? AND key LIKE 'bait_hook:%'`, rod)
	if err != nil {
		return nil, err
	}
	var obsolete []string
	for rows.Next() {
		var key, hook string
		if err := rows.Scan(&key, &hook); err != nil {
			rows.Close()
			return nil, err
		}
		bait := strings.TrimPrefix(key, "bait_hook:")
		if !mounted[bait] || !validHook[strings.ToLower(hook)] {
			obsolete = append(obsolete, key)
			continue
		}
		explicit[bait] = hook
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, key := range obsolete {
		if _, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, key); err != nil {
			return nil, err
		}
	}

	// 天然钩位：同一序号上的钩组件。
	natural := func(key int64) string {
		if row, ok := comps[rigCompKey(catHook, rigCompOrdinal(key))]; ok {
			return row.GUID
		}
		return ""
	}
	writeHook := func(bait, hook string) error {
		if strings.EqualFold(explicit[bait], hook) {
			return nil
		}
		if hook == "" {
			_, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, "bait_hook:"+bait)
			return err
		}
		return s.DB.UpsertRodSetting(ctx, rod, "bait_hook:"+bait, hook)
	}

	// 单钩钓组：显式记录优先（拟饵自带的钩也走这里），其余并到唯一钩位。
	if single && len(hooks) > 0 {
		first := comps[hooks[0]].GUID
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				bait := comps[key].GUID
				hook := explicit[bait]
				if hook == "" {
					hook = first
				}
				assigned[bait] = hook
				if err := writeHook(bait, hook); err != nil {
					return nil, err
				}
			}
		}
		return assigned, nil
	}

	used := map[string]bool{}
	take := func(bait, hook string) bool {
		if hook == "" {
			return false
		}
		lh := strings.ToLower(hook)
		if used[lh] {
			return false
		}
		used[lh] = true
		assigned[bait] = hook
		return true
	}

	// 海钓多钩：钩位在客户端是独立的 1000+ 命名空间（1001/1005/1009，步长 4），
	// 钩位下的拟饵与珠子用同族子槽（1002/1006/1010 等）。ordinal 只是数组下标，
	// 增删组件后会紧缩，和真实钩位并不对齐：实机 2026-11-13 07:40 那次装配是
	// 钩 extra=250/1001/1005/1009、饵 extra=300/325/326/1002…1012，按 ordinal
	// 配对会退化成 1 组（"钩位=4 已挂饵钩位=1"）。这里改按 extra 所属钩位归组。
	if anchors, ok := hookAnchorsFromComps(comps, hooks); ok {
		mainHook := anchors.mainHook()
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				comp := comps[key]
				hook, found := anchors.anchorOf(comp.Extra)
				if !found {
					// 子槽对应钩位还没装上：沿用已记录的位置，不凭空猜。
					// 但记录必须落在本钓组的钩组件上：实机 2026-11-13 07:40
					// 主线拟饵被记到它自带的三本钩（内嵌引用 04047060… 早已失效），
					// 结果主线钩 250 整枚空置，4 个钩位只剩 3 个真钩能用。
					// 没有记录的主线装饰（亮片/发光管）仍然不分配，不凭空占钩位；
					// 但主线拟饵槽（rig 50-54 的 300）是主饵，无记录时归主线钩，
					// 否则 Jiggmeister 这类主饵整个不参与判鱼，只剩子槽软饵。
					hook = explicit[comp.GUID]
					if hook != "" && !rigHook[strings.ToLower(hook)] {
						hook = mainHook
					}
					if hook == "" && cat == catLure && marineLureRig(rigType) && isMainLureSlot(rigType, comp.Extra) {
						hook = mainHook
					}
				}
				if hook == "" {
					continue
				}
				assigned[comp.GUID] = hook
				used[strings.ToLower(hook)] = true
			}
		}
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				if err := writeHook(comps[key].GUID, assigned[comps[key].GUID]); err != nil {
					return nil, err
				}
			}
		}
		return assigned, nil
	}

	// 中间态检测：装配是逐组件进行的，钩组件通常比饵晚装上。此时
	// hookPositionsIn 只看到模板声明的 1 个钩位（rig 50 模板只有 250），
	// 旧逻辑会把每条饵都兜底绑到第一枚钩并持久化；钩装到 4 个之后仍是
	// "钩位=4 已挂饵钩位=1"（logs/gameserver.log 2026-11-13 07:17）。
	// 判据：落在本钓组钩位上的记录只有一枚钩，而饵位序号跨越了多个钩位。
	repaired := false
	if len(hooks) >= 2 {
		explicitRig, naturalSpan := map[string]bool{}, map[string]bool{}
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				if h := explicit[comps[key].GUID]; h != "" && rigHook[strings.ToLower(h)] {
					explicitRig[strings.ToLower(h)] = true
				}
				if h := natural(key); h != "" {
					naturalSpan[strings.ToLower(h)] = true
				}
			}
		}
		repaired = len(explicitRig) == 1 && len(naturalSpan) >= 2
	}

	if repaired {
		// 整批作废，按饵位序号重排：第 N 个子线对应第 N 个钩位。
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				take(comps[key].GUID, natural(key))
			}
		}
	} else {
		// 记录优先：组件数组删除后会紧缩，记录才是原始钩位的可靠来源。
		for _, cat := range []int64{catBait, catLure} {
			for _, key := range keysByCat[cat] {
				bait := comps[key].GUID
				take(bait, explicit[bait])
			}
		}
		// 没有记录时沿用旧规则补算，稀疏旧链不按数组位置猜配对。
		for _, cat := range []int64{catBait, catLure} {
			keys := keysByCat[cat]
			for _, key := range keys {
				bait := comps[key].GUID
				if assigned[bait] != "" {
					continue
				}
				hook := ""
				if len(keys) == len(hooks) {
					var free []string
					for _, hk := range hooks {
						if !used[strings.ToLower(comps[hk].GUID)] {
							free = append(free, comps[hk].GUID)
						}
					}
					if len(free) == 1 {
						hook = free[0]
					} else if hk, exists := comps[rigCompKey(catHook, rigCompOrdinal(key))]; exists && !used[strings.ToLower(hk.GUID)] {
						hook = hk.GUID
					}
				} else if cat == catLure {
					hook = s.lureActiveHookGUID(ctx, bait)
				}
				take(bait, hook)
			}
		}
	}

	for _, cat := range []int64{catBait, catLure} {
		for _, key := range keysByCat[cat] {
			bait := comps[key].GUID
			if err := writeHook(bait, assigned[bait]); err != nil {
				return nil, err
			}
		}
	}
	return assigned, nil
}

// 新装配时已有明确钩位，记录实例关联；旧稀疏数组不据此补猜。
//
// 注意：这里不能拿"当前唯一的那枚钩"兜底。装配是逐组件进行的，客户端先挂
// 饵后挂钩，此时 hookPositionsIn 只看到模板声明的 1 个钩位，兜底会把每条饵
// 都写成同一个钩，等钩装到 4 个就变成"钩位=4 已挂饵钩位=1"。配不到序号就
// 不写，交给 baitHookAssignments 在读时按结构配对补算。
func (s *Server) rememberMountedBaitHook(ctx context.Context, rod, bait, previousHook string, category, ordinal int64) error {
	hook := mountedBaitHook(s.storedRigComponents(ctx, rod), previousHook, ordinal)
	if hook == "" {
		return nil
	}
	return s.DB.UpsertRodSetting(ctx, rod, "bait_hook:"+bait, hook)
}

func mountedBaitHook(comps map[int64]rigComp, previousHook string, ordinal int64) string {
	hook := ""
	hooks := rigCompKeysOfCategory(comps, catHook)
	for _, key := range hooks {
		if comps[key].GUID == previousHook {
			hook = previousHook
			break
		}
	}
	if hook == "" {
		if row, ok := comps[rigCompKey(catHook, ordinal)]; ok {
			hook = row.GUID
		}
	}
	return hook
}

func (s *Server) applyBaitedHookSpec(ctx context.Context, group baitedHookSet, spec *gearPhysicsSpec) bool {
	if spec == nil || group.hookGUID == "" || s == nil || s.DB == nil {
		return false
	}
	def, durability := s.baitedHookDef(ctx, group)
	if def == nil || def.Category != catHook || durability <= 0 {
		return false
	}
	spec.HookPresent = true
	spec.HookItemID = def.ItemID
	spec.HookSize = itemDefInt(def, gearAttrHookSize)
	spec.HookLengthMM = itemDefF32(def, gearAttrHookLen)
	spec.HookStrengthKg = itemDefF32(def, gearAttrMaxLoad) * clampFloat(durability, 0, 1)
	return true
}

func (s *Server) baitedHookDef(ctx context.Context, group baitedHookSet) (*store.ItemDef, float64) {
	if row, err := s.DB.GetItemByGUID(ctx, group.hookGUID); err == nil && row != nil {
		def, _ := s.itemDefForRow(ctx, row)
		return def, row.Durability
	}
	for _, bait := range group.baitGUIDs {
		row, err := s.DB.GetItemByGUID(ctx, bait)
		if err != nil || row == nil {
			continue
		}
		tree, err := s.ItemToTree(ctx, row)
		if err != nil || tree == nil || len(tree.Fields) == 0 || tree.Fields[0].Val == nil {
			continue
		}
		for _, hook := range tree.Fields[0].Val.Items {
			if hook == nil {
				continue
			}
			for _, field := range hook.Fields {
				if field.Op != "GUID16" || !strings.EqualFold(field.Hex, group.hookGUID) {
					continue
				}
				idx := fieldIdxByCS(hook.Class, csNumericID)
				if idx < 0 || idx >= len(hook.Fields) {
					continue
				}
				def, err := s.DB.GetItemDef(ctx, int64(hook.Fields[idx].U32()))
				if err != nil {
					return nil, 0
				}
				return def, treeDurability(hook)
			}
		}
	}
	return nil, 0
}

// missingLureHooks 只拦截有自带钩位却已全部卸空的拟饵钓组。
// 支线上的独立钩或另一枚拟饵的有效钩仍可用；彩珠等没有自带钩位。
func (s *Server) missingLureHooks(ctx context.Context, comps map[int64]rigComp) bool {
	if len(rigCompKeysOfCategory(comps, catHook)) > 0 {
		return false
	}
	missing := false
	for _, key := range rigCompKeysOfCategory(comps, catLure) {
		guid := comps[key].GUID
		if s.lureActiveHookGUID(ctx, guid) != "" {
			return false
		}
		row, err := s.DB.GetItemByGUID(ctx, guid)
		if err != nil || row == nil {
			continue
		}
		def, err := s.itemDefForRow(ctx, row)
		if err != nil {
			continue
		}
		slots, err := lureHookConfigs(def)
		missing = err == nil && len(slots) > 0
	}
	return missing
}

func (s *Server) canFishWithBait(ctx context.Context, uid int64, gearGUID string) bool {
	if s.DB == nil || gearGUID == "" {
		return true
	}
	rod, _ := s.DB.GetItemByGUID(ctx, gearGUID)
	if rod == nil {
		return true
	}
	if rod.UID != uid || len(s.currentBaits(ctx, gearGUID)) == 0 {
		return false
	}
	// PR840：自带钩全卸空的拟饵不能再给口。
	fields, err := FieldsFromJSON(rod.FieldsJSON)
	if err != nil {
		return true
	}
	f5 := protoFieldAt(fields, rod.WireClass, csRigObject)
	return !s.missingLureHooks(ctx, rigCompsOf(f5))
}

// baitUseRule 区分可食饵、重复使用的仿生饵及入水消耗的窝料。
func baitUseRule(def *store.ItemDef, cast bool) (bool, float64) {
	if def == nil {
		return false, 0
	}
	if cast {
		return def.Category == 30 || def.Category == 46 || def.Category == catDip, 0
	}
	var attrs struct {
		BaitType int64 `json:"fopbhlmkcpe"`
		LureType int64 `json:"mbemakijdeh"`
	}
	if json.Unmarshal([]byte(def.AttrsJSON), &attrs) != nil {
		return false, 0
	}
	if def.Category == 27 {
		if attrs.BaitType == 17 {
			return false, 0.005
		}
		return true, 0
	}
	if def.Category == 17 {
		switch attrs.LureType {
		case 3, 8, 9, 13, 14, 16:
			return false, 0.02
		}
	}
	return false, 0
}

func (s *Server) biteBaitSnapshot(ctx context.Context, rod string) (string, bool) {
	if s.DB == nil {
		return "", false
	}
	row, err := s.DB.GetItemByGUID(ctx, rod)
	if err != nil || row == nil {
		return "", false
	}
	var ids []string
	// 小药(cat58)按入水计次，不进咬钩快照；快照只保留钩饵与拟饵。
	for _, category := range []int64{27, 17} {
		for _, guid := range s.rigComponentGUIDsDeep(ctx, rod, category) {
			ids = append(ids, guid)
		}
	}
	return strings.Join(ids, " "), true
}

// consumeBaitEvent 与库存更新共用一个事务，重复咬口、重推及重启不会再扣。
func (s *Server) consumeBaitEvent(ctx context.Context, uid int64, rod, event string, ids []string, cast bool) (baitChange, error) {
	var out baitChange
	if s.DB == nil || rod == "" || event == "" {
		return out, nil
	}
	kind := "bait_bite"
	if cast {
		kind = "bait_cast"
	}
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var previous string
	lookup := tx.QueryRowContext(ctx, `SELECT COALESCE(note,'') FROM txn WHERE uid=? AND kind=? AND guid=?`, uid, kind, event).Scan(&previous)
	if lookup == nil {
		_ = json.Unmarshal([]byte(previous), &out)
		return out, nil
	}
	if lookup != sql.ErrNoRows {
		return out, lookup
	}
	parent, err := getOwnedItemTx(ctx, tx, uid, rod)
	if err != nil {
		return out, err
	}
	if err := addTxnTx(ctx, tx, uid, kind, "", event, 0, 0, "饵料使用"); err != nil {
		return out, err
	}
	fields, err := FieldsFromJSON(parent.FieldsJSON)
	if err != nil {
		return out, err
	}
	rig := protoFieldAt(fields, parent.WireClass, csRigObject)
	originalSlots := rigCompsOf(rig)
	_, rigType, _ := rigIdentity(rig)
	seen := map[string]bool{}
	for _, guid := range ids {
		if seen[guid] {
			continue
		}
		seen[guid] = true
		row, err := getOwnedItemTx(ctx, tx, uid, guid)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return out, err
		}
		// 换饵后的背包物品和其他钓组不能被旧咬口扣除。
		if row.RigGUID == "" || row.Container != "rig" {
			continue
		}
		// 统一向上回溯挂载链：组件可能挂在水底钓组等多层中间节点下，
		// 其 RigGUID 不是竿本身（如小药 cat58 挂在 feeder 钓组的饵料槽）。
		// 只要链条最终指向本竿就属于本次咬口，否则是别的钓组。
		chain := row.RigGUID
		seenChain := map[string]bool{}
		for chain != rod && chain != "" && !seenChain[chain] {
			seenChain[chain] = true
			par, e := getOwnedItemTx(ctx, tx, uid, chain)
			if e != nil {
				return out, e
			}
			chain = par.RigGUID
		}
		if chain != rod {
			continue
		}
		def, err := itemDefByNumericIDTx(ctx, tx, row.NumericID)
		if err != nil {
			return out, err
		}
		consumed, wear := baitUseRule(def, cast)
		if def != nil {
			// 用户补丁：目标类别只保留数量消耗，关闭耐久磨损。
			consumed, wear = noWearBaitWear(consumed, wear, def.Category)
		}
		if consumed && baitQuantity(row) <= 0 {
			return out, fmt.Errorf("挂载饵料已用尽")
		}
		if !consumed {
			if wear == 0 {
				continue
			}
			fields, err := FieldsFromJSON(row.FieldsJSON)
			if err != nil {
				return out, err
			}
			row.Durability = math.Max(0, row.Durability-wear)
			if idx := fieldIdxByCS(row.WireClass, csDurability); idx >= 0 {
				if !setWireFloat(fields, row.WireClass, idx, row.Durability) {
					return out, fmt.Errorf("饵料耐久字段无效")
				}
			}
			if err := updateItemFieldsTx(ctx, s.DB, tx, row, fields); err != nil {
				return out, err
			}
			out.Updated = append(out.Updated, guid)
			continue
		}
		// 来源堆优先扣减（补饵机制手册 §2/§3）：PVA(30)/窝料(46)在抛竿入水时、
		// 鱼片在咬口时，优先扣背包里的原始来源堆，竿上挂载实例 GUID 不变，
		// 客户端就不会按自己的列表重新挑一堆挂上（"续上别的棒子/窝料"）。
		sourceStack := (cast && (def.Category == catPVAStick || def.Category == catGroundbaitMix)) ||
			(!cast && def.ItemID == "fish_pieces")
		if sourceStack {
			src, e := s.consumeBaitFromSourceStackTx(ctx, tx, uid, row)
			if e != nil {
				return out, e
			}
			if src.consumed {
				// 来源堆命中也必须写账本，否则 attraction 与 PVAReady(成就210) 失效。
				if cast && (def.Category == catPVAStick || def.Category == catGroundbaitMix) {
					out.Groundbait = append(out.Groundbait, groundbaitUse{ItemID: def.ItemID, Units: 1,
						Category: def.Category, GUID: row.GUID})
				}
				// 扣空进 Removed（客户端删空堆），未扣空进 Updated（刷新数量）。
				// 来源堆命中时不写 rebait/refill：钩上实例还在，无需补挂。
				if src.remaining > 0 {
					out.Updated = append(out.Updated, src.sourceGUID)
				} else {
					out.Removed = append(out.Removed, src.sourceGUID)
				}
				continue
			}
		}
		// 兜底：来源堆失效或非来源堆饵，消耗当前挂载实例。
		mounted := baitQuantity(row)
		if mounted <= 0 {
			return out, fmt.Errorf("挂载饵料已用尽")
		}
		// 双颗人造玉米共用一个挂载实例。中鱼时成对吃完才会触发原钩补挂；
		// 嘬饵仍轻耗一颗，旧档只剩一颗时也不从背包追扣。
		take := int64(1)
		if !cast && mounted == 2 && !strings.HasSuffix(event, ":nibble") && itemDefInt(def, "fopbhlmkcpe") == 10 {
			var mount int64
			err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM rod_setting WHERE guid=? AND key=?`, rod, baitMountSettingKey).Scan(&mount)
			if err != nil && err != sql.ErrNoRows {
				return out, err
			}
			if baitMountHookCounts[mount][baitKindCorn] == 2 && mount&baitMountAvailForRig(rigType, 0) == mount {
				take = 2
			}
		}
		if _, err := consumeItemQtyTx(ctx, tx, row, take); err != nil {

			return out, err
		}
		if cast && (def.Category == catGroundbaitMix || def.Category == catPVAStick) {
			use := groundbaitUse{ItemID: def.ItemID, Units: 1, Category: def.Category, GUID: row.GUID}
			if def.Category == catPVAStick {
				use.Materials, err = pvaCastMaterials(ctx, tx, row)
				if err != nil {
					return out, err
				}
			}
			out.Groundbait = append(out.Groundbait, use)
		}
		// consumeItemQtyTx 在整份耗尽时删行并置 row.Qty=0（fields_json 不回写），
		// 因此这里的剩余判定必须读 row.Qty，不能读 baitQuantity（后者读旧 fields）。
		if row.Qty > 0 {
			out.Updated = append(out.Updated, guid)
			continue
		}
		_, rigType, _ := rigIdentity(protoFieldAt(fields, parent.WireClass, csRigObject))
		// PVA/窝料用尽不自动补棒/补窝（玩家手动重装）；鱼片单钩保留旧 rebait，
		// 下一抛竿前 reloadBaitForCast 找可用鱼片补挂。
		// PR743：小药入水耗尽也要写补装请求，下一次抛竿前从背包补最后一份。
		refill := cast && def.Category == catDip ||
			def.ItemID == "fish_pieces" && hookPositionsIn(rigType, originalSlots) <= 1
		if refill {
			if err := s.rememberBaitRefillTx(ctx, tx, parent, row, originalSlots); err != nil {
				// 小药可能挂在多层中间节点下，补装槽位无法定位时只跳过补装，
				// 不能阻断本次入水扣减。
				if !(cast && def.Category == catDip) {
					return out, err
				}
			}
		}
		if !refill && !cast && def.Category == 27 {
			if key, _, ok := rigCompKeyForGUID(originalSlots, guid); ok {
				ordinal, value := rigCompOrdinal(key), def.ItemID
				var hook string
				if err := tx.QueryRowContext(ctx, `SELECT value FROM rod_setting WHERE guid=? AND key=?`, rod, "bait_hook:"+guid).Scan(&hook); err != nil && err != sql.ErrNoRows {
					return out, err
				}
				if hook != "" {
					if len(rigCompKeysOfCategory(originalSlots, catHook)) > 1 {
						for _, hk := range rigCompKeysOfCategory(originalSlots, catHook) {
							if originalSlots[hk].GUID == hook {
								ordinal = rigCompOrdinal(hk)
								break
							}
						}
					}
					encoded, _ := json.Marshal(rebaitRequest{ItemID: def.ItemID, HookGUID: hook})
					value = string(encoded)
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO rod_setting(guid,key,value,updated_ts) VALUES(?,?,?,?) ON CONFLICT(guid,key) DO UPDATE SET value=excluded.value,updated_ts=excluded.updated_ts`, rod, fmt.Sprintf("rebait:%d", ordinal), value, float64(time.Now().Unix())); err != nil {
					return out, err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, "bait_hook:"+guid); err != nil {
					return out, err
				}
			}
		}
		out.Removed = append(out.Removed, guid)
		// 入水时被扣掉的小药/PVA 保留显示引用，本杆结束才推 4/21 移除（978）。
		if cast && row.RigGUID == rod && (def.Category == catDip || def.Category == catPVAStick) {
			if _, slot, ok := rigCompKeyForGUID(originalSlots, guid); ok {
				out.castSlots = append(out.castSlots, slot)
			}
		}
		owner := parent
		if row.RigGUID != rod {
			owner, err = getOwnedItemTx(ctx, tx, uid, row.RigGUID)
			if err != nil {
				return out, err
			}
		}
		if err := removeConsumedRigReferenceTx(ctx, s.DB, tx, owner, guid); err != nil {
			return out, err
		}
		out.Updated = append(out.Updated, owner.GUID)
	}
	receipt, err := json.Marshal(out)
	if err != nil {
		return baitChange{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE txn SET note=? WHERE uid=? AND kind=? AND guid=?`, string(receipt), uid, kind, event); err != nil {
		return baitChange{}, err
	}
	if err := tx.Commit(); err != nil {
		return baitChange{}, err
	}
	return out, nil
}

func removeConsumedRigReferenceTx(ctx context.Context, db *store.DB, tx *sql.Tx, parent *store.Item, guid string) error {
	fields, err := FieldsFromJSON(parent.FieldsJSON)
	if err != nil {
		return err
	}
	idx := fieldIdxByCS(parent.WireClass, csRigObject)
	if idx < 0 || idx >= len(fields) || fields[idx].Val == nil {
		return nil
	}
	f5 := fields[idx].Val
	comps := rigCompsOf(f5)
	key, _, exists := rigCompKeyForGUID(comps, guid)
	if !exists {
		return nil
	}
	delete(comps, key)
	name, rt, _ := rigIdentity(f5)
	fields[idx].Val = buildRig153Like(f5, name, rt, comps, rigDepthOf(f5, 100), rigClipOf(f5))
	return updateItemFieldsTx(ctx, db, tx, parent, fields)
}

func (s *Session) pushBaitChange(change baitChange) {
	if len(change.Removed) > 0 {
		s.Push4_21(change.Removed)
	}
	s.Push4_22ItemGUIDs(change.Updated)
	if len(change.retired) > 0 {
		s.Push4_21(change.retired)
	}
}

// pushHookBaitChange 先让客户端从竿的 f5 解除旧饵引用（4/22 更新），再删除
// 饵实例（4/21）。咬钩/嘬饵扣饵走这条顺序，避免界面残留已消耗的钩饵（PR773）。
// 补挂来源堆的删除再新增仍走 pushBaitChange，顺序与这里相反，不改动来源堆口径。
func (s *Session) pushHookBaitChange(change baitChange) {
	s.Push4_22ItemGUIDs(change.Updated)
	if len(change.Removed) > 0 {
		s.Push4_21(change.Removed)
	}
}

func (s *Server) pushBaitedFish(sess *Session, f *RolledFish, rod string, rigType int64) bool {
	hook := f.HookGUID
	if hook == "" {
		hook = s.mountedHookGuid(s.dbCtx(), rod)
	}
	// 14/14 只是把鱼放进客户端水下行为系统，此时鱼还没有真正咬钩。
	// 若在这里删除钩饵并推 4/21、4/22，客户端会立即看到空钩，随后让鱼以
	// 14/12 f0=1 离场。饵必须保留到客户端用 14/11 确认中鱼后再扣除。
	return sess.Push14_14(f, hook, rod, rigType)
}

// consumeHookedBait 在客户端确认中鱼后扣除本次咬口使用的饵。
// FishGUID 作为事务幂等键，重复 14/11 不会重复扣除。
func (s *Server) consumeHookedBait(sess *Session, f *RolledFish, rod string) error {
	if sess == nil || f == nil || !f.BaitsKnown {
		return nil
	}
	change, err := s.consumeBaitEvent(sess.pushCtx(), sess.Userid, rod, f.FishGUID, strings.Fields(f.BaitGUIDs), false)
	if err != nil {
		return err
	}
	sess.pushHookBaitChange(change)
	return nil
}

// finishCatchBait 在收竿终局处理扣饵与补挂。入护或放生可能先于收竿，此时
// 仍由 14/5/14/6 完成扣饵；若 14/4 已结束，扣饵可能直到这次才成功，补挂
// 只重试竿上尚未完成的 rebait:/refill:，避免重复补挂。
func (s *Server) finishCatchBait(ctx *Ctx, fish *RolledFish, rod string, reeledIn bool) error {
	if err := s.consumeHookedBait(ctx.Sess, fish, rod); err != nil {
		return err
	}
	if !reeledIn || fish == nil || !fish.BaitsKnown || rod == "" {
		return nil
	}
	cctx := ctx.Sess.pushCtx()
	var pending bool
	if err := s.DB.SQL.QueryRowContext(cctx, `SELECT EXISTS(
		SELECT 1 FROM rod_setting WHERE guid=? AND (key LIKE 'rebait:%' OR key LIKE 'refill:%'))`, rod).Scan(&pending); err != nil {
		return err
	}
	if pending {
		s.reloadReelInBait(ctx, cctx, ctx.Sess.Userid, rod)
	}
	return nil
}

// consumeNibbleBait 处理“鱼碰到/嘬到饵但没中钩”的轻量消耗。
// 事件键加 :nibble，与同一条鱼的中钩扣饵分开，避免重放重复扣。
func (s *Server) consumeNibbleBait(sess *Session, f *RolledFish, rod string) error {
	if sess == nil || f == nil || !f.BaitsKnown {
		return nil
	}
	change, err := s.consumeBaitEvent(sess.pushCtx(), sess.Userid, rod,
		f.FishGUID+":nibble", strings.Fields(f.BaitGUIDs), false)
	if err != nil {
		return err
	}
	sess.pushHookBaitChange(change)
	return nil
}

func (s *Server) consumeCastBait(sess *Session, st *FishState) error {
	st.mu.Lock()
	rod, cast, castID := st.GearGuid, st.CastTs, st.CastID
	st.mu.Unlock()
	if s.DB == nil || rod == "" || cast.IsZero() {
		return nil
	}
	event := rod + ":cast:" + castID
	if castID == "" {
		// 升级前的在途快照可能已经扣料，重放必须命中原流水。
		event = fmt.Sprintf("%s:%d", rod, cast.UnixNano())
	}
	seen := map[string]bool{rod: true}
	queue := []string{rod}
	var ids []string
	for len(queue) > 0 && len(seen) <= 64 {
		parent := queue[0]
		queue = queue[1:]
		rows, err := s.DB.ListRigComponents(sess.pushCtx(), parent)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if seen[row.GUID] {
				continue
			}
			seen[row.GUID] = true
			ids = append(ids, row.GUID)
			queue = append(queue, row.GUID)
		}
	}
	change, err := s.consumeBaitEvent(sess.pushCtx(), sess.Userid, rod, event, ids, true)
	if err == nil {
		s.depositCastGroundbait(sess, st, change, event)
		// 本杆入水真正扣掉品类 30 的 PVA 棒，才算「抛掷了装备 PVA 棒的钓组」。
		// 重放时 consumeBaitEvent 返回的是同一份扣料回执，标记结果一致。
		pva := false
		for _, use := range change.Groundbait {
			if use.Category == catPVAStick {
				pva = true
				break
			}
		}
		st.mu.Lock()
		// 查库期间可能已重抛，不能把旧回执写到下一杆。
		if st.GearGuid == rod && st.CastID == castID && st.CastTs.Equal(cast) {
			st.PVAReady = pva
			if st.CastActive {
				sess.holdCastSupplies(rod, &change)
			}
		}
		st.mu.Unlock()
		sess.pushBaitChange(change)
	}
	return err
}

// reloadBaitForCast 只在下一次抛竿前补同种钩饵，不提前消耗搏鱼中的备用饵。
func (s *Server) reloadBaitForCast(ctx context.Context, uid int64, rod string) (baitChange, error) {
	out, err := s.reloadSlotBait(ctx, uid, rod)
	if err != nil {
		return baitChange{}, err
	}
	parent, err := s.DB.GetItemByGUID(ctx, rod)
	if err != nil {
		return out, err
	}
	if parent == nil {
		return out, nil
	}
	if parent.UID != uid {
		return out, fmt.Errorf("不能为其他玩家的钓组补饵")
	}
	rigType := s.rigTypeForWrite(ctx, rod)
	comps := s.storedRigComponents(ctx, rod)
	multi := hookPositionsIn(rigType, comps) > 1
	for ordinal := int64(0); ordinal < int64(baitSlotCountIn(rigType, comps)); ordinal++ {
		key := fmt.Sprintf("rebait:%d", ordinal)
		id, err := s.DB.GetRodSetting(ctx, rod, key)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return out, err
		}
		if id == "" {
			continue
		}
		request := rebaitRequest{ItemID: id}
		if strings.HasPrefix(id, "{") {
			if err := json.Unmarshal([]byte(id), &request); err != nil || request.ItemID == "" {
				return out, fmt.Errorf("自动补饵记录无效")
			}
			id = request.ItemID
		}
		comps := s.storedRigComponents(ctx, rod)
		occupied := false
		mountOrdinal := ordinal
		// 钩已随断线、断竿或拆卸离开钓组时，这条补饵请求作废：不能再把饵挂到
		// 没有钩的钓组上。旧格式记录没有 hook 字段：单钩钓组可推断唯一钩；
		// 多钩钓组无法确定挂哪只钩，按无法安全补饵处理。
		if request.HookGUID == "" {
			hooks := rigCompKeysOfCategory(comps, catHook)
			if multi || len(hooks) != 1 {
				if _, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, key); err != nil {
					return out, err
				}
				continue
			}
			request.HookGUID = comps[hooks[0]].GUID
		}
		hookKey, _, present := rigCompKeyForGUID(comps, request.HookGUID)
		if !present {
			if _, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, key); err != nil {
				return out, err
			}
			continue
		}
		if multi && request.HookGUID != "" {
			assignments, err := s.baitHookAssignments(ctx, rod, comps, false)
			if err != nil {
				return out, err
			}
			for _, bk := range rigCompKeysOfCategory(comps, catBait) {
				if assignments[comps[bk].GUID] == request.HookGUID {
					occupied = true
					break
				}
			}
			// 饵位按支线序号固定（rig55/56 的 350/351、rig57 的 300–302），
			// 用钩所在支线的序号定位；按剩余饵数追加会覆盖前面支线的饵位。
			if len(slotIndicesFor(rigType, catBait)) > 0 {
				mountOrdinal = rigCompOrdinal(hookKey)
				_, slotTaken := comps[rigCompKey(catBait, mountOrdinal)]
				occupied = occupied || slotTaken
			} else {
				mountOrdinal = int64(len(rigCompKeysOfCategory(comps, catBait)))
			}
		} else {
			_, occupied = comps[rigCompKey(catBait, ordinal)]
		}
		// 天平的 300 和链斗式的 300–302 都能换装拟饵，旧补挂不能挤掉新拟饵。
		if rigType == rigTypeMarineFlyingCollar || rigType == rigTypeMarinePaternoster {
			slots := slotIndicesFor(rigType, catBait)
			if mountOrdinal >= int64(len(slots)) {
				occupied = true // 天平旧档可能还留有第二饵位的请求。
			} else {
				for _, c := range comps {
					if c.Category == catLure && c.Extra == slots[mountOrdinal] {
						occupied = true
						break
					}
				}
			}
		}
		if occupied {
			if _, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, key); err != nil {
				return out, err
			}
			continue
		}
		rows, err := s.DB.SQL.QueryContext(ctx, `SELECT guid FROM item WHERE uid=? AND item_id=? AND container='backpack' AND qty>0 ORDER BY created_ts,guid`, uid, id)
		if err != nil {
			return out, err
		}
		var candidates []string
		for rows.Next() {
			var guid string
			if err := rows.Scan(&guid); err != nil {
				rows.Close()
				return out, err
			}
			candidates = append(candidates, guid)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		refilled := false
		for _, guid := range candidates {
			row, err := s.DB.GetItemByGUID(ctx, guid)
			if err != nil {
				return out, err
			}
			// 双颗玉米不能用单颗余量填掉补挂请求，继续找足量的同种库存。
			if qty := baitQuantity(row); qty <= 0 || qty == 1 && s.baitHookCount(ctx, rod, row) == 2 {
				continue
			}
			result := s.rigSetComponent(ctx, uid, rod, 27, guid, baitSlotBase(rigType)+mountOrdinal, rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true, KeepRebait: true})
			if result.Err != nil {
				return out, result.Err
			}
			if result.Rejected || result.MountedGUID == "" {
				return out, fmt.Errorf("自动补饵失败")
			}
			if request.HookGUID != "" {
				if err := s.DB.UpsertRodSetting(ctx, rod, "bait_hook:"+result.MountedGUID, request.HookGUID); err != nil {
					return out, err
				}
				if multi && !hasFixedMarineBaitSlots(rigType) {
					if err := s.orderBaitsByHook(ctx, uid, rod); err != nil {
						return out, err
					}
				}
			}
			if _, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM rod_setting WHERE guid=? AND key=?`, rod, key); err != nil {
				return out, err
			}
			out.Updated = append(out.Updated, rod, guid, result.MountedGUID)
			// 客户端只按「新增/移除」更新背包计数，直接推同 guid 的数量变化会被忽略，
			// 表现为钩上补了饵但背包数量不变。先移除来源栈再随更新段重新加入，
			// 强制客户端丢弃本地旧栈并采用新数量（与船票租用状态的刷新方式一致）。
			if !containsGUID(out.Removed, guid) {
				out.Removed = append(out.Removed, guid)
			}
			out.Removed = append(out.Removed, result.RemovedGUIDs...)
			refilled = true
			break
		}
		if !refilled {
			out.unfilledHook = true
		}
	}
	return out, nil
}

func (s *Server) orderBaitsByHook(ctx context.Context, uid int64, rod string) error {
	comps := s.storedRigComponents(ctx, rod)
	assignments, err := s.baitHookAssignments(ctx, rod, comps, false)
	if err != nil {
		return err
	}
	hookOrder := map[string]int64{}
	for _, key := range rigCompKeysOfCategory(comps, catHook) {
		hookOrder[comps[key].GUID] = rigCompOrdinal(key)
	}
	keys := rigCompKeysOfCategory(comps, catBait)
	for _, key := range keys {
		if _, ok := hookOrder[assignments[comps[key].GUID]]; !ok {
			return nil
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		return hookOrder[assignments[comps[keys[i]].GUID]] < hookOrder[assignments[comps[keys[j]].GUID]]
	})
	var baits []rigComp
	for _, key := range keys {
		baits = append(baits, comps[key])
		delete(comps, key)
	}
	for i, bait := range baits {
		bait.Ordinal = int64(i)
		comps[rigCompKey(catBait, int64(i))] = bait
	}
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	parent, err := getOwnedItemTx(ctx, tx, uid, rod)
	if err != nil {
		return err
	}
	fields, err := FieldsFromJSON(parent.FieldsJSON)
	if err != nil {
		return err
	}
	idx := fieldIdxByCS(parent.WireClass, csRigObject)
	if idx < 0 || idx >= len(fields) || fields[idx].Val == nil {
		return fmt.Errorf("钓组字段无效")
	}
	f5 := fields[idx].Val
	name, rt, _ := rigIdentity(f5)
	fields[idx].Val = buildRig153Like(f5, name, rt, comps, rigDepthOf(f5, 100), rigClipOf(f5))
	if err := updateItemFieldsTx(ctx, s.DB, tx, parent, fields); err != nil {
		return err
	}
	components := rigProjection(parent.WireClass, fields, fields[idx].Val)
	if err := s.DB.ReplaceRigComponentsTx(ctx, tx, rod, components); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Session) prepareBaitForCast(st *FishState, rod string) error {
	st.mu.Lock()
	busy := st.CastActive && st.Pending != nil && !st.Resolved
	st.mu.Unlock()
	if busy || s.Srv.DB == nil || rod == "" {
		return nil
	}
	change, err := s.Srv.reloadBaitForCast(s.pushCtx(), s.Userid, rod)
	if err == nil {
		s.finishCastSupplies(s.pushCtx(), rod, &change)
		s.pushBaitChange(change)
	}
	return err
}

// rigComponentGUIDsDeep 递归收集某品类在所有层级组件下的 GUID。
// 组件节点自身也可能带 csRigObject 子组件表（多层钓组），逐层下钻。
func (s *Server) rigComponentGUIDsDeep(ctx context.Context, root string, category int64) []string {
	var out []string
	visited := map[string]bool{}
	added := map[string]bool{}
	add := func(g string) {
		if g != "" && !added[g] {
			added[g] = true
			out = append(out, g)
		}
	}
	var walk func(node string)
	walk = func(node string) {
		if node == "" || visited[node] {
			return
		}
		visited[node] = true
		// 组件表有两个来源：竿自身的 f5 组件树（storedRigComponents）与
		// rig_component 关系表（多层挂载时子组件按 rig_guid 落库）。两者都要读。
		comps := s.storedRigComponents(ctx, node)
		for _, key := range rigCompKeysOfCategory(comps, category) {
			add(comps[key].GUID)
		}
		children := make([]string, 0, len(comps))
		for _, comp := range comps {
			if comp.GUID != "" {
				children = append(children, comp.GUID)
			}
		}
		if rows, err := s.DB.ListRigComponents(ctx, node); err == nil {
			for _, rc := range rows {
				if rc.GUID == "" {
					continue
				}
				if rc.Slot == category {
					add(rc.GUID)
				}
				children = append(children, rc.GUID)
			}
		}
		for _, child := range children {
			if !visited[child] {
				walk(child)
			}
		}
	}
	walk(root)
	return out
}
