package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// ---- 邮件（发测试包依赖）----

// MailRow 邮件行。
type MailRow struct {
	ID                        int64
	UID                       int64
	Sender                    int64
	Kind                      int64 // 0 纯文本 / 1 带附件（内部记账，协议 type 恒 0）
	Text                      string
	ItemsJSON                 string
	AttachmentSnapshotVersion int64
	CreatedTS                 float64
	Read                      int64
}

// MailItem 附件条目（items_json 元素）。
//
// 基础格式只保存 GUID、ItemID 和 Qty。SnapshotVersion>0 时还会保存完整物品
// 快照，领取时无需按定义重建。新增字段均为 omitempty，基础格式仍可解码。
type MailItem struct {
	GUID            string  `json:"guid,omitempty"`
	ItemID          string  `json:"item_id"`
	Qty             int64   `json:"qty"`
	SnapshotVersion int64   `json:"snapshot_version,omitempty"`
	UID             int64   `json:"uid,omitempty"`
	NumericID       int64   `json:"numeric_id,omitempty"`
	WireClass       string  `json:"wire_class,omitempty"`
	TypeID          int64   `json:"type_id,omitempty"`
	Container       string  `json:"container,omitempty"`
	Slot            int64   `json:"slot,omitempty"`
	RigGUID         string  `json:"rig_guid,omitempty"`
	BuyPrice        int64   `json:"buy_price,omitempty"`
	FieldsJSON      string  `json:"fields_json,omitempty"`
	Durability      float64 `json:"durability,omitempty"`
	Workmanship     float64 `json:"workmanship,omitempty"`
	CreatedTS       float64 `json:"created_ts,omitempty"`
}

// HasItemSnapshot 报告附件是否携带完整物品快照。没有快照时按
// GUID、ItemID 和 Qty 处理。
func (m MailItem) HasItemSnapshot() bool {
	return m.SnapshotVersion > 0 && m.ItemID != "" && m.GUID != "" &&
		m.WireClass != "" && m.FieldsJSON != ""
}

// mailCols 邮件查询公共列（Scan 顺序）。
const mailCols = `
		id, uid, sender, kind, COALESCE(text,''), COALESCE(items_json,''),
		COALESCE(attachment_snapshot_version,0), COALESCE(created_ts,0), read`

// MailList 返回玩家邮件，按 id 倒序。unreadOnly=true 时仅取 read=0 的邮件；
// 客户端领取后会删除本地条目，已读邮件不再下发，避免重登后重复显示。
func (d *DB) MailList(ctx context.Context, uid int64, unreadOnly bool) ([]*MailRow, error) {
	q := `SELECT ` + mailCols + ` FROM mail WHERE uid=?`
	if unreadOnly {
		q += ` AND read=0`
	}
	rows, err := d.SQL.QueryContext(ctx, q+` ORDER BY id DESC`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MailRow
	for rows.Next() {
		m := &MailRow{}
		if err := rows.Scan(&m.ID, &m.UID, &m.Sender, &m.Kind, &m.Text, &m.ItemsJSON,
			&m.AttachmentSnapshotVersion, &m.CreatedTS, &m.Read); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MailGet 单封。
func (d *DB) MailGet(ctx context.Context, uid, id int64) (*MailRow, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT `+mailCols+` FROM mail WHERE uid=? AND id=?`, uid, id)
	m := &MailRow{}
	if err := row.Scan(&m.ID, &m.UID, &m.Sender, &m.Kind, &m.Text, &m.ItemsJSON,
		&m.AttachmentSnapshotVersion, &m.CreatedTS, &m.Read); err != nil {
		return nil, err
	}
	return m, nil
}

// MailInsert 发信（admin 发测试包 / 玩家 19/1）。
func (d *DB) MailInsert(ctx context.Context, uid, sender int64, kind int64, text string, items []MailItem) (int64, error) {
	return insertMail(ctx, d.SQL, uid, sender, kind, text, items)
}

// InsertAdminMail 保证正文和各个附件独立展示，整批成功后才允许通知。
func (d *DB) InsertAdminMail(ctx context.Context, uid int64, text string, items []MailItem) ([]int64, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids := make([]int64, 0, len(items)+1)
	if strings.TrimSpace(text) != "" {
		id, err := insertMail(ctx, tx, uid, 0, 0, text, nil)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	for i := range items {
		id, err := insertMail(ctx, tx, uid, 0, 1, "", items[i:i+1])
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

func insertMail(ctx context.Context, db SQLExecer, uid, sender, kind int64, text string, items []MailItem) (int64, error) {
	itemsJSON := ""
	snapshotVersion := int64(0)
	if len(items) > 0 {
		b, err := json.Marshal(items)
		if err != nil {
			return 0, err
		}
		itemsJSON = string(b)
		kind = 1
		for _, item := range items {
			if item.HasItemSnapshot() {
				snapshotVersion++
			}
		}
		if snapshotVersion != 0 && snapshotVersion != int64(len(items)) {
			return 0, fmt.Errorf("邮件附件快照格式混用")
		}
		if snapshotVersion > 0 {
			snapshotVersion = 1
		}
	}
	res, err := db.ExecContext(ctx, `
		INSERT INTO mail(uid, sender, kind, text, items_json, attachment_snapshot_version, created_ts, read)
		VALUES(?,?,?,?,?,?,?,0)`,
		uid, sender, kind, text, nullIfEmpty(itemsJSON), snapshotVersion, float64(time.Now().Unix()))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// MailTakeItems 取附件并标记已读（19/3）。
func (d *DB) MailTakeItems(ctx context.Context, uid, id int64) ([]MailItem, error) {
	m, err := d.MailGet(ctx, uid, id)
	if err != nil || m == nil {
		return nil, err
	}
	var items []MailItem
	if m.ItemsJSON != "" {
		if err := json.Unmarshal([]byte(m.ItemsJSON), &items); err != nil {
			return nil, err
		}
	}
	// 纯文本邮件没有 items_json，但领取动作同样必须落已读；否则会一直在
	// 未读列表中重复出现。附件与文本共用一个条件 UPDATE。
	_, err = d.SQL.ExecContext(ctx, `UPDATE mail SET items_json=NULL, attachment_snapshot_version=0, read=1 WHERE uid=? AND id=?`, uid, id)
	return items, err
}

// MailDelete / MailDeleteAll 删除。
func (d *DB) MailDelete(ctx context.Context, uid, id int64) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM mail WHERE uid=? AND id=?`, uid, id)
	return err
}

// MailDeleteAll 清空邮箱。
func (d *DB) MailDeleteAll(ctx context.Context, uid int64) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM mail WHERE uid=?`, uid)
	return err
}

// ---- 封禁与会话吊销 ----

// RevokePlayerTokensTx 在事务内吊销目标玩家的网关登录凭据（gw_token）与重连承接状态（gw_handoff）。
// 踢下线与封禁复用该清理逻辑，避免被踢或被封客户端持旧凭据自动重连。
func (d *DB) RevokePlayerTokensTx(ctx context.Context, tx *sql.Tx, uid int64) ([]string, error) {
	tokens := map[string]bool{}
	issued, err := playerTokens(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	for _, token := range issued {
		tokens[token] = true
		if len(token) > 64 && token[64] == '|' {
			tokens[token[:64]] = true
		}
	}

	id := strconv.FormatInt(uid, 10)
	rows, err := tx.QueryContext(ctx, `
		SELECT token,
		       CASE WHEN json_valid(state_json)
		            THEN COALESCE(CAST(json_extract(state_json,'$.userid') AS TEXT),'')
		            ELSE '' END
		FROM gw_handoff`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var token, owner string
		if err = rows.Scan(&token, &owner); err != nil {
			_ = rows.Close()
			return nil, err
		}
		parts := strings.Split(token, "|")
		if owner == id || (len(parts) == 4 && parts[2] == id && (parts[0] == "local" || len(parts[0]) == 64)) {
			tokens[token] = true
		}
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	for token := range tokens {
		if _, err = tx.ExecContext(ctx, `DELETE FROM gw_handoff WHERE token=?`, token); err != nil {
			return nil, err
		}
	}
	for _, token := range issued {
		if _, err = tx.ExecContext(ctx, `DELETE FROM gw_token WHERE token=?`, token); err != nil {
			return nil, err
		}
	}
	revoked := make([]string, 0, len(tokens))
	for token := range tokens {
		revoked = append(revoked, token)
	}
	sort.Strings(revoked)
	return revoked, nil
}

// ActiveBanSQL 在读取时判断期限，签发凭据的原子写入也使用同一条件。profile 别名为 p。
const ActiveBanSQL = "(COALESCE(p.banned,0) != 0 AND (p.ban_until = 0 OR p.ban_until > unixepoch()))"

// Ban 是给玩家展示的封禁状态（供在线提示、游戏登录、启动器共用）。
type Ban struct {
	Active bool
	Until  int64 // Unix 秒，0 为永久
	Reason string
}

// Message 生成给玩家看的封禁说明，固定 UTC+8 避免本机时区影响。
func (ban Ban) Message() string {
	until := "永久封禁"
	if ban.Until != 0 {
		until = "解封时间：" + time.Unix(ban.Until, 0).In(time.FixedZone("UTC+8", 8*3600)).Format("2006-01-02 15:04:05 MST")
	}
	reason := ban.Reason
	if reason == "" {
		reason = "未提供"
	}
	return until + "\n封禁理由：" + reason
}

// saveBanNotice 记录原有效签发项的摘要，仅用于封禁后的拒绝提示，不参与认证。
func saveBanNotice(ctx context.Context, tx *sql.Tx, uid int64, issued, key string) error {
	sum := sha256.Sum256([]byte(key))
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO ban_login_notice(digest,uid,expires)
		SELECT ?,?,expires FROM gw_token WHERE token=? AND expires>unixepoch()`, sum[:], uid, issued)
	return err
}

// BanLoginNotice 仅可用于拒绝请求。摘要不进入 gw_token，不能签发新凭据。
func (d *DB) BanLoginNotice(ctx context.Context, token string) (int64, Ban, error) {
	sum := sha256.Sum256([]byte(token))
	var uid int64
	var b Ban
	err := d.SQL.QueryRowContext(ctx, `SELECT p.uid,p.ban_until,p.ban_reason
		FROM ban_login_notice n JOIN profile p ON p.uid=n.uid
		WHERE n.digest=? AND n.expires>unixepoch() AND `+ActiveBanSQL, sum[:]).Scan(&uid, &b.Until, &b.Reason)
	if err != nil {
		return 0, Ban{}, err
	}
	b.Active = true
	return uid, b, nil
}

// SetBanTx 在事务内设置封禁（含期限和理由）；封禁时吊销全部凭据并保存登录提示映射。
func (d *DB) SetBanTx(ctx context.Context, tx *sql.Tx, uid int64, ban Ban) ([]string, error) {
	if !ban.Active {
		ban = Ban{}
	}
	// 解封或到期后重新封禁不能串用旧的提示映射。
	if _, err := tx.ExecContext(ctx, `DELETE FROM ban_login_notice WHERE expires<=unixepoch()
		OR (uid=? AND (NOT ? OR NOT EXISTS (SELECT 1 FROM profile p WHERE p.uid=? AND `+ActiveBanSQL+`)))`,
		uid, ban.Active, uid); err != nil {
		return nil, err
	}
	// 封禁前先保存原有效凭据的摘要映射，供后续登录拒绝提示使用。
	if ban.Active {
		if issued, err := playerTokens(ctx, tx, uid); err == nil {
			for _, token := range issued {
				_ = saveBanNotice(ctx, tx, uid, token, token)
				if len(token) > 64 && token[64] == '|' {
					_ = saveBanNotice(ctx, tx, uid, token, token[:64])
				}
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE profile SET banned=?,ban_until=?,ban_reason=? WHERE uid=?`, ban.Active, ban.Until, ban.Reason, uid); err != nil {
		return nil, err
	}
	if ban.Active {
		return d.RevokePlayerTokensTx(ctx, tx, uid)
	}
	return nil, nil
}

// SetBannedTx 兼容旧调用：仅开关封禁
func (d *DB) SetBannedTx(ctx context.Context, tx *sql.Tx, uid int64, banned bool) ([]string, error) {
	return d.SetBanTx(ctx, tx, uid, Ban{Active: banned})
}

// SetBanned 设置封禁标记；封禁时在同一事务内吊销全部网关凭据与重连状态。
func (d *DB) SetBanned(ctx context.Context, uid int64, banned bool) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := d.SetBannedTx(ctx, tx, uid, banned); err != nil {
		return err
	}
	return tx.Commit()
}

// IsBanned 查封禁（兼容旧调用）。
func (d *DB) IsBanned(ctx context.Context, uid int64) (bool, error) {
	ban, err := d.PlayerBan(ctx, uid)
	return ban.Active, err
}

// PlayerBan 从同一快照读取生效状态与给玩家的说明；未封禁或到期返回空 Ban。
func (d *DB) PlayerBan(ctx context.Context, uid int64) (Ban, error) {
	var b Ban
	err := d.SQL.QueryRowContext(ctx, `SELECT `+ActiveBanSQL+`,ban_until,ban_reason FROM profile p WHERE uid=?`, uid).Scan(&b.Active, &b.Until, &b.Reason)
	if err != nil || !b.Active {
		return Ban{}, err
	}
	return b, nil
}

// ---- 管理员 ----

// EnsureAdmin 无管理员时创建初始账号（幂等）。
func (d *DB) EnsureAdmin(ctx context.Context, username, password string) error {
	var n int64
	if err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_user`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = d.SQL.ExecContext(ctx, `
		INSERT INTO admin_user(username, password_hash, created_ts) VALUES(?,?,?)`,
		username, string(hash), float64(time.Now().Unix()))
	return err
}

// UpsertAdminPassword 将指定管理员账号同步到配置值（幂等，启动时调用）。
// 账号不存在则创建；存在且哈希不匹配时更新密码。其他管理员行不受影响。
func (d *DB) UpsertAdminPassword(ctx context.Context, username, password string) (created bool, err error) {
	var id int64
	var hash string
	err = d.SQL.QueryRowContext(ctx,
		`SELECT id, password_hash FROM admin_user WHERE username=?`, username).Scan(&id, &hash)
	switch {
	case err == nil:
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil {
			return false, nil // 已一致
		}
		newHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return false, err
		}
		_, err = d.SQL.ExecContext(ctx,
			`UPDATE admin_user SET password_hash=? WHERE id=?`, string(newHash), id)
		return false, err
	default:
		newHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return false, err
		}
		_, err = d.SQL.ExecContext(ctx, `
			INSERT INTO admin_user(username, password_hash, created_ts) VALUES(?,?,?)`,
			username, string(newHash), float64(time.Now().Unix()))
		return err == nil, err
	}
}

// AdminVerify 登录校验。
func (d *DB) AdminVerify(ctx context.Context, username, password string) (bool, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT id, password_hash FROM admin_user WHERE username=?`, username)
	var id int64
	var hash string
	if err := row.Scan(&id, &hash); err != nil {
		return false, nil // 用户不存在
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return false, nil
	}
	_, _ = d.SQL.ExecContext(ctx, `UPDATE admin_user SET last_login_ts=? WHERE id=?`, float64(time.Now().Unix()), id)
	return true, nil
}

// AuditLogWrite 记操作审计。
func (d *DB) AuditLogWrite(ctx context.Context, admin, action, target, detail string) error {
	return auditLogWrite(ctx, d.SQL, admin, action, target, detail)
}

// AuditLogWriteTx 在调用方事务里写审计行，供需要与业务写入同批提交的管理操作
// 使用：同连接、同提交或同回滚。
func (d *DB) AuditLogWriteTx(ctx context.Context, tx *sql.Tx, admin, action, target, detail string) error {
	return auditLogWrite(ctx, tx, admin, action, target, detail)
}

func auditLogWrite(ctx context.Context, q dbtx, admin, action, target, detail string) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO audit_log(admin, action, target, detail, ts) VALUES(?,?,?,?,?)`,
		admin, action, target, detail, float64(time.Now().Unix()))
	return err
}

// WritePlayerDeleteDoneAudit 写删除完成审计。
//
// 去重维度是「每个受理的删除请求最多一条完成记录」而不是「每个 target 永久一条」：
// 本机固定 UID / IP 映射玩家删除后重登会复用原 UID，再删时必须能留下第二条完成记录。
// 完成记录可能由 gameserver（删除成功后）或 admin（确认档案消失后）写，两边共用
// 这条计数条件，谁先写谁生效，不会重复。
//
// 不能用单条 INSERT ... SELECT：它会先读计数再升级写锁，admin 与 gameserver 是
// 两个进程，另一方在读完计数后提交就会让本语句以 SQLITE_BUSY_SNAPSHOT(517) 失败，
// 完成审计静默丢失。这里先空更新取写锁，再在同一临界区里读计数并条件插入。
func (d *DB) WritePlayerDeleteDoneAudit(ctx context.Context, admin, target, detail string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// 空更新不改变数据，但语句本身会先取得 SQLite 写锁（见 repos_drink_bonus.go）。
	if _, err := tx.ExecContext(ctx, `UPDATE audit_log SET id=id WHERE 0`); err != nil {
		return err
	}
	var accepted, done int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_log WHERE action='delete_player' AND target=?`, target).Scan(&accepted); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_log WHERE action='delete_player_done' AND target=?`, target).Scan(&done); err != nil {
		return err
	}
	if done >= accepted {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO audit_log(admin, action, target, detail, ts) VALUES(?, 'delete_player_done', ?, ?, ?)`,
		admin, target, detail, float64(time.Now().Unix())); err != nil {
		return err
	}
	return tx.Commit()
}

// AuditEntry 审计行。
type AuditEntry struct {
	ID     int64
	Admin  string
	Action string
	Target string
	Detail string
	TS     float64
}

// AuditList 最近审计。
func (d *DB) AuditList(ctx context.Context, limit int64) ([]*AuditEntry, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT id, admin, action, target, detail, ts FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AuditEntry
	for rows.Next() {
		e := &AuditEntry{}
		if err := rows.Scan(&e.ID, &e.Admin, &e.Action, &e.Target, &e.Detail, &e.TS); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
