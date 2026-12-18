package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// 昵称即登录名：账号名必须容纳游戏内昵称的全部合法字符（中文、空格、符号等），
// 因此统一只挡控制字符，长度与 profile.name 对齐为 24 个字符。
const AccountNameMaxRunes = 24

// ValidAccountName 校验统一的账号名/昵称，返回空串表示合法。
// 老号（迁移自 profile.name）与新号（自助注册/后台建号）共用这一套规则。
func ValidAccountName(name string) string {
	if name == "" {
		return "账号名不能为空"
	}
	if utf8.RuneCountInString(name) > AccountNameMaxRunes {
		return fmt.Sprintf("账号名最多 %d 个字符", AccountNameMaxRunes)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "账号名不能包含控制字符"
		}
	}
	return ""
}

// UsernameTakenByOther 判断昵称是否已被别的 uid 占用（大小写不敏感）。
// 昵称即登录名，gw_account.username 有 UNIQUE 约束，改名必须提前检查以免撞库报错。
func (d *DB) UsernameTakenByOther(ctx context.Context, name string, uid int64) (bool, error) {
	var other int64
	err := d.SQL.QueryRowContext(ctx,
		`SELECT userid FROM gw_account WHERE username=? AND userid<>?`, name, uid).Scan(&other)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

// RenameAccountTx 在调用方事务内同步游戏昵称与登录名，确保「昵称 + 密码」始终可登录。
// 调用方负责金币扣款、流水与事务提交/回滚；未绑定账号的老档只改 profile.name。
func RenameAccountTx(ctx context.Context, tx *sql.Tx, uid int64, name string, now int64) error {
	if uid <= 0 {
		return fmt.Errorf("玩家编号无效")
	}
	if reason := ValidAccountName(name); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	var other int64
	err := tx.QueryRowContext(ctx,
		`SELECT userid FROM gw_account WHERE username=? AND userid<>?`, name, uid).Scan(&other)
	if err == nil {
		return ErrAccountExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE profile SET name=?, updated_ts=? WHERE uid=?`, name, float64(now), uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE gw_account SET username=?, updated_ts=? WHERE userid=?`, name, float64(now), uid); err != nil {
		if isUniqueViolation(err) {
			return ErrAccountExists
		}
		return err
	}
	return nil
}

// RenameAccount 自带事务的改名入口，供无外部事务的调用方（如客户端 3/20）使用。
func (d *DB) RenameAccount(ctx context.Context, uid int64, name string, now int64) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := RenameAccountTx(ctx, tx, uid, name, now); err != nil {
		return err
	}
	return tx.Commit()
}
