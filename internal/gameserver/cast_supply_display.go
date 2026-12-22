package gameserver

import (
	"context"
	"slices"

	"rf4server/internal/proto"
)

// 入水时库存和窝料已经结算。客户端仍持有挂件实例，本杆内只延后移除它们的通知。
func (s *Session) holdCastSupplies(rod string, change *baitChange) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if len(change.castSlots) > 0 {
		if s.castSupplies == nil {
			s.castSupplies = make(map[string][]rigComp)
		}
		s.castSupplies[rod] = change.castSlots
	}
	slots := s.castSupplies[rod]
	if len(slots) == 0 {
		return
	}
	// 同一入水回执可能重放，始终按当前竿已保留的 GUID 过滤。
	change.Removed = slices.DeleteFunc(change.Removed, func(id string) bool {
		return slices.ContainsFunc(slots, func(c rigComp) bool { return c.GUID == id })
	})
	if len(change.Removed) == 0 {
		change.Updated = slices.DeleteFunc(change.Updated, func(id string) bool { return id == rod })
	}
}

// 中鱼、嘬饵等刷新竿树时，只补齐发往当前客户端的显示引用，不改库存或竿实例。
func (s *Session) showCastSupplies(tree *proto.Value) {
	if tree == nil || tree.Class != "cnolibojkao" {
		return
	}
	guid := tree.Field(fieldIdxByCS(tree.Class, csGUID))
	rod := guid.GuidHex()
	s.stateMu.Lock()
	slots := s.castSupplies[rod]
	s.stateMu.Unlock()
	if len(slots) == 0 {
		return
	}
	field := rigF5Field(tree.Fields, tree.Class)
	if field == nil || field.Val == nil || field.Val.FieldCount() <= 2 || field.Val.Fields[2].Val == nil {
		return
	}
	comps := rigCompsOf(field.Val)
	for _, slot := range slots {
		key := rigCompKey(slot.Category, slot.Ordinal)
		if _, occupied := comps[key]; !occupied {
			comps[key] = slot
		}
	}
	_, rt, _ := rigIdentity(field.Val)
	field.Val.Fields[2].Val.Items = sortedRigCompItems(comps, rt)
}

// 收竿、剪线或断件终止本杆时，取走本竿待清理的显示引用。其他竿仍可在水中。
func (s *Session) takeCastSupplies(rod string) []string {
	s.stateMu.Lock()
	slots := s.castSupplies[rod]
	delete(s.castSupplies, rod)
	s.stateMu.Unlock()
	var ids []string
	for _, slot := range slots {
		ids = append(ids, slot.GUID)
	}
	return ids
}

// 收竿或直接重抛时采用实际补挂结果。库存耗尽也要用更新的竿版本清除水中图标。
func (s *Session) finishCastSupplies(ctx context.Context, rod string, change *baitChange) {
	change.retired = s.takeCastSupplies(rod)
	if len(change.retired) == 0 {
		return
	}
	if !containsGUID(change.Updated, rod) {
		if err := s.Srv.bumpRodVersion(ctx, s.Userid, rod); err != nil {
			s.log.Warn("收竿后刷新小药和 PVA 显示失败", "rod", shortGUID(rod), "err", err)
		}
		change.Updated = append(change.Updated, rod)
	}
}

// bumpRodVersion 按我方 API 刷新竿物品版本（上游 978 的 finishCastSupplies 用）。
// 只改 fields 触发版本号递增，不改任何扣料/钓组结构。
func (s *Server) bumpRodVersion(ctx context.Context, uid int64, guid string) error {
	tx, err := s.DB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := getOwnedItemTx(ctx, tx, uid, guid)
	if err != nil {
		return err
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return err
	}
	if err := updateItemFieldsTx(ctx, s.DB, tx, row, fields); err != nil {
		return err
	}
	return tx.Commit()
}
