package gameserver

import (
	"context"
	_ "embed"
	"encoding/csv"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
)

//go:embed assets/species_natural_history.tsv
var speciesNaturalHistoryTSV string

// naturalHistory 是逐鱼种的自然习性档案（PR987）：水层、逃逸方式、主食族与
// 鉴定把握。该表只做玩法调校的依据，不改鱼重/拉力/耐力/奖杯等结算数据。
type naturalHistory struct {
	layer, escape string
	food          []string
	confidence    float64
}

var speciesNaturalHistory = loadSpeciesNaturalHistory()

func loadSpeciesNaturalHistory() map[string]naturalHistory {
	rows, err := parseSpeciesNaturalHistory(speciesNaturalHistoryTSV)
	if err != nil {
		panic(err) // 编译进服务端的静态表，测试与生产使用同一个解析器。
	}
	return rows
}

func parseSpeciesNaturalHistory(data string) (map[string]naturalHistory, error) {
	reader := csv.NewReader(strings.NewReader(data))
	reader.Comma = '\t'
	reader.Comment = '#'
	reader.FieldsPerRecord = 10
	out := make(map[string]naturalHistory)
	for line := 1; ; line++ {
		r, err := reader.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("species natural history row %d: %w", line, err)
		}
		k := r[0]
		if _, duplicate := out[k]; duplicate || k == "" || strings.ToLower(k) != k || strings.ContainsAny(k, " \t") {
			return nil, fmt.Errorf("invalid or duplicate species key %q", k)
		}
		var conf float64
		switch r[2] {
		case "exact", "variant":
			conf = 1
		case "proxy":
			conf = .55
		case "unknown":
			conf = 0
		default:
			return nil, fmt.Errorf("%s: unknown identification %q", k, r[2])
		}
		valid := func(v string, options ...string) bool { return slices.Contains(options, v) }
		if !valid(r[3], "surface", "mid", "bottom", "mixed") ||
			!valid(r[5], "sprint", "cruise", "ambush", "dive", "roll", "pulse", "passive") {
			return nil, fmt.Errorf("%s: invalid layer or escape %q/%q", k, r[3], r[5])
		}
		food := strings.Split(r[4], ",")
		seen := map[string]bool{}
		for _, f := range food {
			if !valid(f, "fish", "invert", "shell", "plant", "plankton", "detritus") || seen[f] || len(food) > 4 {
				return nil, fmt.Errorf("%s: invalid diet %q", k, r[4])
			}
			seen[f] = true
		}
		if r[1] == "" || r[6] == "" || r[7] == "" {
			return nil, fmt.Errorf("%s: missing evidence or design notes", k)
		}
		if r[8] == r[9] {
			return nil, fmt.Errorf("%s: duplicate references", k)
		}
		for _, ref := range r[8:] {
			u, err := url.Parse(ref)
			if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
				return nil, fmt.Errorf("%s: invalid reference %q", k, ref)
			}
		}
		out[k] = naturalHistory{r[3], r[5], food, conf}
	}
	return out, nil
}

const builtInEcologySource = "local-sim:deterministic-v3"

// naturalLayerProfile 用自然习性表校正内置档案的水层区间（PR987）。
// 管理员自定义档案（Source != builtInEcologySource）与无把握条目保持原值。
func naturalLayerProfile(p fishEcologyProfile) fishEcologyProfile {
	h := speciesNaturalHistory[p.FishKey]
	if h.confidence == 0 || p.Source != builtInEcologySource {
		return p
	}
	var layers [3]float64
	switch h.layer {
	case "surface":
		layers = [3]float64{0, .16, .52}
	case "mid":
		layers = [3]float64{.18, .51, .85}
	case "bottom":
		layers = [3]float64{.50, .86, 1}
	case "mixed":
		// 随水体、季节和年龄换层的鱼保留现有档案范围。
		return p
	}
	blend := func(from, to float64) float64 { return from + .80*h.confidence*(to-from) }
	p.LayerMin = blend(p.LayerMin, layers[0])
	p.LayerPref = blend(p.LayerPref, layers[1])
	p.LayerMax = blend(p.LayerMax, layers[2])
	return p
}

// effectiveFishEcology 在逐鱼种生态开启时用自然习性表校正内置档案的水层。
// 关闭生态或管理员自定义档案时保持原值。
func (s *Server) effectiveFishEcology(ctx context.Context, c fishRollContext, key string) fishEcologyProfile {
	p := s.cachedFishEcology(ctx, c, key)
	if s.tunableF("fish_ecology_enabled", 0) == 1 {
		return naturalLayerProfile(p)
	}
	return p
}

// 通用饵类型 1 同时包含粮食、贝与肉，按实际物品分类。香精味和
// 配方不明的成品饵保留原有实测权重。
func naturalHookFood(b ruleBait) string {
	if b.category != catBait {
		return ""
	}
	switch b.id {
	case "bait_dreissena", "unio_crassus", "fb_mussel", "fb_scallop":
		return "shell"
	case "crab_meat", "crawfish_meat":
		return "invert"
	case "fish_pieces", "caviar":
		return "fish"
	case "corn", "peas", "potato", "wheat_grain", "watergrass", "cabbage", "sunflower_cake", "bread":
		return "plant"
	}
	switch b.baitType {
	case 2, 6, 7, 12, 16:
		return "invert"
	case 3, 4, 14, 15:
		// 蛙与活鱼都是较大的活动猎物。蛙是否允许仍由吃饵清单决定。
		return "fish"
	case 11, 13:
		return "plant"
	}
	return ""
}

func (h naturalHistory) foodAffinity(food string) float64 {
	if food == "" || h.confidence == 0 {
		return 1
	}
	match := .82
	if i := slices.Index(h.food, food); i >= 0 {
		match = [...]float64{1.18, 1.08, 1.02, 1}[i]
	}
	return 1 + h.confidence*(match-1)
}

// 用真实配方的原料占比微调已有的窝料加成。窝效底数、商品先验和
// 掠食鱼冻结仍由原规则决定。食谱不会把空载体变成鱼饵。
func naturalGroundbaitScale(p fishEcologyProfile, diet map[string]float64) float64 {
	h := speciesNaturalHistory[p.FishKey]
	if h.confidence == 0 || p.Source != builtInEcologySource {
		return 1
	}
	sum, total := 0.0, 0.0
	for _, family := range groundbaitFamilies {
		w := diet[family]
		if w <= 0 {
			continue
		}
		score := 1.0 // 成分不明确的煮饵沿用原配方评分。
		switch family {
		case "plant":
			score = max(h.foodAffinity("plant"), .5+.5*h.foodAffinity("detritus"))
			if slices.Contains(h.food, "plankton") {
				score = max(score, 1)
			}
		case "worm":
			score = h.foodAffinity("invert")
		case "crustacean":
			score = max(h.foodAffinity("invert"), h.foodAffinity("shell"))
		case "fish":
			score = h.foodAffinity("fish")
		}
		sum += w * score
		total += w
	}
	if total <= 0 {
		return 1
	}
	return sum / total
}
