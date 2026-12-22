package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// naturalBaitHookTx 在装配事务内只读当前钩饵归属，不通过独立连接修复映射（982）。
func naturalBaitHookTx(ctx context.Context, tx *sql.Tx, rod string, rt int64, comps map[int64]rigComp, bait rigComp) (string, error) {
	if branch, fixed := fixedMarineBranchOrdinal(rt, catBait, bait.Extra); fixed {
		return comps[rigCompKey(catHook, branch)].GUID, nil
	}
	hooks := rigCompKeysOfCategory(comps, catHook)
	if len(hooks) == 0 {
		return "", nil
	}
	if hookPositionsIn(rt, comps) == 1 {
		return comps[hooks[0]].GUID, nil
	}
	if anchors, ok := hookAnchorsFromComps(comps, hooks); ok {
		if hook, found := anchors.anchorOf(bait.Extra); found {
			return hook, nil
		}
	}
	var hook string
	err := tx.QueryRowContext(ctx, "SELECT value FROM rod_setting WHERE guid=? AND key=?", rod, "bait_hook:"+bait.GUID).Scan(&hook)
	if err != nil && err != sql.ErrNoRows {
		return "", err
	}
	if hook == "" && len(rigCompKeysOfCategory(comps, catBait)) == len(hooks) {
		hook = comps[rigCompKey(catHook, bait.Ordinal)].GUID
	}
	return hook, nil
}

var errHookTooLarge = errors.New("鱼钩超过该鱼饵允许的最大钩号")

// checkMountedHookSizeTx 按最终装配校验钩号上限，拒绝时整个装配回滚（982）。
func checkMountedHookSizeTx(ctx context.Context, tx *sql.Tx, rod string, rig *proto.Value, mounted string) error {
	_, rt, _ := rigIdentity(rig)
	comps := rigCompsOf(rig)
	for _, key := range rigCompKeysOfCategory(comps, catBait) {
		bait := comps[key]
		hook, err := naturalBaitHookTx(ctx, tx, rod, rt, comps, bait)
		if err != nil {
			return err
		}
		if hook == "" || (hook != mounted && bait.GUID != mounted) {
			continue
		}
		hookRow, err := getItemTx(ctx, tx, hook)
		if err != nil {
			return err
		}
		baitRow, err := getItemTx(ctx, tx, bait.GUID)
		if err != nil {
			return err
		}
		hookDef, err := store.LookupItemDefForItem(ctx, tx, hookRow)
		if err != nil {
			return err
		}
		baitDef, err := store.LookupItemDefForItem(ctx, tx, baitRow)
		if err != nil {
			return err
		}
		if limit := itemDefInt(baitDef, baitAttrFlavor); limit > 0 && itemDefInt(hookDef, gearAttrHookSize) > limit {
			return errHookTooLarge
		}
	}
	return nil
}

// mountStack 只处理计件物品。换装可能要先把旧子件并回同一堆，
// 所以退回、取用、父件引用和投影共用一个事务。
func (s *Server) mountStack(ctx context.Context, uid int64, parentGUID, itemGUID string, slot, extra, n int64, opts rigSetOpts) (*rigSetResult, error) {
	hand := opts.HanditemFullStack && !opts.SplitStack
	one := hand && s.tunableF("handitem_load_one", 1) != 0
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 先取写锁，再核对选槽依据并读取最新库存。空更新不触发物品行触发器。
	if _, err := tx.ExecContext(ctx, "UPDATE item SET qty=qty WHERE 0"); err != nil {
		return nil, err
	}
	current, err := getOwnedItemTx(ctx, tx, uid, parentGUID)
	if err != nil {
		return nil, err
	}
	fields, err := FieldsFromJSON(current.FieldsJSON)
	if err != nil {
		return nil, err
	}
	def, err := itemDefByNumericIDTx(ctx, tx, current.NumericID)
	if err != nil {
		return nil, err
	}
	rt := defaultRigTypeForDef(def)
	field := rigF5Field(fields, current.WireClass)
	comps := map[int64]rigComp{}
	if field != nil {
		if _, typ, ok := rigIdentity(field.Val); ok {
			rt = typ
		}
		comps = rigCompsOf(field.Val)
	} else {
		if fieldIdxByCS(current.WireClass, csRigObject) >= 0 {
			return nil, fmt.Errorf("竿缺少钓组字段")
		}
		rows, err := s.DB.ListRigComponentsTx(ctx, tx, parentGUID)
		if err != nil {
			return nil, err
		}
		for _, rc := range rows {
			comps[rigCompKey(rc.Slot, rc.Ordinal)] = rigComp{Category: rc.Slot, Ordinal: rc.Ordinal, GUID: rc.GUID, Extra: rc.Extra}
		}
	}
	ordinal, oldGUID := selectRigTarget(comps, rt, slot, itemGUID, extra, 0)
	res := &rigSetResult{}
	var prev *rigReleased
	if oldGUID != "" && oldGUID != itemGUID {
		prev, err = s.releaseForMountTx(ctx, tx, current, oldGUID)
		if err != nil {
			return nil, err
		}
	}
	src, err := getOwnedItemTx(ctx, tx, uid, itemGUID)
	if err != nil {
		return nil, err
	}
	if oldGUID == itemGUID && (src.Container != "rig" || src.RigGUID != parentGUID) {
		return nil, fmt.Errorf("重挂物品归属已变化")
	}
	if oldGUID != itemGUID && (src.Container != "backpack" || src.RigGUID != "") {
		return nil, fmt.Errorf("来源堆已不在背包")
	}
	childFields, err := stackFields(src)
	if err != nil {
		return nil, err
	}
	var take int64
	var source string
	switch {
	case oldGUID == itemGUID: // 已挂载子件重挂，不能再拆分。
	case hand:
		take, source = materializeHanditemChild(src, one)
	default:
		take, source = splitMountableChild(src, n)
	}
	mounted := src
	if take > 0 {
		mounted, err = s.createMountedChildTx(ctx, tx, src, childFields, parentGUID, source, take, slot)
		if err != nil {
			return nil, err
		}
	} else {
		if err := setMountFields(src, childFields, parentGUID, slot); err != nil {
			return nil, err
		}
		if err := expectOne(tx.ExecContext(ctx, "UPDATE item SET fields_json=?,rig_guid=?,container='rig',slot=? WHERE guid=?", src.FieldsJSON, parentGUID, slot, src.GUID)); err != nil {
			return nil, err
		}
	}
	comp := rigComp{Category: slot, Ordinal: ordinal, GUID: mounted.GUID, Extra: extra}
	if err := s.saveStackMountTx(ctx, tx, current, def, fields, rt, comp, oldGUID, opts, res); err != nil {
		return nil, err
	}
	if field != nil && (slot == catHook || slot == catBait) {
		if err := checkMountedHookSizeTx(ctx, tx, current.GUID, field.Val, mounted.GUID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	res.MountedGUID = mounted.GUID
	if err := s.stackMountSnapshot(ctx, res, prev, current, mounted, src, hand); err != nil {
		return nil, fmt.Errorf("装配已提交，快照生成失败: %w", err)
	}
	return res, nil
}

// 普通单件原样挂装。部分拆分才保留来源，整堆挂装避免客户端级联移除子件。
func splitMountableChild(src *store.Item, n int64) (int64, string) {
	if src.Qty == 1 {
		return 0, ""
	}
	if n >= src.Qty {
		return src.Qty, ""
	}
	return max(n, 1), src.GUID
}

// 手持工具即使只剩一份也要创建子件，换弹时独立退回背包。
func materializeHanditemChild(src *store.Item, one bool) (int64, string) {
	if one {
		return 1, ""
	}
	return src.Qty, ""
}

// setStackCountFields 处理通用余量和小药等双槽。成品窝料还有独立的显示镜像。
func setMountedCount(class string, fields []proto.Field, count int64) bool {
	if m := qtyMirrorIdx(class); m >= len(fields) {
		return false
	}
	if !setStackCountFields(class, fields, count) {
		return false
	}
	if class == feedMixWireClass {
		return setItemQty(class, fields, uint64(count))
	}
	return true
}

func stackFields(row *store.Item) ([]proto.Field, error) {
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return nil, err
	}
	qty, ok := itemStackQtyValue(row.WireClass, fields)
	if !ok || row.Qty <= 0 || int64(qty) != row.Qty {
		return nil, fmt.Errorf("计件数量无效或与库存不符: %s", row.ItemID)
	}
	if metaQtyFamily(row.WireClass) {
		if m := itemQtyFieldIdx(row.WireClass); m < 0 || m >= len(fields) {
			return nil, fmt.Errorf("缺少数量镜像: %s", row.ItemID)
		}
	}
	return fields, nil
}

// buildMountedChild 原地填写从来源 JSON 独立解析的 fields，返回尚未入库的子件。
// 取量和来源引用由调用方决定。写回来源时仍使用 src 的原始快照。
func buildMountedChild(src *store.Item, fields []proto.Field, parent, source string, take, slot int64) (*store.Item, error) {
	child := &store.Item{
		GUID: NewItemGUID(), UID: src.UID, ItemID: src.ItemID, NumericID: src.NumericID,
		WireClass: src.WireClass, TypeID: src.TypeID, Qty: take,
		Durability: src.Durability, Workmanship: src.Workmanship, CreatedTS: float64(time.Now().Unix()),
	}
	if !setMountedCount(src.WireClass, fields, take) {
		return nil, fmt.Errorf("无法设置子件数量")
	}
	for cs, value := range map[string]string{csGUID: child.GUID, csSplitSource: source} {
		idx := fieldIdxByCS(src.WireClass, cs)
		// 转环、沉子等计件类没有来源堆字段。已声明的字段仍须校验快照布局。
		if cs == csSplitSource && idx < 0 {
			continue
		}
		if idx < 0 || idx >= len(fields) || (fields[idx].Op != "GUID16" && fields[idx].Op != "OPTGUID") {
			return nil, fmt.Errorf("子件缺少字段 %s", cs)
		}
		fields[idx].Hex = value
	}
	if c := fieldIdxByCS(src.WireClass, csCreated); c >= 0 && c < len(fields) {
		fields[c].Num = ptrU64(uint64(netTicksNow()))
	}
	if err := setMountFields(child, fields, parent, slot); err != nil {
		return nil, err
	}
	return child, nil
}

func (s *Server) createMountedChildTx(ctx context.Context, tx *sql.Tx, src *store.Item, fields []proto.Field, parent, source string, take, slot int64) (*store.Item, error) {
	child, err := buildMountedChild(src, fields, parent, source, take, slot)
	if err != nil {
		return nil, err
	}
	if err := insertItemTx(ctx, tx, child); err != nil {
		return nil, err
	}
	if err := cloneGroundbaitRecipeTx(ctx, tx, src.GUID, child.GUID, take == src.Qty); err != nil {
		return nil, err
	}
	if take == src.Qty {
		if err := expectOne(tx.ExecContext(ctx, "DELETE FROM item WHERE guid=?", src.GUID)); err != nil {
			return nil, err
		}
		src.Qty = 0
	} else if err := s.setStackCountTx(ctx, tx, src, src.Qty-take); err != nil {
		return nil, err
	}
	return child, nil
}

func setMountFields(row *store.Item, fields []proto.Field, parent string, slot int64) error {
	p := fieldIdxByCS(row.WireClass, csParent)
	if p < 0 || p >= len(fields) || (fields[p].Op != "OPTGUID" && fields[p].Op != "GUID16") {
		return fmt.Errorf("挂装物品父件字段无效")
	}
	fields[p].Hex = parent
	if i := fieldIdxByCS(row.WireClass, csSlotEnum); i >= 0 && i < len(fields) && fieldOpAt(row.WireClass, i) == "BYTE" {
		fields[i].Num = ptrU64(4)
	}
	bumpCreatedTicks(fields, row.WireClass)
	fj, err := FieldsToJSON(fields)
	if err != nil {
		return err
	}
	row.FieldsJSON, row.RigGUID, row.Container, row.Slot = fj, parent, "rig", slot
	return nil
}

// 仅换装时使用。与普通卸载一样，来源仍可用时并回，否则整件退回。
func (s *Server) releaseForMountTx(ctx context.Context, tx *sql.Tx, parent *store.Item, guid string) (*rigReleased, error) {
	old, err := getOwnedItemTx(ctx, tx, parent.UID, guid)
	if err != nil {
		return nil, err
	}
	if old.Container != "rig" || old.RigGUID != parent.GUID {
		return nil, fmt.Errorf("旧组件归属已变化")
	}
	if source := splitSourceGUID(old); len(source) == 32 && source != guid {
		src, err := getOwnedItemTx(ctx, tx, parent.UID, source)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if src != nil && src.NumericID == old.NumericID && src.Container == "backpack" && src.RigGUID == "" && src.Qty > 0 {
			if _, err := stackFields(src); err != nil {
				return nil, err
			}
			if _, err := stackFields(old); err != nil {
				return nil, err
			}
			if err := s.setStackCountTx(ctx, tx, src, src.Qty+old.Qty); err != nil {
				return nil, err
			}
			if err := expectOne(tx.ExecContext(ctx, "DELETE FROM item WHERE guid=?", guid)); err != nil {
				return nil, err
			}
			if err := deleteMountRecipeTx(ctx, tx, guid); err != nil {
				return nil, err
			}
			return &rigReleased{GUID: guid, SourceGUID: source}, nil
		}
	}
	if err := s.detachComponentToBackpackTx(ctx, tx, old); err != nil {
		return nil, err
	}
	var returned bool
	if err := tx.QueryRowContext(ctx, "SELECT container='backpack' AND slot=0 AND rig_guid IS NULL FROM item WHERE guid=?", guid).Scan(&returned); err != nil {
		return nil, err
	}
	if !returned {
		return nil, fmt.Errorf("原组件未退回背包")
	}
	return &rigReleased{GUID: guid, Returned: true}, nil
}

func (s *Server) saveStackMountTx(ctx context.Context, tx *sql.Tx, parent *store.Item, def *store.ItemDef, fields []proto.Field, rt int64, comp rigComp, oldGUID string, opts rigSetOpts, res *rigSetResult) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rig WHERE guid=?)", parent.GUID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if err := expectOne(tx.ExecContext(ctx, `INSERT INTO rig(guid,uid,rig_type,name,fields_json,created_ts)
 VALUES(?,?,?,'','{}',?)`, parent.GUID, parent.UID, rt, float64(time.Now().Unix()))); err != nil {
			return err
		}
	}
	field := rigF5Field(fields, parent.WireClass)
	if field == nil {
		if opts.ParentType == familyHanditem && handitemWireClasses[parent.WireClass] {
			if len(fields) <= handitemLoadedIdx || fields[handitemLoadedIdx].Op != "OPTGUID" {
				return fmt.Errorf("装填引用字段无效")
			}
			fields[handitemLoadedIdx].Hex = comp.GUID
			if err := updateItemFieldsTx(ctx, s.DB, tx, parent, fields); err != nil {
				return err
			}
		}
		return expectOne(tx.ExecContext(ctx, `INSERT INTO rig_component(rig_guid,slot,ordinal,guid,extra) VALUES(?,?,?,?,?)
   ON CONFLICT(rig_guid,slot,ordinal) DO UPDATE SET guid=excluded.guid,extra=excluded.extra`, parent.GUID, comp.Category, comp.Ordinal, comp.GUID, comp.Extra))
	}
	stored := field.Val
	name, _, _ := rigIdentity(stored)
	if name == "" {
		name = rigNameForType(rt)
	}
	depth := rigF5Depth(stored, name, rt)
	comps := rigCompsOf(stored)
	var displaced []string
	release := func(guid string) { displaced = append(displaced, guid) }
	placeRigComponent(comps, rt, comp, release)
	if comp.Category == catLure && marineHookSlotLure(rt, comp.Extra) {
		// 弓角自带钩。只退回同支线 300–302 的拟饵/海饵，保留 325–327 的吸引成分。
		branch := comp.Extra - 250
		for key, c := range comps {
			if c.Extra != 300+branch || (c.Category != catLure && c.Category != catBait) {
				continue
			}
			delete(comps, key)
			release(c.GUID)
			if err := deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", "bait_hook:"+c.GUID); err != nil {
				return err
			}
		}
		if err := deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", fmt.Sprintf("rebait:%d", branch)); err != nil {
			return err
		}
	}
	if !rigTypeFitsInstalledComps(rt, comps) {
		var explicit bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rod_setting WHERE guid=? AND key='rig_type_explicit' AND value='1')", parent.GUID).Scan(&explicit); err != nil {
			return err
		}
		if !explicit {
			if fitted, ok := fitMountedRig(def, comps); ok {
				rt = fitted
				if mapped := rigNameForType(rt); mapped != "" {
					name = mapped
				}
				if err := expectOne(tx.ExecContext(ctx, "UPDATE rig SET rig_type=? WHERE guid=?", rt, parent.GUID)); err != nil {
					return err
				}
			}
		}
	}
	field.Op = "VAL"
	field.Val = rigF5Rebuild(stored, name, rt, comps, depth, rigClipOf(stored))
	// 按实际 f5 数组顺序重新取序号，和 reconcileRigProjection 保持一致。
	comps = rigCompsOf(field.Val)
	changed := normalizeBaitIndexes(rt, comps)
	if dedupeRigSlots(rt, comps, release) || changed {
		field.Val = rigF5Rebuild(field.Val, name, rt, comps, depth, rigClipOf(field.Val))
	}
	for _, guid := range displaced {
		if guid == comp.GUID {
			return fmt.Errorf("新组件槽位冲突")
		}
		rel, err := s.releaseForMountTx(ctx, tx, parent, guid)
		if err != nil {
			return err
		}
		res.Released = append(res.Released, rel)
	}
	if err := updateItemFieldsTx(ctx, s.DB, tx, parent, fields); err != nil {
		return err
	}
	if err := s.DB.ReplaceRigComponentsTx(ctx, tx, parent.GUID, rigProjection(parent.WireClass, fields, field.Val)); err != nil {
		return err
	}
	if comp.Category != catBait {
		return nil
	}
	if !opts.KeepRebait {
		key := fmt.Sprintf("rebait:%d", comp.Ordinal)
		if _, err := tx.ExecContext(ctx, "DELETE FROM rod_setting WHERE guid=? AND key=?", parent.GUID, key); err != nil {
			return err
		}
		var pending bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rod_setting WHERE guid=? AND key=?)", parent.GUID, key).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return fmt.Errorf("补饵记录未清理")
		}
	}
	var oldHook string
	err := tx.QueryRowContext(ctx, "SELECT value FROM rod_setting WHERE guid=? AND key=?", parent.GUID, "bait_hook:"+oldGUID).Scan(&oldHook)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if hook := mountedBaitHook(rigCompsOf(field.Val), oldHook, comp.Ordinal); hook != "" {
		return expectOne(tx.ExecContext(ctx, `INSERT INTO rod_setting(guid,key,value,updated_ts) VALUES(?,?,?,?)
   ON CONFLICT(guid,key) DO UPDATE SET value=excluded.value,updated_ts=excluded.updated_ts`, parent.GUID, "bait_hook:"+comp.GUID, hook, float64(time.Now().Unix())))
	}
	return nil
}

func (s *Server) stackMountSnapshot(ctx context.Context, res *rigSetResult, prev *rigReleased, parent, mounted, src *store.Item, hand bool) error {
	var snapshotErr error
	tree := func(row *store.Item) *proto.Value {
		t, err := s.itemTree(ctx, row)
		if err != nil {
			snapshotErr = err
		}
		return t
	}
	fill := func(rel *rigReleased) {
		guid := rel.SourceGUID
		if rel.Returned {
			guid = rel.GUID
		}
		row, err := s.DB.GetItemByGUID(ctx, guid)
		if err != nil {
			snapshotErr = err
			return
		}
		if rel.Returned {
			rel.ReturnTree = tree(row)
		} else {
			rel.SourceTree = tree(row)
		}
	}
	source := func() {
		if mounted == src {
			return
		}
		if src.Qty == 0 {
			res.RemovedGUIDs = append(res.RemovedGUIDs, src.GUID)
		} else {
			res.SourceGUID = src.GUID
			res.SourceTree = tree(src)
			res.UpdatedTrees = append(res.UpdatedTrees, res.SourceTree)
		}
	}
	if hand {
		source()
	}
	for _, rel := range res.Released {
		fill(rel)
		if !rel.Returned {
			// 联动卸下的拆分子件已并回来源堆，客户端也要移除旧实例。
			res.RemovedGUIDs = append(res.RemovedGUIDs, rel.GUID)
		}
	}
	if prev != nil {
		if prev.Returned {
			fill(prev)
			res.ReplacedToBackpack = prev.GUID
			res.UpdatedTrees = append(res.UpdatedTrees, prev.ReturnTree)
		} else {
			res.RemovedGUIDs = append(res.RemovedGUIDs, prev.GUID)
			if prev.SourceGUID != src.GUID {
				fill(prev)
				res.UpdatedTrees = append(res.UpdatedTrees, prev.SourceTree)
				res.Released = append([]*rigReleased{prev}, res.Released...)
			}
		}
	}
	if !hand {
		source()
	}
	if mounted != src || len(splitSourceGUID(mounted)) == 32 {
		res.AddedTrees = []*proto.Value{tree(mounted)}
	} else {
		res.UpdatedTrees = append([]*proto.Value{tree(mounted)}, res.UpdatedTrees...)
	}
	res.UpdatedTrees = append(res.UpdatedTrees, tree(parent))
	res.UpdatedTrees = append(res.UpdatedTrees, releasedReturnTrees(res.Released)...)
	return snapshotErr
}

// refundSplitChildAtomic 把"删除拆分件 + 余量退回来源堆"放进同一个 SQLite
// 写事务（PR824）：任一步失败则整体回滚，数量既不多出也不少掉。
//
// 由于 store.DB 只有一个连接，事务持有期间不能再调用 store.DB 方法，因此
// 归属判定、来源堆读取和数量计算全部在开启事务之前完成；事务内只执行写入。
// 调用方负责在成功后用 s.itemTree 生成返回给客户端的快照。
//
// 返回 (来源堆GUID, 退回后数量, 是否原子处理)。ok=false 表示该子件不适用
// 退堆路径（非拆分件或来源堆失效），调用方应回落到原有退回背包逻辑。
func (s *Server) refundSplitChildAtomic(ctx context.Context, child *store.Item) (string, int64, bool, error) {
	if child == nil || !s.refundableSplitChild(ctx, child) {
		return "", 0, false, nil
	}
	srcGUID := splitSourceGUID(child)
	src, err := s.DB.GetItemByGUID(ctx, srcGUID)
	if err != nil || src == nil {
		return "", 0, false, nil
	}
	refund := s.stackCountOf(ctx, child)
	if refund < 1 {
		refund = 1
	}
	newQty := s.stackCountOf(ctx, src) + refund

	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return "", 0, true, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.DB.DeleteItemCascadeTx(ctx, tx, child.GUID); err != nil {
		return "", 0, true, err
	}
	if err := s.setStackCountTx(ctx, tx, src, newQty); err != nil {
		return "", 0, true, err
	}
	if err := tx.Commit(); err != nil {
		return "", 0, true, err
	}
	return srcGUID, newQty, true, nil
}
