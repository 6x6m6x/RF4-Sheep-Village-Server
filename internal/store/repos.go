package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Profile 玩家档案（profile 表行）。
type Profile struct {
	UID           int64
	Name          string
	Level         int64
	XP            int64
	Silver        int64
	Gold          int64
	Region        string
	Membership    int64
	MembershipExp int64
	Stars         int64
	Bank          int64
	Email         string
	Role          int64
	Avatar        string
	Banned        bool
	CreatedTS     float64
	UpdatedTS     float64
}

// EnsureProfile 无档案时创建默认档案；已删除（有墓碑）的 uid 返回 ErrPlayerDeleted，
// 供在途游戏请求/后台读取使用，避免删除提交后又被这些路径把档案建回来。
func (d *DB) EnsureProfile(ctx context.Context, uid int64) (*Profile, error) {
	// 档案已存在是热路径：只读一次直接返回，不额外开写事务。
	if p, err := d.GetProfile(ctx, uid); err == nil {
		return p, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return d.ensureProfile(ctx, uid, false)
}

// EnsureLoginProfile 是登录建号专用入口：清删除墓碑后创建默认档案。
// 只有游戏登录（EnsurePlayer）允许把已删除 uid 重新建号；seed 遇到墓碑会跳过。
func (d *DB) EnsureLoginProfile(ctx context.Context, uid int64) (*Profile, error) {
	return d.ensureProfile(ctx, uid, true)
}

// ensureProfile 在同一事务里取写锁、检查/清墓碑并建档案。
func (d *DB) ensureProfile(ctx context.Context, uid int64, login bool) (*Profile, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// 先取写锁，保证「查/清墓碑 + 建档案」在同一临界区，避免删除事务插入。
	locked, err := tx.ExecContext(ctx, `UPDATE profile SET uid=uid WHERE uid=?`, uid)
	if err != nil {
		return nil, err
	}
	affected, err := locked.RowsAffected()
	if err != nil {
		return nil, err
	}
	if login {
		if err := clearPlayerDeletionTombstone(ctx, tx, uid); err != nil {
			return nil, err
		}
	}
	if affected == 0 {
		if !login {
			deleted, err := PlayerDeletionTombstoned(ctx, tx, uid)
			if err != nil {
				return nil, err
			}
			if deleted {
				return nil, ErrPlayerDeleted
			}
		}
		// 账号体系：有 gw_account 时用账号名当默认昵称；旧库无此表仍用 "player"。
		profileName := "player"
		var hasAccountTable int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sqlite_master WHERE type='table' AND name='gw_account'`).Scan(&hasAccountTable); err == nil {
			var accUsername string
			if err := tx.QueryRowContext(ctx, `SELECT username FROM gw_account WHERE userid=?`, uid).Scan(&accUsername); err == nil {
				if trimmed := strings.TrimSpace(accUsername); trimmed != "" {
					profileName = trimmed
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		now := float64(time.Now().Unix())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO profile(uid, name, created_ts, updated_ts)
			VALUES(?, ?, ?, ?) ON CONFLICT (uid) DO NOTHING`,
			uid, profileName, now, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetProfile(ctx, uid)
}

// ProfileCard 是 24/19 玩家资料卡真正用到的 5 个字段。
// 单卡场景 GetProfile 取 17 列是浪费：SQLite 唯一连接被读查询占用更久。
type ProfileCard struct {
	UID    int64
	Name   string
	Avatar string
	Level  int64
	Role   int64
	Region string
}

// GetProfileCard 只取玩家卡的 5 个字段（avatar 旧库缺失时降级为空串）。
// 字段口径必须与 GetProfile 完全一致——24/19 从 GetProfile 切过来不改变任何下发值。
func (d *DB) GetProfileCard(ctx context.Context, uid int64) (*ProfileCard, error) {
	avatarSel := ""
	if d.HasAvatarColumn() {
		avatarSel = "COALESCE(avatar,''), "
	}
	row := d.SQL.QueryRowContext(ctx, `
		SELECT uid, name, level, role, COALESCE(region,'CN'), `+avatarSel+`1
		FROM profile WHERE uid=?`, uid)
	var c ProfileCard
	var avatar sql.NullString
	var dummy int
	dest := []any{&c.UID, &c.Name, &c.Level, &c.Role, &c.Region}
	if avatarSel != "" {
		dest = append(dest, &avatar)
	}
	dest = append(dest, &dummy)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	c.Avatar = avatar.String
	return &c, nil
}

// GetProfile 取档案。avatar 列在极旧的库快照里可能不存在，降级为空串。
func (d *DB) GetProfile(ctx context.Context, uid int64) (*Profile, error) {
	avatarSel := ""
	if d.HasAvatarColumn() {
		avatarSel = "COALESCE(avatar,''), "
	}
	row := d.SQL.QueryRowContext(ctx, `
		SELECT uid, name, level, xp, silver, gold, COALESCE(region,'CN'),
		       membership, COALESCE(membership_exp,0), stars, bank, COALESCE(email,''), role,
		       `+avatarSel+`COALESCE(banned,0), COALESCE(created_ts,0), COALESCE(updated_ts,0)
		FROM profile WHERE uid=?`, uid)
	var p Profile
	var banned int64
	var avatar sql.NullString
	var dest []any = []any{&p.UID, &p.Name, &p.Level, &p.XP, &p.Silver, &p.Gold,
		&p.Region, &p.Membership, &p.MembershipExp, &p.Stars, &p.Bank, &p.Email, &p.Role}
	if avatarSel != "" {
		dest = append(dest, &avatar)
	}
	dest = append(dest, &banned, &p.CreatedTS, &p.UpdatedTS)
	err := row.Scan(dest...)
	if err != nil {
		return nil, err
	}
	p.Avatar = avatar.String
	p.Banned = banned != 0
	return &p, nil
}

// UpdateBalance 更新银币/金币/银行（全量覆盖，调用方负责读改写）。
func (d *DB) UpdateBalance(ctx context.Context, uid, silver, gold, bank int64) error {
	_, err := d.SQL.ExecContext(ctx, `
		UPDATE profile SET silver=?, gold=?, bank=?, updated_ts=? WHERE uid=?`,
		silver, gold, bank, float64(time.Now().Unix()), uid)
	return err
}

// AddXP 增加经验（可能升级的处理在业务层）。
func (d *DB) AddXP(ctx context.Context, uid, delta int64) error {
	_, err := d.SQL.ExecContext(ctx, `
		UPDATE profile SET xp = xp + ?, updated_ts=? WHERE uid=?`,
		delta, float64(time.Now().Unix()), uid)
	return err
}

// AddTxn 记一条货币流水。
func (d *DB) AddTxn(ctx context.Context, uid int64, kind, itemID, guid string, silverDelta, goldDelta int64, note string) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
		VALUES(?,?,?,?,?,?,?,?)`,
		uid, float64(time.Now().Unix()), kind, nullIfEmpty(itemID), nullIfEmpty(guid), silverDelta, goldDelta, note)
	return err
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// Item 背包物品实例（item 表行；fields_json 保真重建报文）。
type Item struct {
	Origin      ItemOrigin `json:"-"` // 只在构造到入库之间携带，读取物品行时为 nil。
	GUID        string
	UID         int64
	ItemID      string
	NumericID   int64
	WireClass   string
	TypeID      int64
	Container   string
	Slot        int64
	RigGUID     string
	Qty         int64
	BuyPrice    int64
	FieldsJSON  string
	Durability  float64
	Workmanship float64
	CreatedTS   float64
}

// ItemCols 是完整物品行的列清单，顺序与 ScanItem 一致。
const ItemCols = `
		guid, uid, COALESCE(item_id,''), COALESCE(numeric_id,0), COALESCE(wire_class,''),
		COALESCE(type_id,0), container, slot, COALESCE(rig_guid,''), qty, buy_price,
		COALESCE(fields_json,''), durability, workmanship, COALESCE(created_ts,0)`

// ScanItem 按 ItemCols 读取单行或结果集的当前行，不推进或关闭结果集。
func ScanItem(row interface{ Scan(...any) error }) (*Item, error) {
	it := &Item{}
	if err := it.scan(row, &it.GUID); err != nil {
		return nil, err
	}
	return it, nil
}

// 快照可单独接收首列 GUID，在后续列转换失败时仍保留该标识。
func (it *Item) scan(row interface{ Scan(...any) error }, guid any) error {
	return row.Scan(guid, &it.UID, &it.ItemID, &it.NumericID, &it.WireClass,
		&it.TypeID, &it.Container, &it.Slot, &it.RigGUID, &it.Qty, &it.BuyPrice,
		&it.FieldsJSON, &it.Durability, &it.Workmanship, &it.CreatedTS)
}

// scanItems 收集完整物品行，由查询方负责关闭 rows。
func scanItems(rows *sql.Rows) ([]*Item, error) {
	var out []*Item
	for rows.Next() {
		it, err := ScanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func intToStr(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ListItemsByContainer 取某容器全部物品。
func (d *DB) ListItemsByContainer(ctx context.Context, uid int64, container string) ([]*Item, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT `+ItemCols+` FROM item WHERE uid=? AND container=? ORDER BY slot, created_ts`, uid, container)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}
