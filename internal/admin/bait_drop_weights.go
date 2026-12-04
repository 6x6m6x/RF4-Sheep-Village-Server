package admin

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/gameserver"
)

// 饵落点查看：按编辑器点选的 8m 格，给出当前鱼饵下所有本图鱼种的点位权重。
// 口径与生态化发鱼链一致（2026-12-02）：
//   画笔格权重 → 手涂热点区零和聚团 → 昼夜生态权重（咬钩意愿）
//   → 饵规则/证据分档 → 真实动态分母。
// 分母 = 本点位所有会出现的鱼的权重和（含不吃这款饵的鱼），分子才是该鱼
// 吃这款饵的有效权重；吃饵鱼要从其它鱼的缝隙里挤过去。
// suppress/inhibit/污染池已废弃；诊断接口只读，不掷骰、不写库。

// baitDropTierBlocked 表示这款饵被规则判定为不吃（无权重）。
const baitDropTierBlocked = 3

type baitDropWeightRow struct {
	FishKey    string  `json:"fish_key"`
	FishName   string  `json:"fish_name"`
	Tier       int     `json:"tier"`
	TierName   string  `json:"tier_name"`
	Weight     float64 `json:"weight"`
	BaseWeight float64 `json:"base_weight"`
	Share      float64 `json:"share"`
	Active     bool    `json:"active"`
	Reason     string  `json:"reason"`
}

type baitDropEvidence struct {
	bait string
	tier int
	ev   int
}

type baitDropEcology struct {
	enabled   bool
	dietJSON  string
	dielCurve string
	dielMask  int64
}

func baitDropTierName(tier int) string {
	switch tier {
	case baitfirst.TierGood:
		return "好饵组"
	case baitfirst.TierMid:
		return "中饵组"
	case baitfirst.TierBad:
		return "差饵组"
	default:
		return "不吃组"
	}
}

func baitDropFloat(v string, def float64) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return f
}

func baitDropClamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (s *Server) ecologyPaintBoosts(ctx context.Context, loc string) map[string]float64 {
	out := map[string]float64{}
	rows, err := s.db.SQL.QueryContext(ctx, `
		SELECT p.fish_key,
		       CASE
		           WHEN b.source LIKE 'fish_config_all%' AND p.weight>0 THEN
		               CASE WHEN p.weight<=5 THEN 3 WHEN p.weight<=12 THEN 6 ELSE 12 END
		           ELSE COALESCE(b.boost, CASE WHEN p.weight<=5 THEN 3 WHEN p.weight<=12 THEN 6 ELSE 12 END)
		       END
		  FROM fish_paint p
		  LEFT JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		 WHERE p.loc=?`, loc)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var boost float64
		if rows.Scan(&key, &boost) == nil && boost > 0 {
			out[key] = boost
		}
	}
	return out
}

// hotspotSums 给落点详情/饵排名/鱼获预期共用：算一条鱼的活动区 S、热点 Sh，
// 以及非热点格里最低基础权重 minCold。minCold 是「折算后不低于 1」的约束入口。
func hotspotSums(p paint.FishPaint, hot map[int64]struct{}, water []paint.WaterCell, span int) (total, hotSum, minCold float64) {
	if p.Mode == "area" && len(p.Cells) > 0 {
		for _, c := range p.Cells {
			w := float64(c[2])
			total += w
			if _, hit := hot[paint.CellKey(c[0], c[1])]; hit {
				hotSum += w
			} else if minCold <= 0 || w < minCold {
				minCold = w
			}
		}
		return total, hotSum, minCold
	}
	minCold = float64(p.Weight)
	painted, count, hotCount := false, 0, 0
	for _, cell := range water {
		if cell.Depth <= 0 {
			continue
		}
		painted = true
		if p.Mode == "deep" && float64(cell.Depth) < p.DeepMinM {
			continue
		}
		count++
		if _, ok := hot[paint.CellKey(cell.GX, cell.GZ)]; ok {
			hotCount++
		}
	}
	if !painted {
		count, hotCount = span*span, len(hot)
	}
	total = minCold * float64(count)
	hotSum = minCold * float64(hotCount)
	return total, hotSum, minCold
}

// baitDropDenom 与判鱼共用一个概率分母口径：权重合计不足下限就按下限算。
func baitDropDenom(totalWeight, floor float64) float64 {
	if floor > 0 && totalWeight < floor {
		return floor
	}
	return totalWeight
}

func baitDropLureOnly(dietJSON string) bool {
	var diet map[string]float64
	if json.Unmarshal([]byte(dietJSON), &diet) != nil {
		return false
	}
	lure, other := diet["lure"], 0.0
	for k, v := range diet {
		if k != "lure" && v > other {
			other = v
		}
	}
	return lure >= 0.6 && other < 0.1
}

// baitDropEvaluate 对「一条鱼 × 一款饵」给出档位、偏好强度与中文理由。
// 规则判定与档位排序都复用判鱼侧导出函数，避免预览和实际发鱼两套口径。
func baitDropEvaluate(fishName string, cand baitCatalogEntry, ev []baitDropEvidence, pct map[string]float64, dietJSON string, carnivore bool) (int, float64, string) {
	canonical := gameserver.ExportedCanonicalBaitID(cand.ItemID)
	lureType, baitType := int64(0), int64(0)
	if cand.Category == 17 {
		lureType = cand.Sub
	} else {
		baitType = cand.Sub
	}
	baitName := cand.NameZh
	if baitName == "" {
		baitName = cand.ItemID
	}
	verdict, strength, reason := gameserver.ExportedBaitVerdict(
		fishName, cand.ItemID, baitName, cand.Category, lureType, baitType,
		pct[canonical], evidenceTier(ev, canonical), carnivore)
	tier := baitfirst.TierBad
	switch verdict {
	case "blocked":
		tier = baitDropTierBlocked
	case "bite", "fallback":
		tier = previewTier(fishName, cand.ItemID, ev, pct, canonical, cand.Category == 17 && baitDropLureOnly(dietJSON))
	}
	return tier, strength, reason
}

// handleBaitDropWeights GET /api/fish/bait-drop-weights?loc=&gx=&gz=&bait=
// bait 留空表示「点位鱼情」视角：不做食性过滤，返回本格全部在场鱼及真实权重
// （tier=4、TierName=在场鱼、Weight=真实权重、Share=该鱼在分母中的占比）。
func (s *Server) handleBaitDropWeights(w http.ResponseWriter, r *http.Request) {
	loc := strings.TrimSpace(r.URL.Query().Get("loc"))
	baitID := strings.TrimSpace(r.URL.Query().Get("bait"))
	gx, err1 := strconv.Atoi(r.URL.Query().Get("gx"))
	gz, err2 := strconv.Atoi(r.URL.Query().Get("gz"))
	cat, _ := strconv.ParseInt(r.URL.Query().Get("cat"), 10, 64)
	sub, _ := strconv.ParseInt(r.URL.Query().Get("sub"), 10, 64)
	if loc == "" || err1 != nil || err2 != nil {
		httpError(w, 400, "参数错误：需要 loc、gx、gz")
		return
	}
	if gx < -paint.FishCellAbsMax || gx > paint.FishCellAbsMax || gz < -paint.FishCellAbsMax || gz > paint.FishCellAbsMax {
		httpError(w, 400, "格子坐标超出合理范围")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	tunables, _ := s.db.TunableList(ctx)
	denomFloor := 0.0
	if strings.TrimSpace(tunables["bait_first_denom_floor_enabled"]) == "1" {
		denomFloor = baitDropClamp(baitDropFloat(tunables["bait_first_denom_floor"], 124), 1, 100000)
	}
	zoneOn := strings.TrimSpace(tunables["fish_active_zone_enabled"]) == "1"
	ecologyOn := strings.TrimSpace(tunables["fish_ecology_enabled"]) == "1"
	hour := gameserver.ExportedWorldHour(time.Now().Unix())

	roster, err := s.db.LocRoster(ctx, loc)
	if err != nil || len(roster) == 0 {
		httpError(w, 500, "读取本图鱼种名册失败")
		return
	}
	names := map[string]string{}
	if rows, e := s.db.SQL.QueryContext(ctx, `SELECT fish_key,COALESCE(fish_zh,'') FROM loc_wiki_fish WHERE loc=?`, loc); e == nil {
		for rows.Next() {
			var k, n string
			if rows.Scan(&k, &n) == nil {
				names[k] = n
			}
		}
		rows.Close()
	}

	paints := map[string]paint.FishPaint{}
	if all, e := s.db.ListFishPaint(ctx, loc); e == nil {
		for _, p := range all {
			paints[p.FishKey] = p
		}
	}
	overrides, _ := s.db.FishWeightOverrides(ctx, loc)

	// 落点水深只取编辑器手涂格；没涂水域的图按深度未知处理（全域鱼不受影响）。
	depth := 0.0
	depthKnown := false
	if water, e := s.db.ListFishWaterCells(ctx, loc); e == nil {
		for _, c := range water {
			if c.GX == gx && c.GZ == gz {
				depth, depthKnown = float64(c.Depth), c.Depth > 0
				break
			}
		}
	}

	ecology := map[string]baitDropEcology{}
	if rows, e := s.db.SQL.QueryContext(ctx,
		`SELECT fish_key,COALESCE(diet_json,'{}'),COALESCE(diel_curve,''),COALESCE(diel_mask,0),COALESCE(enabled,0) FROM fish_ecology`); e == nil {
		for rows.Next() {
			var key, diet, curve string
			var mask int64
			var enabled int
			if rows.Scan(&key, &diet, &curve, &mask, &enabled) == nil {
				ecology[key] = baitDropEcology{enabled: enabled == 1, dietJSON: diet, dielCurve: curve, dielMask: mask}
			}
		}
		rows.Close()
	}

	// 聚团强度真源按 (水域,鱼种) 稀有度分档。
	boostByFish := s.ecologyPaintBoosts(ctx, loc)
	span := int(baitDropClamp(baitDropFloat(tunables["fish_active_zone_span"], 128), 4, 512))
	water, _ := s.db.ListFishWaterCells(ctx, loc)

	// 生态化权重链（与判鱼 bait_first_roll.go 同序）：
	//   点位底权重（roster/override/paint）→ 手涂热点零和聚团 → 环境咬钩意愿。
	// suppress / inhibit / 污染池已废弃。
	x, z := (float64(gx)+0.5)*paint.CellM, (float64(gz)+0.5)*paint.CellM
	envBase := make(map[string]float64, len(roster))
	hotspotFactor := map[string]float64{}
	hotspotActive := map[string]bool{}
	ck := paint.CellKey(gx, gz)
	for _, r := range roster {
		key := r.FishKey
		base := r.Catches
		if ov, ok := overrides[key]; ok {
			if ov.Enabled && ov.Weight > 0 {
				base = ov.Weight
			} else {
				base = 0
			}
		}
		p, hasPaint := paints[key]
		if hasPaint {
			if pw := paint.WeightAt(p, x, z, true, depthKnown, depth); pw >= 0 {
				base = pw
			}
		}
		if base <= 0 || math.IsNaN(base) || math.IsInf(base, 0) {
			continue
		}

		// 热点零和折算：热区内格 ×hotFactor，其余 ×coldFactor，总量守恒。
		if zoneOn && hasPaint && p.ZoneEnabled && len(p.ZoneCells) > 0 {
			hotCells := map[int64]struct{}{}
			for _, hc := range p.ZoneCells {
				hotCells[paint.CellKey(hc[0], hc[1])] = struct{}{}
			}
			total, hotSum, minCold := hotspotSums(p, hotCells, water, span)
			boost := boostByFish[key]
			if boost <= 0 {
				boost = baitDropFloat(tunables["fish_active_zone_boost"], 12)
			}
			if hf, cf, active := baitfirst.ClusterRedistributeWithFloor(total, hotSum, minCold, boost); active {
				if _, inHot := hotCells[ck]; inHot {
					hotspotFactor[key] = hf
				} else {
					hotspotFactor[key] = cf
				}
				hotspotActive[key] = true
			}
		}

		eco := ecology[key]
		if ecologyOn && eco.enabled {
			base *= gameserver.ExportedFishDielWeight(key, hour, eco.dielCurve, eco.dielMask)
		}
		if base > 0 && !math.IsNaN(base) && !math.IsInf(base, 0) {
			envBase[key] = base
		}
	}

	// companion 证据与官服渔获占比共同决定好/中/差档，顺序与 baitFirstTier 一致。
	evidence := map[string][]baitDropEvidence{}
	if rows, e := s.db.SQL.QueryContext(ctx, `SELECT fish_key,bait_id,tier,evidence FROM companion_bait_fish`); e == nil {
		for rows.Next() {
			var fish, bait string
			var tier, ev int
			if rows.Scan(&fish, &bait, &tier, &ev) == nil {
				evidence[fish] = append(evidence[fish], baitDropEvidence{bait: bait, tier: tier, ev: ev})
			}
		}
		rows.Close()
	}
	official := map[string]map[string]float64{}
	if rows, e := s.db.SQL.QueryContext(ctx,
		`SELECT fish_key,bait_id,COUNT(*) FROM rf4records_catch WHERE fish_key<>'' AND bait_id<>'' GROUP BY fish_key,bait_id`); e == nil {
		for rows.Next() {
			var fish, bait string
			var n float64
			if rows.Scan(&fish, &bait, &n) == nil {
				if official[fish] == nil {
					official[fish] = map[string]float64{}
				}
				official[fish][gameserver.ExportedCanonicalBaitID(bait)] = n
			}
		}
		rows.Close()
	}
	// 占比分母用该鱼全部有效纪录，避免只按返回行归一化。
	totals := map[string]float64{}
	for fish, byBait := range official {
		total := 0.0
		for _, n := range byBait {
			total += n
		}
		if total > 0 {
			for bait := range byBait {
				byBait[bait] = byBait[bait] / total * 100
			}
		}
		totals[fish] = total
	}

	allBaits, _ := s.loadBaitCatalog(ctx)
	candidates := make([]baitCatalogEntry, 0, 1)
	baitName := baitID
	if baitID == "" {
		// 未选饵：不评估食性，只列本格在场鱼。
		baitName = "点位全部鱼（未选饵）"
	} else if baitID == "__series__" {
		// 系列汇总：在当前大类/二级系列里逐饵评估，每条鱼取最好的一档。
		for _, b := range allBaits {
			if cat != 0 && b.Category != cat {
				continue
			}
			if sub != 0 && b.Sub != sub {
				continue
			}
			candidates = append(candidates, b)
		}
		if len(candidates) == 0 {
			httpError(w, 400, "这个系列没有可用鱼饵")
			return
		}
		if sub != 0 {
			baitName = baitSubLabel(cat, sub) + "（系列汇总）"
		} else if cat != 0 {
			baitName = baitCategoryLabel(cat) + "（系列汇总）"
		} else {
			baitName = "全部鱼饵（系列汇总）"
		}
	} else {
		catalog := baitCatalogEntry{}
		want := gameserver.ExportedCanonicalBaitID(baitID)
		for _, b := range allBaits {
			if b.ItemID == baitID || gameserver.ExportedCanonicalBaitID(b.ItemID) == want {
				catalog = b
				break
			}
		}
		if catalog.ItemID == "" {
			catalog.ItemID = baitID
		}
		candidates = append(candidates, catalog)
		if catalog.NameZh != "" {
			baitName = catalog.NameZh
		}
	}

	rows := make([]baitDropWeightRow, 0, len(roster))
	presentWeight := 0.0 // 点位上所有会出现的鱼的权重和（含不吃这款饵的鱼）
	for _, r := range roster {
		key := r.FishKey
		// ① 环境最终权重已在上面算好；再叠手涂热点零和因子。
		base, exists := envBase[key]
		if !exists {
			continue
		}
		eco := ecology[key]

		active := hotspotActive[key]
		if active {
			base *= hotspotFactor[key]
		}
		if base <= 0 {
			continue
		}
		// 分母取样在食性判定之前：鱼都在场，不吃饵的鱼也要撑大分母。
		presentWeight += base

		// 未选饵的点位鱼情：直接给真实权重，不做食性过滤。
		if baitID == "" {
			rows = append(rows, baitDropWeightRow{
				FishKey: key, FishName: names[key], Tier: 4, TierName: "在场鱼",
				Weight: base, BaseWeight: base, Active: active, Reason: "本格在场鱼（未选饵）",
			})
			continue
		}

		bestTier, bestWeight, bestReason := baitDropTierBlocked, 0.0, ""
		carnivore := gameserver.ExportedCarnivoreByDiet(eco.dietJSON)
		for _, cand := range candidates {
			tier, strength, reason := baitDropEvaluate(
				names[key], cand, evidence[key], official[key], eco.dietJSON, carnivore)
			effective := base
			if tier == baitDropTierBlocked || strength <= 0 {
				effective = 0
			} else {
				effective *= strength
			}
			// 系列汇总取「档位最好、同档权重最高」的那一款饵。
			if tier < bestTier || (tier == bestTier && effective > bestWeight) {
				bestTier, bestWeight, bestReason = tier, effective, reason
			}
		}
		rows = append(rows, baitDropWeightRow{
			FishKey: key, FishName: names[key], Tier: bestTier, TierName: baitDropTierName(bestTier),
			Weight: bestWeight, BaseWeight: base, Active: active, Reason: bestReason,
		})
	}

	// totalWeight 仍是吃这款饵的有效权重合计，仅作展示；
	// 分母取点位全鱼权重和 presentWeight——与判鱼同口径，含不吃饵的鱼。
	totalWeight := 0.0
	for _, row := range rows {
		if row.Weight > 0 {
			totalWeight += row.Weight
		}
	}
	denom := baitDropDenom(presentWeight, denomFloor)
	if denom > 0 {
		for i := range rows {
			rows[i].Share = rows[i].Weight / denom * 100
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Tier != rows[j].Tier {
			return rows[i].Tier < rows[j].Tier
		}
		if math.Abs(rows[i].Weight-rows[j].Weight) > 1e-9 {
			return rows[i].Weight > rows[j].Weight
		}
		return rows[i].FishKey < rows[j].FishKey
	})

	writeJSON(w, map[string]any{
		"loc": loc, "gx": gx, "gz": gz, "bait": baitID, "bait_name": baitName,
		"hour": hour, "zone_on": zoneOn,
		"denom_floor": denomFloor, "denom": denom,
		"present_weight": presentWeight, "total_weight": totalWeight,
		"rows": rows,
	})
}

// evidenceTier 把当前饵在 companion 表里的证据档喂给规则判定，和判鱼缓存同源。
func evidenceTier(ev []baitDropEvidence, canonical string) int {
	for _, e := range ev {
		if gameserver.ExportedCanonicalBaitID(e.bait) == canonical {
			return e.tier
		}
	}
	return 0
}

// previewTier 与判鱼 baitFirstTier 同源：companion 证据等级直接决定档位，
// 无证据时用官服占比兜底。不再按「全表排名前 3」分档——现网每鱼数百款证据饵
// 会让好饵/中饵两档实际消失。
func previewTier(fishKey, baitID string, ev []baitDropEvidence, pct map[string]float64, canonical string, lureOnly bool) int {
	best, found := baitfirst.TierBad, false
	for _, e := range ev {
		if gameserver.ExportedCanonicalBaitID(e.bait) != canonical {
			continue
		}
		tier := gameserver.ExportedEvidenceTierToBaitTier(e.tier)
		if !found || tier < best {
			best = tier
		}
		found = true
	}
	if found {
		return best
	}
	for bait, p := range pct {
		if gameserver.ExportedCanonicalBaitID(bait) != canonical || p <= 0 {
			continue
		}
		if p >= 5 {
			return baitfirst.TierGood
		}
		return baitfirst.TierMid
	}
	if lureOnly {
		return baitfirst.TierGood
	}
	return baitfirst.TierBad
}
