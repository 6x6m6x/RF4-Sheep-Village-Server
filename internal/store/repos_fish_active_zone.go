package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"rf4server/internal/ecology/paint"
)

// 活跃区快照的领域定义封装在 rf4server/internal/ecology/paint，这里只保留 SQLite 读写。
type FishActiveZone = paint.FishActiveZone

// ListFishActiveZones 读取全部水域的临时活跃区。
func (d *DB) ListFishActiveZones(ctx context.Context) ([]FishActiveZone, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT loc,fish_key,mode,temp_weight,cells_json,epoch,reset_ts,updated_ts,manual,side,centers_json FROM fish_active_zone`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FishActiveZone{}
	for rows.Next() {
		var z FishActiveZone
		var raw, centersRaw string
		var manual int
		if err := rows.Scan(&z.Loc, &z.FishKey, &z.Mode, &z.TempWeight, &raw, &z.Epoch, &z.ResetTs, &z.UpdatedTs, &manual, &z.Side, &centersRaw); err != nil {
			return nil, err
		}
		z.Manual = manual != 0
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &z.Cells)
		}
		if centersRaw != "" {
			_ = json.Unmarshal([]byte(centersRaw), &z.Centers)
		}
		if z.Cells == nil {
			z.Cells = [][2]int{}
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// ReplaceFishActiveZones 整图替换活跃区快照（重掷时使用，单事务避免半新旧数据）。
func (d *DB) ReplaceFishActiveZones(ctx context.Context, loc string, zones []FishActiveZone) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_zone WHERE loc=?`, loc); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO fish_active_zone(loc,fish_key,mode,temp_weight,cells_json,epoch,reset_ts,updated_ts,manual,side,centers_json)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, z := range zones {
		raw, err := json.Marshal(z.Cells)
		if err != nil {
			return err
		}
		centersRaw := ""
		if len(z.Centers) > 0 {
			b, err := json.Marshal(z.Centers)
			if err != nil {
				return err
			}
			centersRaw = string(b)
		}
		manual := 0
		if z.Manual {
			manual = 1
		}
		side := z.Side
		if side < 3 {
			side = 3
		}
		if _, err := stmt.ExecContext(ctx, z.Loc, z.FishKey, z.Mode, z.TempWeight, string(raw), z.Epoch, z.ResetTs, z.UpdatedTs, manual, side, centersRaw); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteFishActiveZones 删除某水域的活跃区快照，下一轮判鱼会按当前 epoch 重掷。
func (d *DB) DeleteFishActiveZones(ctx context.Context, loc string) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM fish_active_zone WHERE loc=?`, loc)
	return err
}

// ClearFishActiveZoneManual 清掉本图所有手动标记，让下一次重掷完全按新种子生成。
// 仅用于用户主动「重掷活跃区」：画笔保存/水域变更的重掷必须保留手动位置。
func (d *DB) ClearFishActiveZoneManual(ctx context.Context, loc string) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE fish_active_zone SET manual=0 WHERE loc=?`, loc)
	return err
}

// UpdateFishActiveZoneEdit 只改活跃区的倍率/格子（后台手动移动或改倍率）。
// 刻意不碰 epoch/reset_ts/mode：手动调整不会重置 3 天一更新的时间点。
// nil 字段表示保持原值；weight 仍由正常权重 ×temp_weight 在判鱼时算出，这里不存独立权重。
func (d *DB) UpdateFishActiveZoneEdit(ctx context.Context, loc, fishKey string, tempWeight *float64, cells, centers *[][2]int) error {
	sets := make([]string, 0, 5)
	args := make([]any, 0, 7)
	if tempWeight != nil {
		sets = append(sets, `temp_weight=?`)
		args = append(args, *tempWeight)
	}
	if cells != nil {
		raw, err := json.Marshal(*cells)
		if err != nil {
			return err
		}
		sets = append(sets, `cells_json=?`)
		args = append(args, string(raw))
	}
	if centers != nil {
		raw, err := json.Marshal(*centers)
		if err != nil {
			return err
		}
		sets = append(sets, `centers_json=?`)
		args = append(args, string(raw))
	}
	if tempWeight == nil && cells == nil && centers == nil {
		return fmt.Errorf("没有需要更新的活跃区字段")
	}
	// 倍率/格子/中心任一变动都算手动编辑：同周期重掷时连同当前快照一起保留。
	sets = append(sets, `manual=1`)
	sets = append(sets, `updated_ts=?`)
	args = append(args, time.Now().Unix(), loc, fishKey)
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE fish_active_zone SET `+strings.Join(sets, ",")+` WHERE loc=? AND fish_key=?`, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("该鱼当前周期没有活跃区快照")
	}
	// 倍率真源同步：后台改单鱼倍率时写回 fish_active_boost，避免被重掷冲掉。
	// 保留原 rarity_class（分档标签不随手动倍率变），source 标记 admin 手改。
	if tempWeight != nil {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
			 VALUES(?,?,?,COALESCE((SELECT rarity_class FROM fish_active_boost WHERE loc=? AND fish_key=?),4),'admin',strftime('%s','now'))
			 ON CONFLICT(loc,fish_key) DO UPDATE SET boost=excluded.boost,source='admin',updated_ts=excluded.updated_ts`,
			loc, fishKey, *tempWeight, loc, fishKey)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
