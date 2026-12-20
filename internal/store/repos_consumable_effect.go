package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrConsumableEffectInvalid 消耗品效果参数非法。
var ErrConsumableEffectInvalid = errors.New("消耗品效果参数非法")

// ConsumableEffectConfig 一个消耗品的可编辑效果配置。
// 未配置的物品走 gameserver 内置硬编码，空表即保持原有行为。
type ConsumableEffectConfig struct {
	ItemID        string  `json:"item_id"`
	NameZH        string  `json:"name_zh"`
	Category      string  `json:"category"`
	XPPeak        float64 `json:"xp_peak"`
	DurationSec   int64   `json:"duration_sec"`
	RestoreKind   string  `json:"restore_kind"`
	RestoreAmount float64 `json:"restore_amount"`
	BiteBonus     float64 `json:"bite_bonus"`
	TrophyBonus   float64 `json:"trophy_bonus"`
	BlueBonus     float64 `json:"blue_bonus"`
	Enabled       bool    `json:"enabled"`
	UpdatedBy     string  `json:"updated_by"`
	UpdatedAt     int64   `json:"updated_at"`
}

// ConsumableEffectBuff 玩家身上的消耗品临时效果（鱼口/奖杯）。
type ConsumableEffectBuff struct {
	Kind      string  `json:"kind"`
	Value     float64 `json:"value"`
	ExpiresAt int64   `json:"expires_at"`
}

// ConsumableEffectConfigs 读取全部效果配置（按 category、item_id 排序）。
func (d *DB) ConsumableEffectConfigs(ctx context.Context) ([]ConsumableEffectConfig, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT item_id,name_zh,category,xp_peak,duration_sec,
		restore_kind,restore_amount,bite_bonus,trophy_bonus,blue_bonus,enabled,updated_by,updated_at
		FROM consumable_effect_config ORDER BY category,item_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConsumableEffectConfig{}
	for rows.Next() {
		var c ConsumableEffectConfig
		var enabled int
		if err := rows.Scan(&c.ItemID, &c.NameZH, &c.Category, &c.XPPeak, &c.DurationSec,
			&c.RestoreKind, &c.RestoreAmount, &c.BiteBonus, &c.TrophyBonus, &c.BlueBonus, &enabled,
			&c.UpdatedBy, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Enabled = enabled == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

// ConsumableEffectConfigGet 读取单个物品的配置；不存在返回 false。
func (d *DB) ConsumableEffectConfigGet(ctx context.Context, itemID string) (ConsumableEffectConfig, bool, error) {
	var c ConsumableEffectConfig
	var enabled int
	err := d.SQL.QueryRowContext(ctx, `SELECT item_id,name_zh,category,xp_peak,duration_sec,
		restore_kind,restore_amount,bite_bonus,trophy_bonus,blue_bonus,enabled,updated_by,updated_at
		FROM consumable_effect_config WHERE item_id=?`, itemID).Scan(
		&c.ItemID, &c.NameZH, &c.Category, &c.XPPeak, &c.DurationSec,
		&c.RestoreKind, &c.RestoreAmount, &c.BiteBonus, &c.TrophyBonus, &c.BlueBonus, &enabled,
		&c.UpdatedBy, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	c.Enabled = enabled == 1
	return c, true, nil
}

// ConsumableEffectConfigSet 保存（upsert）一个物品的效果配置。
func (d *DB) ConsumableEffectConfigSet(ctx context.Context, c ConsumableEffectConfig) error {
	if c.ItemID == "" {
		return ErrConsumableEffectInvalid
	}
	enabled := 0
	if c.Enabled {
		enabled = 1
	}
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO consumable_effect_config(
		item_id,name_zh,category,xp_peak,duration_sec,restore_kind,restore_amount,
		bite_bonus,trophy_bonus,blue_bonus,enabled,updated_by,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET
			name_zh=excluded.name_zh, category=excluded.category,
			xp_peak=excluded.xp_peak, duration_sec=excluded.duration_sec,
			restore_kind=excluded.restore_kind, restore_amount=excluded.restore_amount,
			bite_bonus=excluded.bite_bonus, trophy_bonus=excluded.trophy_bonus,
			blue_bonus=excluded.blue_bonus, enabled=excluded.enabled, updated_by=excluded.updated_by, updated_at=excluded.updated_at`,
		c.ItemID, c.NameZH, c.Category, c.XPPeak, c.DurationSec, c.RestoreKind, c.RestoreAmount,
		c.BiteBonus, c.TrophyBonus, c.BlueBonus, enabled, c.UpdatedBy, c.UpdatedAt)
	return err
}

// ConsumableEffectConfigDelete 删除一条配置，回退内置默认。
func (d *DB) ConsumableEffectConfigDelete(ctx context.Context, itemID string) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM consumable_effect_config WHERE item_id=?`, itemID)
	return err
}

// ConsumableEffectBuffSet 写入/刷新玩家的一条临时效果。
func (d *DB) ConsumableEffectBuffSet(ctx context.Context, uid int64, kind string, value float64, expiresAt int64) error {
	if uid <= 0 || (kind != "bite" && kind != "trophy" && kind != "blue") || value < 0 {
		return ErrConsumableEffectInvalid
	}
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO consumable_effect_buff(uid,kind,value,expires_at)
		VALUES(?,?,?,?)
		ON CONFLICT(uid,kind) DO UPDATE SET value=excluded.value, expires_at=excluded.expires_at`,
		uid, kind, value, expiresAt)
	return err
}

// ConsumableEffectBuffSetTx 事务版写入（吃喝与扣量在同一事务）。
func ConsumableEffectBuffSetTx(ctx context.Context, tx *sql.Tx, uid int64, kind string, value float64, expiresAt int64) error {
	if uid <= 0 || (kind != "bite" && kind != "trophy" && kind != "blue") || value < 0 {
		return ErrConsumableEffectInvalid
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO consumable_effect_buff(uid,kind,value,expires_at)
		VALUES(?,?,?,?)
		ON CONFLICT(uid,kind) DO UPDATE SET value=excluded.value, expires_at=excluded.expires_at`,
		uid, kind, value, expiresAt)
	return err
}

// ConsumableEffectBuffs 读取玩家当前未过期的效果（顺带清理过期行）。
func (d *DB) ConsumableEffectBuffs(ctx context.Context, uid int64, now time.Time) (map[string]float64, error) {
	if uid <= 0 {
		return map[string]float64{}, nil
	}
	nowUnix := now.Unix()
	// 过期行由 SELECT 条件直接排除：清理失败（如判鱼时连接被占）不能让 buff 读成 0。
	// DELETE 仅作尽力清理，失败不影响本次读取结果。
	_, _ = d.SQL.ExecContext(ctx, `DELETE FROM consumable_effect_buff WHERE uid=? AND expires_at<=?`,
		uid, nowUnix)
	rows, err := d.SQL.QueryContext(ctx, `SELECT kind,value FROM consumable_effect_buff
		WHERE uid=? AND expires_at>?`, uid, nowUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var kind string
		var v float64
		if err := rows.Scan(&kind, &v); err != nil {
			return nil, err
		}
		out[kind] = v
	}
	return out, rows.Err()
}

// ConsumableEffectSettings 消耗品效果的叠加规则。
type ConsumableEffectSettings struct {
	XPStackable     bool `json:"xp_stackable"`
	CustomStackable bool `json:"custom_stackable"`
}

// ConsumableEffectSettingsGet 读取叠加规则；缺行时返回默认（都可叠加）。
func (d *DB) ConsumableEffectSettingsGet(ctx context.Context) (ConsumableEffectSettings, error) {
	out := ConsumableEffectSettings{XPStackable: true, CustomStackable: true}
	var xp, custom int
	err := d.SQL.QueryRowContext(ctx, `SELECT xp_stackable,custom_stackable FROM consumable_effect_settings WHERE id=1`).
		Scan(&xp, &custom)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.XPStackable = xp == 1
	out.CustomStackable = custom == 1
	return out, nil
}

// ConsumableEffectSettingsSet 保存叠加规则（单行 upsert）。
func (d *DB) ConsumableEffectSettingsSet(ctx context.Context, s ConsumableEffectSettings) error {
	b := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO consumable_effect_settings(id,xp_stackable,custom_stackable)
		VALUES(1,?,?)
		ON CONFLICT(id) DO UPDATE SET xp_stackable=excluded.xp_stackable,
			custom_stackable=excluded.custom_stackable`,
		b(s.XPStackable), b(s.CustomStackable))
	return err
}
