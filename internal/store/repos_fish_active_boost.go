package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// FishActiveBoost 是一条 (水域,鱼种) 的活跃倍率配置：按权重稀有度分档，
// 极其罕见(权重1~5)×3、罕见(6~12)×6、普通(13+)×12（2026-12-02 重设）。作为判鱼/生成活跃区
// 的持久真源，与 3 天重掷的 temp_weight 快照解耦。
type FishActiveBoost struct {
	Loc         string
	FishKey     string
	Boost       float64
	RarityClass int64
}

// FishActiveBoostsFor 读取某水域全部鱼种的活跃倍率；找不到时由调用方回退全局 boost。
func (d *DB) FishActiveBoostsFor(ctx context.Context, loc string) (map[string]FishActiveBoost, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT loc,fish_key,boost,rarity_class FROM fish_active_boost WHERE loc=?`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]FishActiveBoost)
	for rows.Next() {
		var b FishActiveBoost
		if err := rows.Scan(&b.Loc, &b.FishKey, &b.Boost, &b.RarityClass); err != nil {
			return nil, err
		}
		out[b.FishKey] = b
	}
	return out, rows.Err()
}

// FishActiveBoostInfoFor 读取单条倍率的来源分档，供画笔页区分「默认分档」与
// 「手动改过」：没有热点区时默认显示倍率 1，但手改过的值要照常显示、照常计算。
func (d *DB) FishActiveBoostInfoFor(ctx context.Context, loc, fishKey string) (boost float64, rarityClass int64, source string, found bool) {
	err := d.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class,source FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).
		Scan(&boost, &rarityClass, &source)
	if err == nil {
		if strings.HasPrefix(source, "fish_config_all") {
			if weight, ok := d.fishWeightForBoost(ctx, loc, fishKey); ok {
				boost, rarityClass = defaultFishActiveBoost(weight)
			}
		}
		return boost, rarityClass, source, true
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, "", false
	}
	weight, ok := d.fishWeightForBoost(ctx, loc, fishKey)
	if !ok {
		return 0, 0, "", false
	}
	boost, rarityClass = defaultFishActiveBoost(weight)
	return boost, rarityClass, "fish_config_all_20261202_tier3_6_12", true
}

// SetFishActiveBoost 写入/更新单条 (水域,鱼种) 的活跃倍率，供后台画笔逐鱼编辑。
func (d *DB) SetFishActiveBoost(ctx context.Context, loc, fishKey string, boost float64, rarityClass int64, source string) error {
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		 VALUES(?,?,?,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost, rarity_class=excluded.rarity_class,
		   source=excluded.source, updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, rarityClass, source)
	return err
}

// FishActiveBoostFor 读取单条 (水域,鱼种) 的聚团强度；不存在时 found=false。
func (d *DB) FishActiveBoostFor(ctx context.Context, loc, fishKey string) (float64, bool) {
	boost, _, _, found := d.FishActiveBoostInfoFor(ctx, loc, fishKey)
	return boost, found
}

// UpdateFishActiveBoostValue 只改倍率值，保留已有 rarity_class 分档标签。
// 生态化热点区里倍率是聚团强度，后台画笔页逐鱼手改时调用：既有行保留分档，
// 缺失行按默认分档 4 落库。避免手改倍率把稀有度分档冲成错误值。
func (d *DB) UpdateFishActiveBoostValue(ctx context.Context, loc, fishKey string, boost float64, source string) error {
	rarityClass := int64(4)
	if _, rarity, _, found := d.FishActiveBoostInfoFor(ctx, loc, fishKey); found {
		rarityClass = rarity
	}
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		 VALUES(?,?,?,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost,
		   rarity_class=CASE
		       WHEN fish_active_boost.source LIKE 'fish_config_all%' THEN excluded.rarity_class
		       ELSE fish_active_boost.rarity_class
		   END,
		   source=excluded.source, updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, rarityClass, source)
	return err
}

func (d *DB) fishWeightForBoost(ctx context.Context, loc, fishKey string) (float64, bool) {
	var weight float64
	err := d.SQL.QueryRowContext(ctx,
		`SELECT CAST(weight AS REAL) FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&weight)
	if errors.Is(err, sql.ErrNoRows) {
		err = d.SQL.QueryRowContext(ctx,
			`SELECT weight FROM brush_weight_preset WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&weight)
	}
	return weight, err == nil && weight > 0
}

func defaultFishActiveBoost(weight float64) (boost float64, rarityClass int64) {
	switch {
	case weight <= 5:
		return 3, 1
	case weight <= 12:
		return 6, 2
	default:
		return 12, 4
	}
}
