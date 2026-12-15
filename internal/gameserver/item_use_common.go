package gameserver

import (
	"context"
	"database/sql"
	"errors"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 技能书和会员物品读取 storage 的时机不同，参数列表和 GUID 分开检查。
func hasItemUseArgs(tree *proto.Value) bool {
	return tree != nil && tree.Kind == proto.KindArgs && len(tree.Items) == 2
}

func itemUseGUIDArg(tree *proto.Value) *proto.Value {
	arg := tree.ArgItem(1)
	if arg == nil || arg.Kind != proto.KindGuid || !validRigGUID(arg.Hex) {
		return nil
	}
	return arg
}

// 实例或定义缺行时返回空结果，交给后续处理器。其它错误由调用方回复失败。
func resolveBackpackItemTx(ctx context.Context, tx *sql.Tx, guid string) (*store.Item, *store.ItemDef, error) {
	row, err := getItemTx(ctx, tx, guid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	def, err := itemDefByNumericIDTx(ctx, tx, row.NumericID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return row, def, err
}

func validateOwnedBackpackItem(ctx *Ctx, row *store.Item, uid int64, storage uint64, hasStorage bool, message string) string {
	if ctx.Sess.Closed() {
		return "会话已关闭，请重新连接"
	}
	if !hasStorage || storage != 0 || row.UID != uid || row.Container != "backpack" || row.RigGUID != "" {
		return message
	}
	return ""
}

func failItemUse(ctx *Ctx, tx *sql.Tx, message string) ([]byte, bool) {
	if tx != nil {
		_ = tx.Rollback()
	}
	ctx.ReplyFailure("System.InvalidOperationException", message)
	return nil, true
}

func buildConsumedItemSnapshot(row *store.Item, def *store.ItemDef) (updated []*proto.Value, removed []string, err error) {
	if row.Qty == 0 {
		return nil, []string{row.GUID}, nil
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return nil, nil, err
	}
	tree := proto.Obj(row.WireClass, uint32(row.TypeID), fields...)
	stateFlagsZeroFill(row.WireClass, tree, def)
	return []*proto.Value{tree}, nil, nil
}

// 提交后固定本次变更，附加推送与背包推送的先后顺序由各处理器决定。
func scheduleBaitChangePush(ctx *Ctx, guid string, updated []*proto.Value, removed []string, push func(baitChange)) {
	change := baitChange{Removed: removed}
	if len(updated) > 0 {
		change.Updated = []string{guid}
	}
	ctx.AfterResponse(func() { push(change) })
}
