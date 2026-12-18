package store

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// 本文件是「旧账号 API 的兼容层」。
//
// 合并 upstream v0.1.13 后，账号体系的权威实现在 repos_account.go（gw_account 表，
// 含状态/备注/审计日志）。这里保留旧方法名与密码工具函数，底层统一改查 gw_account，
// 保证「个人中心注册 → 游戏登录 → 后台管理」三条链路读写同一张表。
//
// Account 类型与 ErrAccountExists 由 repos_account.go 定义，本文件不再重复声明。

// PasswordSHA1 把明文密码哈希为客户端登录使用的 SHA-1（40 位小写 hex）。
// 客户端登录只上传 SHA-1，服务端拿不到明文，密码复杂度策略只能在注册/改密入口强制。
func PasswordSHA1(password string) string {
	sum := sha1.Sum([]byte(password))
	return hex.EncodeToString(sum[:])
}

// ValidatePassword 密码策略：本地服只要求密码非空，不强制长度或字符组合。
// 这是相对上游（6-64 位）的本地定制，仅用于个人中心注册/改密。
func ValidatePassword(password string) error {
	if password == "" {
		return errors.New("密码不能为空")
	}
	return nil
}

// NormalizeUsername 统一用户名形态（裁剪空白）。
func NormalizeUsername(s string) string { return strings.TrimSpace(s) }

// AccountAt 账号创建时间的可读展示（前端兜底）。
func AccountAt(ts int64) time.Time { return time.Unix(ts, 0) }

// UnboundProfile 是有存档但没有登录账号的玩家（用户管理页灰显展示）。
type UnboundProfile struct {
	Userid int64  `json:"userid"`
	Name   string `json:"name"`
}

// ErrUseridTaken userid 已被其他账号绑定。
var ErrUseridTaken = errors.New("userid 已被其他账号绑定")

// AccountLookup 按用户名查账号；不存在返回 ok=false。底层走 gw_account。
func (s *DB) AccountLookup(ctx context.Context, username string) (userid int64, passSHA1 string, ok bool, err error) {
	a, found, err := s.LookupAccountByUsername(ctx, NormalizeUsername(username))
	if err != nil {
		return 0, "", false, err
	}
	if !found || a == nil {
		return 0, "", false, nil
	}
	return a.Userid, strings.ToLower(a.PasswordSHA1), true, nil
}

// AccountCreate 建号。底层走 gw_account。
// userid 是兼容层调用方算出的目标 uid；上游以 useridStart+1000 为基数分配，
// 这里换算回 useridStart，后续账号由上游 kv_seq 递增。
// 小于偏移量的历史测试 uid（如 42）无法用负基数表达，直接在 gw_account 落同号账号。
func (s *DB) AccountCreate(ctx context.Context, username, passSHA1 string, userid int64) error {
	if taken, _ := s.AccountUseridTaken(ctx, userid); taken {
		return ErrUseridTaken
	}
	if userid > 0 && userid < AccountUIDOffset {
		return s.createAccountWithUserid(ctx, username, passSHA1, userid)
	}
	base := userid - AccountUIDOffset
	if base < 0 {
		base = 0
	}
	_, err := s.CreateAccount(ctx, AccountInput{
		Username:     NormalizeUsername(username),
		PasswordSHA1: strings.ToLower(passSHA1),
		CreatedBy:    "self-register",
	}, base)
	return err
}

// createAccountWithUserid 用显式 userid 建号，供旧工具链/测试 uid 使用。
func (s *DB) createAccountWithUserid(ctx context.Context, username, passSHA1 string, userid int64) error {
	tx, err := s.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := float64(time.Now().Unix())
	name := NormalizeUsername(username)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO gw_account(userid, username, password_sha1, created_ts, status, note, created_by, updated_ts)
		VALUES(?,?,?,?,?,?,?,?)`,
		userid, name, strings.ToLower(passSHA1), now, AccountStatusActive, "", "legacy-import", now); err != nil {
		if isUniqueViolation(err) {
			return ErrAccountExists
		}
		return err
	}
	var seq string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, accountUIDSeqKey).Scan(&seq); err == nil {
		if n, convErr := strconv.ParseInt(seq, 10, 64); convErr == nil && n >= userid {
			// 已有更大的序号，保留。
		} else if _, err := tx.ExecContext(ctx, `UPDATE kv SET v=? WHERE k=?`, strconv.FormatInt(userid, 10), accountUIDSeqKey); err != nil {
			return err
		}
	} else if _, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?)`, accountUIDSeqKey, strconv.FormatInt(userid, 10)); err != nil {
		return err
	}
	if err := clearPlayerDeletionTombstone(ctx, tx, userid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO profile(uid, name, created_ts, updated_ts)
		VALUES(?, ?, ?, ?) ON CONFLICT (uid) DO NOTHING`, userid, name, now, now); err != nil {
		return err
	}
	return tx.Commit()
}

// AccountList 全量账号。底层走 gw_account。
func (s *DB) AccountList(ctx context.Context) ([]Account, error) {
	return s.ListAccounts(ctx)
}

// AccountSetPassword 重置密码（明文哈希为 SHA-1 后传入）。底层走 gw_account。
func (s *DB) AccountSetPassword(ctx context.Context, username, passSHA1 string) error {
	acc, found, err := s.LookupAccountByUsername(ctx, NormalizeUsername(username))
	if err != nil {
		return err
	}
	if !found || acc == nil {
		return sql.ErrNoRows
	}
	hash := strings.ToLower(passSHA1)
	_, err = s.UpdateAccount(ctx, acc.Userid, AccountUpdate{PasswordSHA1: &hash}, "self-service")
	return err
}

// AccountDelete 删号。底层走 gw_account。
func (s *DB) AccountDelete(ctx context.Context, username string) error {
	acc, found, err := s.LookupAccountByUsername(ctx, NormalizeUsername(username))
	if err != nil {
		return err
	}
	if !found || acc == nil {
		return sql.ErrNoRows
	}
	_, err = s.DeleteAccount(ctx, acc.Userid)
	return err
}

// AccountUseridTaken userid 是否已被账号占用。底层走 gw_account。
func (s *DB) AccountUseridTaken(ctx context.Context, userid int64) (bool, error) {
	_, found, err := s.LookupAccountByUserid(ctx, userid)
	return found, err
}

// NextUseridSeq 为新注册分配 userid：固定从 userid_start+AccountUIDOffset
// （默认 1000020）起，且始终大于现有 profile 最大 uid。老档续用原 uid，不占新号段。
func (s *DB) NextUseridSeq(ctx context.Context) (int64, error) {
	var maxUID int64
	if err := s.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(uid), 0) FROM profile`).Scan(&maxUID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// 与后台建号一致，优先遵循 kv.userid_start 覆盖。
	start := int64(1000001)
	var raw string
	if err := s.SQL.QueryRowContext(ctx, `SELECT v FROM kv WHERE k='userid_start'`).Scan(&raw); err == nil {
		if n, convErr := strconv.ParseInt(raw, 10, 64); convErr == nil && n > 0 {
			start = n
		}
	}
	next := start + AccountUIDOffset
	if maxUID+1 > next {
		next = maxUID + 1
	}
	return next, nil
}

// UnboundProfiles 列出已有存档但尚未绑定登录账号的玩家。底层走 gw_account。
func (s *DB) UnboundProfiles(ctx context.Context) ([]UnboundProfile, error) {
	rows, err := s.SQL.QueryContext(ctx, `
		SELECT p.uid, p.name FROM profile p
		LEFT JOIN gw_account a ON a.userid = p.uid
		WHERE a.userid IS NULL
		ORDER BY p.uid LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []UnboundProfile
	for rows.Next() {
		var u UnboundProfile
		if err := rows.Scan(&u.Userid, &u.Name); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// EnsureProfileName 仅在角色档案首次创建时把游戏内昵称初始化为账号用户名。
// 档案已存在时绝不覆盖 name——昵称归玩家自己管理。
func (s *DB) EnsureProfileName(ctx context.Context, userid int64, name string) error {
	now := float64(time.Now().Unix())
	_, err := s.SQL.ExecContext(ctx, `
		INSERT INTO profile(uid, name, created_ts, updated_ts)
		VALUES(?, ?, ?, ?) ON CONFLICT (uid) DO NOTHING`,
		userid, name, now, now)
	return err
}
