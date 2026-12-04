package paint

import (
	"hash/fnv"
	"math/rand"
	"sort"
	"strconv"
	"time"
)

// ZoneOpts 控制单条鱼/同组鱼的活跃区尺寸、额外块数与固定点位模式。
type ZoneOpts struct {
	Side     int
	Extra    int
	ZoneMode string
	Points   [][2]int
}

// Profile 按同组区域鱼数量决定活跃块边长与额外块数。
func Profile(n int) (side, extra int) {
	switch {
	case n >= 10:
		return 5, 2
	case n >= 5:
		return 4, 1
	default:
		return ZoneSide, 0
	}
}

// Epoch / ResetUnix 是 3 天重掷周期号与下次重掷时间。
func Epoch(now time.Time) int64 { return now.Unix() / (ZoneDays * 24 * 3600) }

func ResetUnix(epoch int64) int64 { return (epoch + 1) * ZoneDays * 24 * 3600 }

// Seed 用 (loc, fishKey|分组, epoch, salt) 生成确定性随机种子。
func Seed(loc, fishKey string, epoch, salt int64) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(loc + "|" + fishKey + "|" + strconv.FormatInt(epoch, 10) + "|" + strconv.FormatInt(salt, 10)))
	return int64(h.Sum64())
}

// CellKey 把格坐标压成 int64（护栏 ±8192 内不会冲突）。
func CellKey(gx, gz int) int64 { return int64(gx)*100000 + int64(gz) }

// CellSet 把格子列表转成集合。
func CellSet(cells [][2]int) map[int64]struct{} {
	set := make(map[int64]struct{}, len(cells))
	for _, c := range cells {
		set[CellKey(c[0], c[1])] = struct{}{}
	}
	return set
}

// DedupPoints 按坐标去重，保留首次出现顺序。
func DedupPoints(src [][2]int) [][2]int {
	seen := map[int64]struct{}{}
	out := make([][2]int, 0, len(src))
	for _, p := range src {
		k := CellKey(p[0], p[1])
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, p)
	}
	return out
}

// DeriveCenters 从旧快照的 cells 反推中心，兼容迁移前没有 centers_json 的数据。
func DeriveCenters(cells [][2]int, side int) [][2]int {
	if len(cells) == 0 {
		return nil
	}
	if side < 3 {
		side = ZoneSide
	}
	set := CellSet(cells)
	off := (side - 1) / 2
	candidates := map[int64][2]int{}
	for _, c := range cells {
		for dx := -off; dx <= off; dx++ {
			for dz := -off; dz <= off; dz++ {
				cx, cz := c[0]-dx, c[1]-dz
				full := true
				for ax := -off; ax <= off && full; ax++ {
					for az := -off; az <= off; az++ {
						if _, ok := set[CellKey(cx+ax, cz+az)]; !ok {
							full = false
							break
						}
					}
				}
				if full {
					candidates[CellKey(cx, cz)] = [2]int{cx, cz}
				}
			}
		}
	}
	if len(candidates) == 0 {
		return [][2]int{cells[0]}
	}
	out := make([][2]int, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

// BlockCount 每轮独立重摇块数：区域鱼 1~3 块（同组多鱼再加 extra），
// 开启活跃区的全域鱼同样是 1~3 块，不再按旧口径给 2~5 块。
func BlockCount(mode string, rng *rand.Rand, extraOpt ...int) int {
	extra := 0
	if len(extraOpt) > 0 && extraOpt[0] > 0 {
		extra = extraOpt[0]
	}
	return 1 + rng.Intn(3) + extra
}

// GenerateZone 为一条鱼/一个分组生成当前 epoch 的活跃区。
// span 是格坐标参考上界；water 为空时不做水域裁剪；opts 可省略（默认 3x3 随机）。
func GenerateZone(loc, fishKey, mode string, painted [][2]int, epoch int64, span int, boost float64, salt int64, water []WaterCell, opts ...ZoneOpts) FishActiveZone {
	side, extra := ZoneSide, 0
	zoneMode, fixedPoints := ZoneModeRandom, [][2]int{}
	if len(opts) > 0 {
		if opts[0].Side >= 3 {
			side = opts[0].Side
		}
		extra = opts[0].Extra
		zoneMode = NormalizeZoneMode(opts[0].ZoneMode)
		fixedPoints = DedupPoints(opts[0].Points)
	}
	z := FishActiveZone{
		Loc: loc, FishKey: fishKey, Mode: mode, TempWeight: 1,
		Cells: [][2]int{}, Epoch: epoch, ResetTs: ResetUnix(epoch), UpdatedTs: time.Now().Unix(), Side: side,
	}
	if mode == "deep" || boost <= 0 {
		return z
	}
	if span < side {
		span = side
	}
	rng := rand.New(rand.NewSource(Seed(loc, fishKey, epoch, salt)))
	count := BlockCount(mode, rng, extra)
	off0, off1 := -((side - 1) / 2), side-1-((side-1)/2)
	clampCenter := func(v int) int {
		if v < -FishCellAbsMax-off0 {
			return -FishCellAbsMax - off0
		}
		if v > FishCellAbsMax-off1 {
			return FishCellAbsMax - off1
		}
		return v
	}

	centers := make([][2]int, 0, count)
	usedCenter := map[int64]struct{}{}
	addCenter := func(c [2]int) bool {
		k := CellKey(c[0], c[1])
		if _, ok := usedCenter[k]; ok {
			return false
		}
		usedCenter[k] = struct{}{}
		centers = append(centers, c)
		return true
	}
	pickUnique := func(region [][2]int, n int) {
		unique := DedupPoints(region)
		if len(unique) == 0 || n <= 0 {
			return
		}
		perm := rng.Perm(len(unique))
		picked := 0
		for _, idx := range perm {
			if picked >= n || len(centers) >= count {
				break
			}
			if addCenter(unique[idx]) {
				picked++
			}
		}
	}
	pickInRegion := func(region [][2]int) {
		set := CellSet(region)
		full, majority := make([][2]int, 0, len(region)), make([][2]int, 0, len(region))
		for _, c := range region {
			cx, cz := clampCenter(c[0]), clampCenter(c[1])
			hits := 0
			for dx := off0; dx <= off1; dx++ {
				for dz := off0; dz <= off1; dz++ {
					if _, ok := set[CellKey(cx+dx, cz+dz)]; ok {
						hits++
					}
				}
			}
			switch {
			case hits == side*side:
				full = append(full, c)
			case hits >= (side*side+1)/2:
				majority = append(majority, c)
			}
		}
		switch {
		case len(full) > 0:
			pickUnique(full, count-len(centers))
		case len(majority) > 0:
			pickUnique(majority, count-len(centers))
		default:
			pickUnique(region, count-len(centers))
		}
	}
	waterCells := make([][2]int, 0, len(water))
	for _, c := range water {
		if c.Depth > 0 {
			waterCells = append(waterCells, [2]int{c.GX, c.GZ})
		}
	}
	waterCells = DedupPoints(waterCells)
	var waterOnly map[int64]struct{}
	if len(waterCells) > 0 {
		waterOnly = CellSet(waterCells)
	}
	randomRegion := DedupPoints(painted)
	cropWater := waterOnly
	if mode == "area" && len(painted) > 0 {
		if waterOnly != nil {
			inWater := make([][2]int, 0, len(randomRegion))
			for _, c := range randomRegion {
				if _, ok := waterOnly[CellKey(c[0], c[1])]; ok {
					inWater = append(inWater, c)
				}
			}
			if len(inWater) > 0 {
				randomRegion = inWater
			} else {
				cropWater = nil
			}
		}
	} else if waterOnly != nil {
		randomRegion = waterCells
	}
	fixed := fixedPoints
	if len(fixed) > 0 && cropWater != nil {
		waterFixed := make([][2]int, 0, len(fixed))
		for _, c := range fixed {
			if _, ok := cropWater[CellKey(c[0], c[1])]; ok {
				waterFixed = append(waterFixed, c)
			}
		}
		if len(waterFixed) > 0 {
			fixed = waterFixed
		}
	}
	switch zoneMode {
	case ZoneModeFixed:
		pickUnique(fixed, count)
	case ZoneModeMixed:
		if len(fixed) > 0 {
			n := count
			if len(fixed) < n {
				n = len(fixed)
			}
			pickUnique(fixed, 1+rng.Intn(n))
		}
	}
	if len(centers) < count {
		pickInRegion(randomRegion)
	}
	if len(centers) == 0 {
		for len(centers) < count {
			addCenter([2]int{rng.Intn(span), rng.Intn(span)})
		}
	}

	cells := map[int64][2]int{}
	for _, c := range centers {
		cx, cz := clampCenter(c[0]), clampCenter(c[1])
		z.Centers = append(z.Centers, [2]int{cx, cz})
		for dx := off0; dx <= off1; dx++ {
			for dz := off0; dz <= off1; dz++ {
				gx, gz := cx+dx, cz+dz
				cells[CellKey(gx, gz)] = [2]int{gx, gz}
			}
		}
	}
	if cropWater != nil {
		for k := range cells {
			if _, ok := cropWater[k]; !ok {
				delete(cells, k)
			}
		}
		if len(cells) == 0 {
			for _, c := range centers {
				k := CellKey(c[0], c[1])
				if _, ok := cropWater[k]; ok {
					cells[k] = c
					break
				}
			}
		}
	}
	for _, c := range cells {
		z.Cells = append(z.Cells, c)
	}
	if len(z.Cells) > 0 {
		z.TempWeight = boost
	}
	return z
}

// ZoneOverlaps 判断一组格子是否与已占格冲突。
func ZoneOverlaps(cells [][2]int, occupied map[int64]struct{}) bool {
	for _, c := range cells {
		if _, hit := occupied[CellKey(c[0], c[1])]; hit {
			return true
		}
	}
	return false
}

// FreeCenters 只保留整块都不与已占格冲突的候选中心。
func FreeCenters(painted [][2]int, occupied map[int64]struct{}, sideOpt ...int) [][2]int {
	side := ZoneSide
	if len(sideOpt) > 0 && sideOpt[0] >= 3 {
		side = sideOpt[0]
	}
	off := (side - 1) / 2
	out := make([][2]int, 0, len(painted))
	for _, c := range painted {
		blocked := false
		for dx := -off; dx <= off && !blocked; dx++ {
			for dz := -off; dz <= off; dz++ {
				if _, hit := occupied[CellKey(c[0]+dx, c[1]+dz)]; hit {
					blocked = true
					break
				}
			}
		}
		if !blocked {
			out = append(out, c)
		}
	}
	return out
}
