package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"rf4server/internal/store"
)

type uniqueAwardOpts struct {
	uid         int64
	key         string
	itemID      string
	container   string
	grantErrMsg string
}

// issueUniqueAwardItem 只在首次发放并提交成功时返回物品，已发过或已持有时返回 (nil, nil)。
func (s *Server) issueUniqueAwardItem(ctx context.Context, opts uniqueAwardOpts) (*store.Item, error) {
	uid, key, itemID := opts.uid, opts.key, opts.itemID
	if _, done, kerr := s.DB.KVGet(ctx, key); kerr != nil && !errors.Is(kerr, sql.ErrNoRows) {
		return nil, kerr
	} else if done {
		return nil, nil
	}
	// 标记丢了但物品还在时只补标记，不再发第二枚。
	var owned int64
	if err := s.DB.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM item WHERE uid=? AND item_id=?`, uid, itemID).Scan(&owned); err != nil {
		return nil, err
	}
	if owned > 0 {
		_ = s.DB.KVSet(ctx, key, "present")
		return nil, nil
	}
	it, err := s.prepareNewItem(ctx, uid, itemID, opts.container, 1, "")
	if err != nil {
		return nil, err
	}
	// prepareNewItem 只构造物品对象，不落库——真正写进 item 表必须走
	// grantPreparedItemTx，并且和 kv 幂等标记放在同一个事务里，否则会出现
	// 「标记写了、物品没进包」的半成品状态（之后巡检认为已发，永久不发）。
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO kv(k,v) VALUES(?,?)`,
		key, strconv.FormatInt(time.Now().Unix(), 10))
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		// 并发巡检/结算已经抢到这一枚，静默跳过。
		return nil, nil
	}
	row, _, err := grantPreparedItemTx(ctx, tx, it, false)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opts.grantErrMsg, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return row, nil
}
