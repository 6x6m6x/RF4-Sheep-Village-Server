package store

import (
	"context"
	"database/sql"
)

// dbtx 让仓储在连接池或调用方已有的事务上执行同一段 SQL。
type dbtx interface {
	SQLExecer
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// withTx 负责提交和回滚。fn 只使用传入的事务，返回错误或 panic 时回滚。
func (d *DB) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
