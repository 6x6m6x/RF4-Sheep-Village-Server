package gameserver

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"rf4server/internal/proto"
)

// 会员时长物品：4/8 使用后按物品面额续期会员，并在同一事务里消耗物品。
// 物品定义 category 75，attrs.mgbjgaebnne 为天数（如 premium_3d=3、premium_7d=7）。
// 此前这类物品只回 800 快照，客户端提示成功但服务端没有任何入账逻辑。
// 非会员品类交回 hItemUse 的通用分支，保持原行为。

const (
	membershipItemCategory = int64(75)
	membershipDaysAttr     = "mgbjgaebnne"
)

func (s *Server) useMembershipItem(ctx *Ctx) ([]byte, bool) {
	if !s.requireDB(ctx) {
		return nil, false
	}
	if !hasItemUseArgs(ctx.Tree) {
		return nil, false
	}
	storage, hasStorage := ctx.ArgInt(0)
	arg := itemUseGUIDArg(ctx.Tree)
	if arg == nil {
		return nil, false
	}

	var tx *sql.Tx
	fail := func(message string) ([]byte, bool) {
		return failItemUse(ctx, tx, message)
	}
	failed := func(err error) ([]byte, bool) {
		ctx.Log.Warn("会员物品使用未完成", "err", err)
		return fail("物品使用未完成，请重试")
	}

	cctx, uid := ctx.Sess.pushCtx(), ctx.Sess.Userid
	var err error
	tx, err = beginEconomyTx(cctx, s.DB)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = tx.Rollback() }()

	row, def, err := resolveBackpackItemTx(cctx, tx, arg.Hex)
	if err != nil {
		return failed(err)
	}
	if def == nil || def.Category != membershipItemCategory {
		return nil, false
	}
	if message := validateOwnedBackpackItem(ctx, row, uid, storage, hasStorage, "只能使用自己背包中的会员物品"); message != "" {
		return fail(message)
	}
	days, ok := defAttrU64(def, membershipDaysAttr)
	if !ok || days == 0 || days > 3660 {
		return fail("会员时长无效")
	}
	now := time.Now().Unix()
	newExp, err := grantMembershipDaysTx(cctx, tx, uid, int64(days), now)
	if err != nil {
		return failed(err)
	}
	if err := addTxnTx(cctx, tx, uid, "membership_item", def.ItemID, row.GUID, 0, 0,
		fmt.Sprintf("+%d days -> %d", days, newExp)); err != nil {
		return failed(err)
	}
	if _, err := consumeItemQtyTx(cctx, tx, row, 1); err != nil {
		return failed(err)
	}

	updated, removed, err := buildConsumedItemSnapshot(row, def)
	if err != nil {
		return failed(err)
	}
	body, err := proto.EncodeValue(buildRigSnapshot800(nil, updated, removed), ctx.Sess.Table())
	if err != nil {
		return failed(err)
	}
	if err := tx.Commit(); err != nil {
		return failed(err)
	}
	scheduleBaitChangePush(ctx, row.GUID, updated, removed, func(change baitChange) {
		ctx.Sess.Push2_1()
		ctx.Sess.pushBaitChange(change)
	})
	ctx.Log.Info("4/8 使用会员时长物品", "item", def.ItemID, "days", days, "exp", newExp)
	return body, true
}

// grantMembershipDaysTx 在同一事务内续期会员：从当前未过期到期时间顺延；
// 永久会员(kind=2)不接受续期。
func grantMembershipDaysTx(ctx context.Context, tx *sql.Tx, uid, days, now int64) (int64, error) {
	if days <= 0 || days > 3660 {
		return 0, fmt.Errorf("会员天数无效")
	}
	var kind, exp int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(membership,0), COALESCE(membership_exp,0) FROM profile WHERE uid=?`, uid).
		Scan(&kind, &exp); err != nil {
		return 0, err
	}
	if kind == 2 {
		return 0, fmt.Errorf("当前角色已是永久会员")
	}
	base := now
	if kind == 1 && exp > base {
		base = exp
	}
	const maxUnix = 253402300799
	if base > maxUnix-days*86400 {
		return 0, fmt.Errorf("会员到期时间超出范围")
	}
	newExp := base + days*86400
	if _, err := tx.ExecContext(ctx,
		`UPDATE profile SET membership=1, membership_exp=?, updated_ts=? WHERE uid=?`,
		newExp, now, uid); err != nil {
		return 0, err
	}
	return newExp, nil
}
