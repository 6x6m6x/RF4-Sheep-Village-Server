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

// 鱼情弹框的「鱼种视角」：同一格子、同一条鱼，列出它会吃的所有鱼饵，
// 按好/中/差三档排名，并给出饵效参数（判定强度、证据等级、官服占比、型号）。
// 权重链与 bait_drop_weights.go / 判鱼侧同序：底权重(override/paint) →
// 手涂热点零和 → 环境咬钩意愿；不做食性过滤，食性只在逐饵评估时用。
// 只读诊断接口，不掷骰、不写库。

type fishBaitRankRow struct {
	ItemID       string  `json:"item_id"`
	NameZh       string  `json:"name_zh"`
	Category     int64   `json:"category"`
	Sub          int64   `json:"sub"`
	SubLabel     string  `json:"sub_label"`
	CategoryName string  `json:"category_name"`
	Tier         int     `json:"tier"`
	TierName     string  `json:"tier_name"`
	Strength     float64 `json:"strength"`
	// DietStrength 是后台「鱼饵偏好 → 鱼的习性（按类）」里的食性数值，
	// 与档位系数 Strength（×1/×0.6/×0.1）不是同一个东西。
	DietKey      string  `json:"diet_key"`
	DietLabel    string  `json:"diet_label"`
	DietStrength float64 `json:"diet_strength"`
	EvidenceTier int     `json:"evidence_tier"`
	OfficialPct  float64 `json:"official_pct"`
	Reason       string  `json:"reason"`
	Weight       float64 `json:"weight"`
	Share        float64 `json:"share"`
	ShareInFish  float64 `json:"share_in_fish"`
}

// fishBaitRankMax 每档最多返回条目，避免一条鱼上千款证据饵把弹框撑爆。
const fishBaitRankMax = 80

// 与后台「鱼饵偏好」页「鱼的习性（按类）」列同一套中文名。
var fishBaitDietLabels = map[string]string{
	"lure": "拟饵", "worm": "蠕虫", "fish": "饵鱼", "boilie": "煮饵",
	"plant": "植物", "crustacean": "甲壳", "plankton": "浮游",
}

// handleFishBaitRanks GET /api/fish/fish-bait-ranks?loc=&gx=&gz=&fish_key=
func (s *Server) handleFishBaitRanks(w http.ResponseWriter, r *http.Request) {
	loc := strings.TrimSpace(r.URL.Query().Get("loc"))
	fishKey := strings.TrimSpace(r.URL.Query().Get("fish_key"))
	gx, err1 := strconv.Atoi(r.URL.Query().Get("gx"))
	gz, err2 := strconv.Atoi(r.URL.Query().Get("gz"))
	if loc == "" || fishKey == "" || err1 != nil || err2 != nil {
		httpError(w, 400, "参数错误：需要 loc、gx、gz 和 fish_key")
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

	boostByFish := s.ecologyPaintBoosts(ctx, loc)
	span := int(baitDropClamp(baitDropFloat(tunables["fish_active_zone_span"], 128), 4, 512))
	water, _ := s.db.ListFishWaterCells(ctx, loc)

	// 与判鱼同序算点位真实权重：底权重 → 手涂热点零和 → 环境意愿。
	x, z := (float64(gx)+0.5)*paint.CellM, (float64(gz)+0.5)*paint.CellM
	ck := paint.CellKey(gx, gz)
	presentWeight := 0.0
	targetBase := 0.0
	targetActive := false
	for _, rr := range roster {
		key := rr.FishKey
		base := rr.Catches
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
					base *= hf
				} else {
					base *= cf
				}
				if key == fishKey {
					targetActive = true
				}
			}
		}
		eco := ecology[key]
		if ecologyOn && eco.enabled {
			base *= gameserver.ExportedFishDielWeight(key, hour, eco.dielCurve, eco.dielMask)
		}
		if base > 0 && !math.IsNaN(base) && !math.IsInf(base, 0) {
			presentWeight += base
			if key == fishKey {
				targetBase = base
			}
		}
	}

	fishName := names[fishKey]
	if fishName == "" {
		fishName = fishKey
	}
	eco := ecology[fishKey]
	// 习性饵强度真源：fish_ecology.diet_json，与「鱼饵偏好」页展示的按类数值一致。
	diet := map[string]float64{}
	_ = json.Unmarshal([]byte(eco.dietJSON), &diet)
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
	// 官服占比按该鱼全部有效纪录归一化（与 bait_drop_weights.go 同口径）。
	for _, byBait := range official {
		total := 0.0
		for _, n := range byBait {
			total += n
		}
		if total > 0 {
			for bait := range byBait {
				byBait[bait] = byBait[bait] / total * 100
			}
		}
	}

	allBaits, _ := s.loadBaitCatalog(ctx)
	carnivore := gameserver.ExportedCarnivoreByDiet(eco.dietJSON)
	rows := make([]fishBaitRankRow, 0, 256)
	denom := baitDropDenom(presentWeight, denomFloor)
	for _, cand := range allBaits {
		tier, strength, reason := baitDropEvaluate(fishName, cand, evidence[fishKey], official[fishKey], eco.dietJSON, carnivore)
		if tier == baitDropTierBlocked || strength <= 0 {
			continue
		}
		// 一款饵可对应多个食性键（杂类），取这条鱼在该类里最高的习性强度展示。
		dietKey := ""
		dietStrength := 0.0
		for _, dk := range gameserver.ExportedBaitDietKeys(cand.Category, cand.Sub) {
			if v := diet[dk]; v > dietStrength {
				dietStrength, dietKey = v, dk
			}
		}
		canonical := gameserver.ExportedCanonicalBaitID(cand.ItemID)
		weight := targetBase * strength
		share := 0.0
		if denom > 0 {
			share = weight / denom * 100
		}
		shareInFish := 0.0
		if targetBase > 0 {
			shareInFish = strength * 100
		}
		rows = append(rows, fishBaitRankRow{
			ItemID: cand.ItemID, NameZh: cand.NameZh, Category: cand.Category, Sub: cand.Sub,
			SubLabel: cand.SubLabel, CategoryName: baitCategoryLabel(cand.Category),
			Tier: tier, TierName: baitDropTierName(tier), Strength: strength,
			DietKey: dietKey, DietLabel: fishBaitDietLabels[dietKey], DietStrength: dietStrength,
			EvidenceTier: evidenceTier(evidence[fishKey], canonical),
			OfficialPct:  official[fishKey][canonical], Reason: reason,
			Weight: weight, Share: share, ShareInFish: shareInFish,
		})
	}
	total := len(rows)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Tier != rows[j].Tier {
			return rows[i].Tier < rows[j].Tier
		}
		if math.Abs(rows[i].Weight-rows[j].Weight) > 1e-9 {
			return rows[i].Weight > rows[j].Weight
		}
		return rows[i].ItemID < rows[j].ItemID
	})
	// 每档只留前 fishBaitRankMax 条，超出的在 total 里体现。
	perTier := [3]int{}
	kept := make([]fishBaitRankRow, 0, fishBaitRankMax*3)
	for _, row := range rows {
		if row.Tier >= 0 && row.Tier < 3 {
			if perTier[row.Tier] >= fishBaitRankMax {
				continue
			}
			perTier[row.Tier]++
		}
		kept = append(kept, row)
	}

	writeJSON(w, map[string]any{
		"loc": loc, "gx": gx, "gz": gz, "fish_key": fishKey, "fish_name": fishName,
		"hour": hour, "zone_on": zoneOn, "active": targetActive,
		"denom_floor": denomFloor, "denom": denom,
		"point_weight": targetBase, "present_weight": presentWeight,
		"total": total, "truncated_per_tier": fishBaitRankMax,
		"rows": kept,
	})
}
