package paint

// 画笔配置的本地 JSON 导入/导出：把一张地图的完整画笔配置写成文件，
// 放在与纸地图贴图（ref/paper_maps/）同级的 ref/fish_paint/ 与
// ref/water_paint/ 下，便于玩家之间传递地图配置。
//
// 本文件只依赖 Deps 接口，不碰 rf4server 的 DB/配置。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	FishBundleFormat  = "rf4-fish-paint"
	WaterBundleFormat = "rf4-water-paint"
	BundleVersion     = 1
	maxBundleRows     = 2000
)

// FishBundle 是一张地图的全部鱼群画笔信息。
// 生态化口径：rows 每行已带 zone_cells（手涂热点格）与 zone_points（每条鱼
// 自身的视觉证据点位）；global_zone / active_zones 是 v1 老格式的兼容字段，
// 导出时不再写入，导入时读取但忽略，不再写回任何快照或通用点位。
type FishBundle struct {
	Format     string               `json:"format"`
	Version    int                  `json:"version"`
	Loc        string               `json:"loc"`
	ExportedAt string               `json:"exported_at"`
	Rows       []FishPaint          `json:"rows"`
	Boosts     map[string]FishBoost `json:"boosts,omitempty"`
	// 兼容旧文件：这些字段只用于读入时容忍，不参与导出与写回。
	GlobalZone  *GlobalZonePoints `json:"global_zone,omitempty"`
	ActiveZones []FishActiveZone  `json:"active_zones,omitempty"`
}

// WaterBundle 是一张地图的全部水域标记。
type WaterBundle struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	Loc        string      `json:"loc"`
	ExportedAt string      `json:"exported_at"`
	Cells      []WaterCell `json:"cells"`
}

// bundleRootDir 解析 ref/ 目录：与 admin 的 findPaperMap 同源序
// （工作目录→上级→可执行文件目录→上级），找到实际部署的 ref/paper_maps/
// 后取其父目录。都没有时退回工作目录下的 ref/，由调用方创建文件夹。
func bundleRootDir() (string, error) {
	type candidate struct {
		dir  string
		path string
	}
	seen := map[string]bool{}
	var candidates []candidate
	add := func(dir string) {
		if dir == "" {
			return
		}
		root := filepath.Clean(filepath.Join(dir, "ref"))
		if seen[root] {
			return
		}
		seen[root] = true
		candidates = append(candidates, candidate{dir: root, path: filepath.Join(root, "paper_maps")})
	}
	if cwd, err := os.Getwd(); err == nil {
		add(cwd)
		add(filepath.Dir(cwd))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		add(dir)
		add(filepath.Dir(dir))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c.path); err == nil && info.IsDir() {
			return c.dir, nil
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Clean(filepath.Join(cwd, "ref")), nil
	}
	return "", bad("无法确定地图资源目录")
}

// bundleFileName 把 loc 收敛成安全文件名：只保留字母数字/汉字/_/-，
// 其余一律替换为 _，去掉首尾点与下划线，避免路径穿越和非法文件名。
func bundleFileName(loc string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(loc) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	name := strings.Trim(b.String(), "_.")
	if name == "" {
		name = "unknown"
	}
	runes := []rune(name)
	if len(runes) > 80 {
		name = string(runes[:80])
	}
	return name + ".json"
}

func writeBundle(dir, name string, v any) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", failed(err)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", failed(err)
	}
	b = append(b, '\n')
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", failed(err)
	}
	return path, nil
}

// ExportFishBundle 导出整图鱼群配置并返回落盘路径。
func (sv *Service) ExportFishBundle(ctx context.Context, loc string) (map[string]any, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	list, err := sv.ListPaint(ctx, loc)
	if err != nil {
		return nil, err
	}
	rows, _ := list["rows"].([]FishPaint)
	// 生态化后热区/点位都在每行里（zone_cells + zone_points），
	// 不再导出已废弃的 active_zones 快照与 global_zone 通用点位。
	bundle := &FishBundle{
		Format:     FishBundleFormat,
		Version:    BundleVersion,
		Loc:        loc,
		ExportedAt: time.Now().Format(time.RFC3339),
		Rows:       rows,
		Boosts:     map[string]FishBoost{},
	}
	for _, p := range rows {
		boost, source, ok := sv.Deps.FishBoostFor(ctx, loc, p.FishKey)
		if ok && boost > 0 && !math.IsNaN(boost) && !math.IsInf(boost, 0) {
			bundle.Boosts[p.FishKey] = FishBoost{Boost: boost, Source: source}
		}
	}
	root, err := bundleRootDir()
	if err != nil {
		return nil, err
	}
	name := bundleFileName(loc)
	path, err := writeBundle(filepath.Join(root, "fish_paint"), name, bundle)
	if err != nil {
		return nil, err
	}
	zoneCells, points := 0, 0
	for _, p := range rows {
		zoneCells += len(p.ZoneCells)
		points += len(p.Points)
	}
	return map[string]any{
		"ok": true, "file": name, "path": path,
		"rows": len(rows), "zone_cells": zoneCells, "evidence_points": points,
	}, nil
}

// ExportWaterBundle 导出整图水域标记并返回落盘路径。
func (sv *Service) ExportWaterBundle(ctx context.Context, loc string) (map[string]any, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	list, err := sv.ListWater(ctx, loc)
	if err != nil {
		return nil, err
	}
	rows, _ := list["rows"].([]WaterCell)
	bundle := &WaterBundle{
		Format:     WaterBundleFormat,
		Version:    BundleVersion,
		Loc:        loc,
		ExportedAt: time.Now().Format(time.RFC3339),
		Cells:      rows,
	}
	root, err := bundleRootDir()
	if err != nil {
		return nil, err
	}
	name := bundleFileName(loc)
	path, err := writeBundle(filepath.Join(root, "water_paint"), name, bundle)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "file": name, "path": path, "cells": len(rows)}, nil
}

// ImportFishBundle 用导出的 JSON 覆盖当前地图的鱼群配置。
// 文件的 loc 只作来源记录；实际写入目标恒为调用方传进来的当前地图。
func (sv *Service) ImportFishBundle(ctx context.Context, b *FishBundle, loc, actor string) (map[string]any, error) {
	if b == nil {
		return nil, bad("参数错误：空配置")
	}
	if b.Format != FishBundleFormat {
		return nil, bad("这不是鱼群画笔导出的 JSON（format 不匹配）")
	}
	if b.Version != BundleVersion {
		return nil, bad("不支持的配置版本: " + strconv.Itoa(b.Version))
	}
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	if len(b.Rows) > maxBundleRows {
		return nil, bad("鱼种条目超过上限 " + strconv.Itoa(maxBundleRows))
	}
	limit := PaintWeightCap
	seen := make(map[string]bool, len(b.Rows))
	for i := range b.Rows {
		p := &b.Rows[i]
		p.Loc = loc
		p.Enabled = true
		p.NormalizeCells()
		p.NormalizePoints()
		p.NormalizeZoneCells()
		if err := p.Validate(); err != nil {
			return nil, bad("第 " + strconv.Itoa(i+1) + " 条鱼 " + p.FishKey + "：" + err.Error())
		}
		if err := sv.validateHotspotWater(ctx, p); err != nil {
			return nil, err
		}
		if p.Weight > limit {
			return nil, bad(p.FishKey + " 基础权重超过上限 " + strconv.Itoa(limit))
		}
		for _, c := range p.Cells {
			if c[2] > limit {
				return nil, bad(p.FishKey + " 有格子权重超过上限 " + strconv.Itoa(limit))
			}
		}
		if seen[p.FishKey] {
			return nil, bad("鱼种重复: " + p.FishKey)
		}
		seen[p.FishKey] = true
		exists, err := sv.Deps.FishExists(ctx, p.FishKey)
		if err != nil {
			return nil, failed(err)
		}
		if !exists {
			return nil, bad("未知鱼种: " + p.FishKey)
		}
	}
	for fishKey, boost := range b.Boosts {
		if !seen[fishKey] {
			return nil, bad("热点倍率包含未导入鱼种: " + fishKey)
		}
		if boost.Boost <= 0 || math.IsNaN(boost.Boost) || math.IsInf(boost.Boost, 0) {
			return nil, bad(fishKey + " 热点倍率必须是大于 0 的有限数值")
		}
	}

	// 整图替换必须由数据层在一个事务中完成；失败时保留导入前的配置。
	if err := sv.Deps.ReplaceFishPaintLoc(ctx, loc, b.Rows, b.Boosts, actor); err != nil {
		return nil, failed(err)
	}
	// v1 老文件可能带 global_zone / active_zones：生态化后两者都已废弃，
	// 读入时容忍但不写回；热点与点位已在每行的 zone_cells / zone_points 里。
	zoneCells, points := 0, 0
	for _, p := range b.Rows {
		zoneCells += len(p.ZoneCells)
		points += len(p.Points)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_paint_import", loc,
		fmt.Sprintf("rows=%d zone_cells=%d evidence_points=%d from=%s", len(b.Rows), zoneCells, points, b.Loc))
	_ = sv.Deps.QueuePush(ctx, `{"op":"reload_fish_paint"}`)
	return map[string]any{"ok": true, "rows": len(b.Rows), "zone_cells": zoneCells, "evidence_points": points}, nil
}

// ImportWaterBundle 用导出的 JSON 整图替换水域标记；校验走 SaveWater 同一套护栏。
func (sv *Service) ImportWaterBundle(ctx context.Context, b *WaterBundle, loc, actor string) (map[string]any, error) {
	if b == nil {
		return nil, bad("参数错误：空配置")
	}
	if b.Format != WaterBundleFormat {
		return nil, bad("这不是水域画笔导出的 JSON（format 不匹配）")
	}
	if b.Version != BundleVersion {
		return nil, bad("不支持的配置版本: " + strconv.Itoa(b.Version))
	}
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	n, trimCells, err := sv.SaveWater(ctx, loc, b.Cells, actor)
	if err != nil {
		return nil, err
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_water_import", loc,
		fmt.Sprintf("cells=%d trim_cells=%d from=%s", n, trimCells, b.Loc))
	return map[string]any{"ok": true, "cells": n, "trim_cells": trimCells}, nil
}
