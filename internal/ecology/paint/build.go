package paint

import (
	"sort"
	"strings"
	"time"
)

// RosterEntry 是本图鱼种名册的一条记录（catch 为名册基准权重）。
type RosterEntry struct {
	FishKey string
	Catches float64
}

// WeightOverride 是后台数值调整覆盖。
type WeightOverride struct {
	Enabled bool
	Weight  float64
}

// BuildInput 是一张图一次全量重掷所需的全部输入；全部由原生适配层从 DB/tunables 读出后传入。
type BuildInput struct {
	Loc       string
	Epoch     int64
	Span      int
	Boost     float64 // 全局兜底倍率（鱼种未配置时使用）
	Salt      int64
	Roster    []RosterEntry
	Paints    map[string]FishPaint
	Water     []WaterCell
	Overrides map[string]WeightOverride
	// BoostByFish 每条鱼按稀有度分档的活跃倍率；命中即覆盖全局 Boost。
	BoostByFish map[string]float64
	Manual      map[string]FishActiveZone
	// GlobalZone 是全域鱼共享的通用点位；区域鱼只读自己的 Points。
	GlobalZone GlobalZonePoints
}

// emptyZone 保留快照条数用的空区：关开关、深水、无位可排都走这里，绝不重叠。
func emptyZone(in BuildInput, fishKey, mode string, side int) FishActiveZone {
	return FishActiveZone{Loc: in.Loc, FishKey: fishKey, Mode: mode,
		Cells: [][2]int{}, Epoch: in.Epoch, ResetTs: ResetUnix(in.Epoch),
		UpdatedTs: time.Now().Unix(), Side: side}
}

func waterPoints(water []WaterCell) [][2]int {
	out := make([][2]int, 0, len(water))
	for _, c := range water {
		if c.Depth > 0 {
			out = append(out, [2]int{c.GX, c.GZ})
		}
	}
	return DedupPoints(out)
}

// BuildZones 按当前 epoch/salt、画笔、水域与分组规则生成一张图的全量活跃区快照。
// 每条鱼由 zone_enabled 独立决定要不要活跃区：区域鱼按分组共用涂色格并集，
// 全域鱼各自独立、只读取通用绿色点位；深水鱼与关闭开关的鱼保留空区行。
// 全局严格互斥：先登记手动区，再按权重从高到低排自动区；排不下就空区，绝不重叠。
// 只读输入、不写库，由调用方决定是否落库。
func BuildZones(in BuildInput) []FishActiveZone {
	next := make([]FishActiveZone, 0, len(in.Roster))
	if len(in.Roster) == 0 {
		return next
	}
	type entry struct {
		key         string
		mode        string
		group       string
		paint       [][2]int
		weight      float64
		zoneEnabled bool
		zoneMode    string
		points      [][2]int
	}
	entries := make([]entry, 0, len(in.Roster))
	zones := make(map[string]FishActiveZone, len(in.Roster))
	for _, r := range in.Roster {
		e := entry{key: r.FishKey, mode: "global", weight: r.Catches, zoneMode: ZoneModeRandom}
		if p, ok := in.Paints[r.FishKey]; ok {
			e.mode = p.Mode
			e.group = strings.TrimSpace(p.Group)
			e.weight = float64(p.Weight)
			e.zoneEnabled = p.ZoneEnabled
			e.zoneMode = NormalizeZoneMode(p.ZoneMode)
			e.points = p.Points
			for _, c := range p.Cells {
				e.paint = append(e.paint, [2]int{c[0], c[1]})
			}
		}
		if ov, ok := in.Overrides[r.FishKey]; ok && ov.Enabled && ov.Weight > 0 {
			e.weight = ov.Weight
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].weight != entries[j].weight {
			return entries[i].weight > entries[j].weight
		}
		return entries[i].key < entries[j].key
	})
	occupied := map[int64]struct{}{}
	manualByID := map[string]FishActiveZone{}
	eligible := make([]entry, 0, len(entries))
	for _, e := range entries {
		if e.mode == "deep" || !e.zoneEnabled {
			zones[e.key] = emptyZone(in, e.key, e.mode, ZoneSide)
			continue
		}
		eligible = append(eligible, e)
	}
	// 手动区优先占格，自动区只能绕开它；手动区自身仍按用户最后一次拖动为准。
	for _, e := range eligible {
		id := "fish:" + e.key
		if e.mode == "area" && e.group != "" {
			id = "grp:" + e.group
		}
		mz, ok := in.Manual[e.key]
		if !ok || len(mz.Cells) == 0 {
			continue
		}
		if _, exists := manualByID[id]; exists {
			continue
		}
		manualByID[id] = mz
		for _, c := range mz.Cells {
			occupied[CellKey(c[0], c[1])] = struct{}{}
		}
	}
	type zoneGroup struct {
		id       string
		items    []entry
		isGlobal bool
	}
	groups := make([]*zoneGroup, 0, len(eligible))
	groupIndex := map[string]*zoneGroup{}
	for _, e := range eligible {
		id := "fish:" + e.key
		isGlobal := e.mode == "global"
		if e.mode == "area" && e.group != "" {
			id = "grp:" + e.group
		}
		g, ok := groupIndex[id]
		if !ok {
			g = &zoneGroup{id: id, isGlobal: isGlobal}
			groupIndex[id] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, e)
	}
	for _, g := range groups {
		seedKey := g.items[0].key
		side, extra := ZoneSide, 0
		zoneMode := NormalizeZoneMode(g.items[0].zoneMode)
		points := make([][2]int, 0)
		region := make([][2]int, 0)
		if g.isGlobal {
			// 全域鱼不吃分组、不吃涂色格，只读通用绿色点位；每条鱼独立种子。
			zoneMode = NormalizeZoneMode(in.GlobalZone.ZoneMode)
			points = append(points, in.GlobalZone.Points...)
		} else {
			side, extra = Profile(len(g.items))
			seenPaint := map[int64]struct{}{}
			for _, e := range g.items {
				for _, c := range e.paint {
					k := CellKey(c[0], c[1])
					if _, ok := seenPaint[k]; ok {
						continue
					}
					seenPaint[k] = struct{}{}
					region = append(region, c)
				}
				points = append(points, e.points...)
			}
		}
		points = DedupPoints(points)
		if mz, ok := manualByID[g.id]; ok {
			z := emptyZone(in, seedKey, g.items[0].mode, side)
			z.Cells = append([][2]int{}, mz.Cells...)
			z.Centers = append([][2]int{}, mz.Centers...)
			if len(z.Centers) == 0 {
				z.Centers = DeriveCenters(mz.Cells, side)
			}
			z.TempWeight = mz.TempWeight
			z.Manual = true
			if mz.Side >= 3 {
				z.Side = mz.Side
			}
			for _, e := range g.items {
				member := z
				member.FishKey = e.key
				member.Cells = append([][2]int{}, z.Cells...)
				member.Centers = append([][2]int{}, z.Centers...)
				zones[e.key] = member
			}
			continue
		}
		freePts := FreeCenters(points, occupied, side)
		freeRegion := FreeCenters(region, occupied, side)
		if len(region) == 0 && len(in.Water) > 0 {
			freeRegion = FreeCenters(waterPoints(in.Water), occupied, side)
		}
		canGenerate := true
		if zoneMode == ZoneModeFixed && len(freePts) == 0 {
			canGenerate = false // 固定点位被占满，低权鱼直接不排
		}
		if zoneMode == ZoneModeMixed && len(freePts) == 0 {
			canGenerate = false // 混合区至少要有一块来自固定点
		}
		if len(region) > 0 && len(freePts) == 0 && len(freeRegion) == 0 {
			canGenerate = false
		}
		if len(region) == 0 && len(in.Water) > 0 && len(freeRegion) == 0 && len(freePts) == 0 {
			canGenerate = false
		}
		z := emptyZone(in, seedKey, g.items[0].mode, side)
		if canGenerate {
			genRegion := region
			if len(freeRegion) > 0 {
				genRegion = freeRegion
			}
			opt := []ZoneOpts{{Side: side, Extra: extra, ZoneMode: zoneMode, Points: freePts}}
			seedBoost := in.Boost
			if b, ok := in.BoostByFish[seedKey]; ok && b > 0 {
				seedBoost = b
			}
			z = GenerateZone(in.Loc, seedKey, g.items[0].mode, genRegion,
				in.Epoch, in.Span, seedBoost, in.Salt, in.Water, opt...)
			// 生成侧兜底可能重新撒点；严格互斥在这里最后把关。
			if ZoneOverlaps(z.Cells, occupied) {
				z = emptyZone(in, seedKey, g.items[0].mode, side)
			}
		}
		for _, c := range z.Cells {
			occupied[CellKey(c[0], c[1])] = struct{}{}
		}
		for _, e := range g.items {
			member := z
			member.FishKey = e.key
			if b, ok := in.BoostByFish[e.key]; ok && b > 0 && len(member.Cells) > 0 {
				member.TempWeight = b // 每条鱼按自己的稀有度倍率，不被同组 seed 鱼带偏
			}
			member.Cells = append([][2]int{}, z.Cells...)
			member.Centers = append([][2]int{}, z.Centers...)
			zones[e.key] = member
		}
	}
	for _, r := range in.Roster {
		z, ok := zones[r.FishKey]
		if !ok {
			z = emptyZone(in, r.FishKey, "global", ZoneSide)
		}
		next = append(next, z)
	}
	return next
}
