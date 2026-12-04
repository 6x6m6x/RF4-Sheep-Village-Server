package store

import (
	"context"
	"time"

	"rf4server/internal/ecology/paint"
)

// 水域细格的领域定义与校验封装在 rf4server/internal/ecology/paint，这里只保留 SQLite 读写。
const FishCellAbsMax = paint.FishCellAbsMax

type WaterCell = paint.WaterCell

// ListFishWaterCells 读取某图的水域标记；未标记水域时返回空切片。
func (d *DB) ListFishWaterCells(ctx context.Context, loc string) ([]WaterCell, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT gx,gz,kind,depth FROM fish_water_mask WHERE loc=? ORDER BY gx,gz`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WaterCell{}
	for rows.Next() {
		var c WaterCell
		if err := rows.Scan(&c.GX, &c.GZ, &c.Kind, &c.Depth); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReplaceFishWaterCells 整图替换水域标记（后台保存时一次提交），depth<=0 的格子由调用方剔除。
func (d *DB) ReplaceFishWaterCells(ctx context.Context, loc string, cells []WaterCell) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_water_mask WHERE loc=?`, loc); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	ts := time.Now().Unix()
	for _, c := range cells {
		if _, err := stmt.ExecContext(ctx, loc, c.GX, c.GZ, c.Kind, c.Depth, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}
