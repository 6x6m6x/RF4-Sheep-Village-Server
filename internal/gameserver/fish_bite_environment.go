package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type fishSpotEnvironment struct {
	Known     bool
	DepthM    float64
	DistanceM float64
	Current   float64
	Structure float64
	Substrate string
}

type fishWaterConditions struct {
	Season       int
	SurfaceTempC float64
	WaterTempC   float64
	Clarity      float64
	Light        float64
	Turbulence   float64
}

type lureAttributes struct {
	ItemID       string
	Name         string
	TypeID       int64
	Type         string
	Color        string
	ColorKnown   bool
	Reflectivity float64
	Glow         float64
	Vibration    float64
	Sound        float64
	SizeCM       float64
	SizeClass    int64
	WeightG      float64
	DiveDepth    float64
	SinkRate     float64
	Attraction   int64
}

// resolveRollLevelKey 把判鱼上下文的 loc 换成海图用的 level key。
//
// c.loc 是客户端场景名（loc12_157），不是 1/12、1/14 那种目标地图 key：
// travelLevelKey 只认 map_defs.json 里的 level_* key，场景名会被判无效并回退出生图，
// 海图区号随之定位不到，“海图”前置条件整体失效。场景名必须先用 loc_alias 解析，
// 与 cafe_orders、econ_market、fishing_weather_context 一致；解析不出来再回退。
func (s *Server) resolveRollLevelKey(ctx context.Context, loc string) string {
	if s != nil && s.DB != nil {
		loc = s.DB.ResolveLevelKey(ctx, loc)
	}
	if validLevelKey(loc) {
		return loc
	}
	return ""
}

func (s *Server) prepareFishRollRuntime(ctx context.Context, c *fishRollContext, statLoc string) {
	if c == nil {
		return
	}
	if c.distributionSeconds == 0 {
		c.distributionSeconds = s.distributionPeriodSeconds()
	}
	if c.runtime == nil {
		c.runtime = &fishRollRuntime{}
	}
	if c.query != nil && c.query.regional {
		// A regional estimate deliberately excludes point-specific depth,
		// substrate, structure and current. Production rolls keep them all.
		c.spotEnv = fishSpotEnvironment{}
	} else if !c.spotEnv.Known {
		c.spotEnv = fishSpotEnvironmentFor(c)
	}
	if !c.runtime.levelChecked {
		c.runtime.levelChecked = true
		levelKey := s.resolveRollLevelKey(ctx, c.loc)
		c.runtime.levelKey = levelKey
		c.runtime.chartKnown = sonarChartLevel(levelKey)
		if c.runtime.chartKnown && c.hasPos && !c.playerPosOnly {
			c.runtime.guideKnown = true
			c.runtime.guideSpot = seaGuideSpotForPoint(c.x, c.z)
			c.runtime.zone, c.runtime.zoneKnown = sonarZoneForPoint(levelKey, c.x, c.z)
			if c.runtime.zoneKnown {
				c.runtime.sonarSystemID = fmt.Sprintf("loc12_%02d", c.runtime.zone)
			}
		}
	}
	c.measuredWaterDepthM = 0
	if floatRigTypes[c.rigType] {
		// 只有饵的具体落点能查水深；区域估算和人物站位没有这项信息。
		if c.hasPos && !c.playerPosOnly && (c.query == nil || !c.query.regional) {
			c.measuredWaterDepthM, _ = localCastWaterDepthM(c.runtime.levelKey, c.x, c.z)
		}
		c.spotEnv.DepthM = c.measuredWaterDepthM
	}
	if c.audit != nil {
		*c.audit = fishRollAudit{statLoc: statLoc, runtime: c.runtime}
	}
	if c.runtime.spotPref == nil {
		c.runtime.spotPref, c.runtime.spotData = s.cachedFishSpotPreference(ctx, statLoc, c)
	}
	// 拟饵属性必须跟当前这组饵对应：rollFishForRig 会逐钩换 c.baits，
	// 只按 lureKnown 算一次会让后续钩位继续沿用第一钩的拟饵。
	// 饵集合没变就复用结果（runtime 是整杆共享的），变了一次重算。
	if c.rigType != 0 {
		baitsKey := strings.Join(c.baits, "\x00")
		if !c.runtime.lureKnown || c.runtime.lureBaitsKey != baitsKey {
			// 多拟饵取最深（与 lureCoreForGear 种子同源，评审 P3-1），
			// 避免"种子用最深、fallback 用第一枚"的两套口径。彩珠/发光管
			// （lureType 17）是吸引成分，不参与判鱼，也不得抢主导拟饵。
			var lure lureAttributes
			lureKnown := false
			for _, id := range c.baits {
				item, ok := s.cachedLureAttributes(ctx, *c, id)
				if !ok || item.TypeID == lureTypeAttraction {
					continue
				}
				if !lureKnown || item.DiveDepth > lure.DiveDepth {
					lure, lureKnown = item, true
				}
			}
			c.runtime.lure, c.runtime.lureKnown = lure, lureKnown
			c.runtime.lureBaitsKey = baitsKey
		}
	}
}

func fishSpotEnvironmentFor(c *fishRollContext) fishSpotEnvironment {
	if c == nil {
		return fishSpotEnvironment{}
	}
	key := fmt.Sprintf("%s/%d/%.2f/%.2f", c.loc, c.spot, c.x, c.z)
	h := fishVariation(key)
	substrates := []string{"mud", "sand", "gravel", "rock", "weed"}
	substrate := substrates[int(hashFloat(key+"/substrate")*float64(len(substrates)))%len(substrates)]
	depth := 1.5 + h*18
	distance := 4 + fishVariation(key+"/distance")*70
	if (c.rigType >= 50 && c.rigType <= 60) || strings.Contains(strings.ToLower(c.loc), "sea") {
		depth = 18 + h*210
		distance *= 4
	}
	return fishSpotEnvironment{
		Known: true, DepthM: roundTo(depth, 2), DistanceM: roundTo(distance, 1),
		Current:   roundTo(.12+fishVariation(key+"/current")*.78, 3),
		Structure: roundTo(.15+fishVariation(key+"/structure")*.8, 3),
		Substrate: substrate,
	}
}

func hashFloat(s string) float64 {
	return float64(fnvHash(s)%10000) / 10000
}

func fnvHash(s string) uint64 {
	var h uint64 = 1469598103934665603
	for _, b := range []byte(s) {
		h ^= uint64(b)
		h *= 1099511628211
	}
	return h
}

// loadFishSpotPreference 按已定位的挪威海攻略钓点读取渔获观测。
// 缺少图上标深的定位证据或只有内陆网格文本（如 "67:57"）时保持中性。
// cachedFishSpotPreference 按 (地点, 声呐区号) 复用钓点观测。key 取
// c.runtime.guideSpot（由落点坐标算出），同一标注区多落点共享一次 DB 查询；
// c.cache 为 nil 时退化为直查，保持旧行为。
func (s *Server) cachedFishSpotPreference(ctx context.Context, statLoc string, c *fishRollContext) (map[string]float64, bool) {
	cache := rollCache(*c)
	if cache == nil || c.runtime == nil {
		return s.loadFishSpotPreference(ctx, statLoc, c)
	}
	key := spotPrefCacheKey{loc: statLoc, spot: c.runtime.guideSpot}
	cache.mu.Lock()
	if v, ok := cache.spotPrefs[key]; ok {
		cache.mu.Unlock()
		return v.pref, v.ok
	}
	cache.mu.Unlock()
	pref, ok := s.loadFishSpotPreference(ctx, statLoc, c)
	cache.mu.Lock()
	cache.spotPrefs[key] = cachedSpotPreference{pref: pref, ok: ok}
	cache.mu.Unlock()
	return pref, ok
}

func (s *Server) loadFishSpotPreference(ctx context.Context, statLoc string, c *fishRollContext) (map[string]float64, bool) {
	out := map[string]float64{}
	if s == nil || s.DB == nil || statLoc == "" || c == nil || c.runtime == nil ||
		!c.runtime.guideKnown || !isSeaGuideSpot(c.runtime.guideSpot) {
		return out, false
	}
	rows, err := s.DB.SQL.QueryContext(ctx,
		`SELECT fish_key,catches FROM spot_fish WHERE loc=? AND spot=?`, statLoc, strconv.Itoa(c.runtime.guideSpot))
	if err != nil {
		return out, false
	}
	defer rows.Close()
	for rows.Next() {
		var fish string
		var catches int64
		if rows.Scan(&fish, &catches) != nil || catches <= 0 {
			continue
		}
		out[fish] += math.Sqrt(float64(catches))
	}
	return out, len(out) > 0
}

// applyFishSpotBias 只在静态库对该地点存在钓点观测时启用。匹配到当前钓点的
// 鱼种保留观测加权；其余鱼种仍留少量杂口，避免把攻略点位变成绝对黑名单。
func applyFishSpotBias(keys []string, weights []float64, pref map[string]float64, hasData bool) {
	if len(keys) != len(weights) || !hasData {
		return
	}
	for i, key := range keys {
		if value := pref[key]; value > 0 {
			weights[i] *= clampFloat(1+math.Log1p(value)*.16, 1, 1.75)
		} else {
			weights[i] *= .35
		}
	}
}

func (s *Server) loadLureAttributes(ctx context.Context, id string) (lureAttributes, bool) {
	if s == nil || s.DB == nil || strings.TrimSpace(id) == "" {
		return lureAttributes{}, false
	}
	var name, raw string
	var category int64
	err := s.DB.SQL.QueryRowContext(ctx, `
		SELECT COALESCE(c.name_zh,''),d.category,COALESCE(d.attrs_json,'{}')
		FROM item_def d LEFT JOIN item_catalog c ON c.item_id=d.item_id
		WHERE d.item_id=?`, id).Scan(&name, &category, &raw)
	if err != nil || category != catLure {
		return lureAttributes{}, false
	}
	var attrs map[string]any
	_ = json.Unmarshal([]byte(raw), &attrs)
	typeID := int64(0)
	if rawType, ok := attrs["mbemakijdeh"].(float64); ok {
		typeID = int64(rawType)
	}
	lower := strings.ToLower(id + " " + name)
	color, colorKnown := lureColorFamily(lower)
	lure := lureAttributes{
		ItemID: id, Name: name, TypeID: typeID, Type: lureTypeName(typeID),
		Color: color, ColorKnown: colorKnown,
		SizeCM:     lureSizeFromName(lower, typeID),
		SizeClass:  lureIntAttr(attrs, "gkfbafmbpam"),
		Attraction: lureIntAttr(attrs, "boebkpoodje"),
	}
	if size := lureFloatAttr(attrs, "hkgndoipdlc"); size > 0 {
		lure.SizeCM = clampFloat(size, 2, 45)
	}
	if weight := lureFloatAttr(attrs, "dhlkahnodoo"); weight > 0 {
		lure.WeightG = clampFloat(weight, .5, 1200)
	}
	// 每型号设计潜深优先于类型表，见 lureDesignDiveLayer。
	if layer, known := lureDesignDiveLayer(attrs); known {
		lure.DiveDepth = layer
	}
	// 类型表只提供族均值（DiveDepth）与反射/振动基线。DiveDepth 仅在
	// 没有每型号证据时才写入，避免族均值盖掉上一步的精确值。
	typeDive, typeReflect, typeVibration := lureTypeBaseline(lure.TypeID)
	lure.Reflectivity, lure.Vibration = typeReflect, typeVibration
	if lure.DiveDepth <= 0 && typeDive > 0 {
		lure.DiveDepth = typeDive
	}
	switch lure.Color {
	case "silver":
		lure.Reflectivity = math.Max(lure.Reflectivity, .9)
	case "gold":
		lure.Color, lure.Reflectivity = "gold", math.Max(lure.Reflectivity, .82)
	}
	if strings.Contains(lower, "flu") || strings.Contains(lower, "glow") || strings.Contains(lower, "fire") || strings.Contains(lower, "uv") {
		lure.Glow = .9
	}
	if strings.Contains(lower, "rattl") || strings.Contains(lower, "popper") || strings.Contains(lower, "vibra") {
		lure.Sound = math.Max(lure.Sound, 3)
		lure.Vibration = math.Max(lure.Vibration, .8)
	}
	switch lure.Attraction {
	case 3:
		lure.Sound = math.Max(lure.Sound, 3)
	case 4:
		lure.Glow = math.Max(lure.Glow, .9)
	}
	if lure.WeightG <= 0 {
		lure.WeightG = lureWeightFromName(lower, lure.SizeCM, lure.TypeID)
	}
	if lure.SinkRate <= 0 {
		lure.SinkRate = lureSinkRate(lure.TypeID)
	}
	return lure, true
}

// lureTypeAttraction 彩珠/发光管等吸引成分的拟饵类型（item_def.mbemakijdeh=17）。
// 它们只作装饰，不参与判鱼，也不得参与 pace 复合分的动作权重。
const lureTypeAttraction int64 = 17

// lureDesignDiveAttr 是拟饵定义里的额定下潜深度（米，float32 位型）。
// 静态库只对鱼形硬饵（mbemakijdeh=4）填该字段：853 条定义中 799 条为正数、
// 54 条空壳为 0；同型号全色一致，且与型号名里的 "-<米数>"（Raptor 60-8=8、
// Invader 35-1=1）一致。其它拟饵类型的该字段恒为 0。
const lureDesignDiveAttr = "iheafmcepej"

// lureLayerFullScaleM 是路亚水层的名义满刻度：DiveDepth 0..1 对应 0..5m。
// 它与区域记录/逐点生产权重共用同一刻度（见 specs/changes/fish-water-layer-v4
// 的 PR-3 第 4 条），因此不能按落点实测水深归一——那会让同一枚饵在不同图上
// 换算出不同水层，区域估算与逐点判鱼对不上。
const lureLayerFullScaleM = 5.0

// lureDesignDiveLayer 把拟饵定义里的额定下潜米数换算成 0..1 名义水层。
// 只有能确认为正数米制值时返回 known=true；0/缺失返回 false 由调用方回退
// 类型族均值——静态库里 54 条空壳定义（hm_shad_*）的该字段是 0，那是
// "没有数据"而不是"设计在水面"。
func lureDesignDiveLayer(attrs map[string]any) (float64, bool) {
	designM := lureFloatAttr(attrs, lureDesignDiveAttr)
	if !(designM > 0) || math.IsNaN(designM) || math.IsInf(designM, 0) {
		return 0, false
	}
	return normalizeWaterLayer(designM / lureLayerFullScaleM), true
}

// lureTypeBaseline 返回拟饵类型族的代表泳层（已归一到 0..1 名义刻度）、
// 反射率与振动基线。族均值只作无型号证据时的兜底。
func lureTypeBaseline(typeID int64) (dive, reflectivity, vibration float64) {
	switch typeID {
	case 1:
		return .34, .92, .72
	case 2:
		return .48, .88, .58
	case 3, 8, 9, 13, 14, 15, 16:
		return .56, .38, .42
	case 4:
		return .62, .68, .66
	case 5, 10:
		return .10, .55, .72
	case 6:
		return .76, .86, .54
	case 7:
		return .44, .62, .58
	case 11:
		return .18, .25, .18
	case 12, 18, 19, 20:
		return .72, .72, .76
	case 17:
		return .78, .35, .20
	}
	return 0, 0, 0
}

// cachedLureAttributes 在一次查鱼/判鱼会话内复用拟饵属性。c.cache 为 nil 时
// 退化为直查（与旧行为一致），保证单测里直接调用 loadLureAttributes 不受影响。
func (s *Server) cachedLureAttributes(ctx context.Context, c fishRollContext, id string) (lureAttributes, bool) {
	cache := rollCache(c)
	if cache == nil {
		return s.loadLureAttributes(ctx, id)
	}
	cache.mu.Lock()
	if v, ok := cache.lureAttrs[id]; ok {
		cache.mu.Unlock()
		return v.attr, v.ok
	}
	cache.mu.Unlock()
	attr, ok := s.loadLureAttributes(ctx, id)
	cache.mu.Lock()
	cache.lureAttrs[id] = cachedLureAttribute{attr: attr, ok: ok}
	cache.mu.Unlock()
	return attr, ok
}

// lureCoreForGear 取竿上当前装配拟饵的名义泳层（DiveDepth）与类型名。
// 多拟饵/多钩钓组取最深：钓组运行水层由最深拟饵决定（评审 P2-3），类型名取
// 同一枚最深拟饵——pace 复合分的动作权重按主导拟饵计；单拟饵不变；无拟饵
// 装配或无证据返回 0/""。抛竿时种子进 FishState.LureDive/LureType，供 14/7
// 运动推导钳制、判鱼 fallback 与 pace 复合档位使用，高频路径不再回查 DB。
func (s *Server) lureCoreForGear(ctx context.Context, gearGUID string) (float64, string) {
	if s == nil || s.DB == nil || gearGUID == "" {
		return 0, ""
	}
	return s.lureCoreForBaits(ctx, s.currentBaits(ctx, gearGUID))
}

// lureCoreForBaits 一组饵里的最深真实拟饵。吸引成分（lureType 17）不参与
// 判鱼，也不得抢主导拟饵：海图多钩钓组的 color_bead DiveDepth 0.78 比铁板
// 0.76 更深，曾把 LureType 判成 "bead"，动作权重表查不到而全部回退中性。
func (s *Server) lureCoreForBaits(ctx context.Context, baits []string) (float64, string) {
	deepest := 0.0
	typeName := ""
	for _, bait := range baits {
		lure, ok := s.loadLureAttributes(ctx, bait)
		if !ok || lure.TypeID == lureTypeAttraction {
			continue
		}
		if lure.DiveDepth > deepest || typeName == "" {
			deepest = lure.DiveDepth
			typeName = lure.Type
		}
	}
	return deepest, typeName
}

// lureTypeForBaits 一组饵里的主导拟饵类型（最深真实拟饵，排除吸引成分）。
func (s *Server) lureTypeForBaits(ctx context.Context, baits []string) string {
	_, typeName := s.lureCoreForBaits(ctx, baits)
	return typeName
}

func lureIntAttr(attrs map[string]any, key string) int64 {
	if value, ok := attrs[key].(float64); ok && value >= 0 {
		return int64(value)
	}
	return 0
}

func lureFloatAttr(attrs map[string]any, key string) float64 {
	value, ok := attrs[key].(float64)
	if !ok {
		return 0
	}
	if decoded, valid := decodeU32F32(value); valid {
		return decoded
	}
	return value
}

func lureSizeFromName(s string, typeID int64) float64 {
	size := firstPositiveNumber(s)
	if size <= 0 {
		switch typeID {
		case 5, 7, 10, 17:
			size = 7
		case 6:
			size = 16
		case 16:
			size = 14
		default:
			size = 9
		}
	}
	return clampFloat(size, 2, 45)
}

func lureWeightFromName(s string, sizeCM float64, typeID int64) float64 {
	if oz := ouncesInString(s); oz > 0 {
		return clampFloat(oz*28.3495, .5, 1200)
	}
	base := map[int64]float64{
		1: 10, 2: 12, 3: 5, 4: 10, 5: 8, 6: 120, 7: 18, 8: 7,
		9: 6, 10: 10, 11: 1, 12: 20, 13: 15, 14: 30, 15: 15,
		16: 6, 17: 1, 18: 40, 19: 20, 20: 14,
	}[typeID]
	if base <= 0 {
		base = 10
	}
	return clampFloat(base*math.Pow(math.Max(1, sizeCM)/10, 1.35), .5, 1200)
}

func lureSinkRate(typeID int64) float64 {
	switch typeID {
	case 5, 10:
		return .02
	case 7, 17:
		return .12
	case 9:
		return .18
	case 8, 13, 15, 16:
		return .22
	case 2, 3, 4, 12, 18, 19, 20:
		return .35
	case 6, 14:
		return .72
	default:
		return .2
	}
}

func firstPositiveNumber(s string) float64 {
	start := -1
	for i, r := range s {
		if r >= '0' && r <= '9' {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			value, err := strconv.ParseFloat(s[start:i], 64)
			if err == nil && value > 0 {
				return value
			}
			start = -1
		}
	}
	if start >= 0 {
		value, _ := strconv.ParseFloat(s[start:], 64)
		return value
	}
	return 0
}

func ouncesInString(s string) float64 {
	idx := strings.Index(s, " oz")
	if idx <= 0 {
		return 0
	}
	left := strings.TrimSpace(s[:idx])
	start := len(left)
	for start > 0 {
		c := left[start-1]
		if (c >= '0' && c <= '9') || c == '.' || c == '/' {
			start--
			continue
		}
		break
	}
	raw := left[start:]
	if strings.Contains(raw, "/") {
		num, den, ok := strings.Cut(raw, "/")
		if !ok {
			return 0
		}
		n, errN := strconv.ParseFloat(num, 64)
		d, errD := strconv.ParseFloat(den, 64)
		if errN == nil && errD == nil && d > 0 {
			return n / d
		}
		return 0
	}
	value, _ := strconv.ParseFloat(raw, 64)
	return value
}

func lureTypeName(typeID int64) string {
	switch typeID {
	case 1:
		return "spinner"
	case 2:
		return "spoon"
	case 3:
		return "foam"
	case 4:
		return "crank"
	case 5:
		return "popper"
	case 6:
		return "pilker"
	case 7:
		return "jerkbait"
	case 8:
		return "tube"
	case 9:
		return "stickbait"
	case 10:
		return "surface"
	case 11:
		return "fly"
	case 12:
		return "monojig"
	case 13:
		return "soft_eel"
	case 14:
		return "octopus"
	case 15:
		return "shrimp"
	case 16:
		return "worm"
	case 17:
		return "bead"
	case 18:
		return "jig_head"
	case 19:
		return "jig"
	case 20:
		return "spinnerbait"
	default:
		return "unknown"
	}
}

func lureColorFamily(s string) (string, bool) {
	tokens := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	has := func(values ...string) bool {
		for _, token := range tokens {
			for _, value := range values {
				if token == value {
					return true
				}
			}
		}
		return false
	}
	switch {
	case has("black", "blk", "dark", "night"):
		return "dark", true
	case has("silver", "sil", "chrome"):
		return "silver", true
	case has("pe", "pi", "wht", "white", "nat", "natural", "cop"):
		return "natural", true
	case has("gold", "yellow", "yel", "brown"):
		return "gold", true
	case has("orange", "orn"):
		return "orange", true
	case has("red", "ros", "pink", "fire", "flu", "chart"):
		return "bright", true
	case has("blue", "blu"):
		return "blue", true
	case has("green", "grn"):
		return "green", true
	case has("purple", "violet"):
		return "silver", true
	default:
		return "", false
	}
}

func fishSeasonAt(nowUnix int64) int {
	day, _ := worldDayAndHour(nowUnix)
	day %= 365
	monthLengths := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	month := 0
	for month < len(monthLengths) && day >= int64(monthLengths[month]) {
		day -= int64(monthLengths[month])
		month++
	}
	switch month {
	case 11, 0, 1:
		return 3 // 冬
	case 2, 3, 4:
		return 0 // 春
	case 5, 6, 7:
		return 1 // 夏
	default:
		return 2 // 秋
	}
}

func fishWaterConditionsFor(profile fishEcologyProfile, c fishRollContext) fishWaterConditions {
	_, hour := worldDayAndHour(c.now.Unix())
	season := fishSeasonAt(c.now.Unix())
	seasonalAir := []float64{10, 23, 13, 1}[season]
	seasonalDeep := []float64{9, 14, 11, 4}[season]
	air := c.weather.airTemp
	if !c.weather.known || !finiteWeatherValue(air) {
		air = seasonalAir
	}
	daylight := clampFloat((1+math.Cos((float64(hour)-12)*math.Pi/12))/2, 0, 1)
	layer := .45
	switch {
	case marineRigType(c.rigType) && c.marineLayerKnown:
		layer = normalizeWaterLayer(c.marineLayer)
	case bottomRigTypes[c.rigType]:
		layer = .93
	case rigTypeLureFamily[c.rigType]:
		layer = effectiveLureLayer(c)
	case c.depthCM > 0:
		// 光照和水温按实际浸入深度计算；25 厘米水深处的底饵仍属于浅水环境。
		depthM := float64(c.depthCM) / 100
		if c.measuredWaterDepthM > 0 {
			depthM = math.Min(depthM, c.measuredWaterDepthM)
		}
		layer = normalizeWaterLayer(depthM / 5)
	}
	thermalResponse := .36 + .16*clampFloat(profile.Activity, .5, 1.5)
	surface := seasonalAir + (air-seasonalAir)*thermalResponse + daylight*1.2
	if c.weather.known {
		if finiteWeatherValue(c.weather.previousAirTemp) {
			surface += (air - c.weather.previousAirTemp) * .18
		}
		surface -= math.Min(.8, c.weather.wind*.035)
	}
	deep := seasonalDeep + (surface-seasonalDeep)*.22
	waterTemp := surface*(1-layer) + deep*layer
	cloud := weatherCloudiness(c.weather.kind)
	rain := weatherRainFactor(c.weather.kind)
	clarity := clampFloat(.92-cloud*.28-rain*.34-c.weather.fog*.25, .22, 1)
	light := daylight * (1 - cloud*.55) * math.Exp(-layer*(1.7-clarity*.7))
	turbulence := clampFloat(c.weather.wind/12+rain*.35+c.spotEnv.Current*.45, 0, 1)
	return fishWaterConditions{
		Season: season, SurfaceTempC: roundTo(surface, 2), WaterTempC: roundTo(waterTemp, 2),
		Clarity: roundTo(clarity, 3), Light: roundTo(clampFloat(light, .02, 1), 3),
		Turbulence: roundTo(turbulence, 3),
	}
}

func weatherCloudiness(kind int) float64 {
	switch kind {
	case fishingWeatherClear:
		return 0
	case fishingWeatherFewClouds:
		return .18
	case fishingWeatherCloudy, fishingWeatherRain:
		return .55
	case fishingWeatherHeavyRain, fishingWeatherThunderstorm:
		return .82
	default:
		return .4
	}
}

func weatherRainFactor(kind int) float64 {
	switch kind {
	case fishingWeatherRain:
		return .35
	case fishingWeatherHeavyRain:
		return .78
	case fishingWeatherThunderstorm:
		return 1
	default:
		return 0
	}
}

func fishSeasonWeight(profile fishEcologyProfile, season int) float64 {
	if profile.SeasonMask&(1<<uint(season)) == 0 {
		return .55
	}
	return 1
}

func fishWeatherKindWeight(profile fishEcologyProfile, kind int) float64 {
	name := ""
	switch kind {
	case fishingWeatherClear:
		name = "clear"
	case fishingWeatherFewClouds:
		name = "few_clouds"
	case fishingWeatherCloudy:
		name = "cloudy"
	case fishingWeatherRain:
		name = "rain"
	case fishingWeatherHeavyRain:
		name = "heavy_rain"
	case fishingWeatherThunderstorm:
		name = "thunderstorm"
	default:
		return 1
	}
	if weight, ok := fishEcologyJSONMap(profile.WeatherJSON)[name]; ok {
		return clampFloat(weight, .4, 1.5)
	}
	return 1
}

func fishWeatherExtraWeight(profile fishEcologyProfile, weather fishingWeather) float64 {
	if !weather.known {
		return 1
	}
	weights := fishEcologyJSONMap(profile.WeatherJSON)
	factor := 1.0
	if finiteWeatherValue(weather.wind) && weather.wind > 0 {
		if weight := weights["wind"]; weight > 0 {
			factor *= 1 + (clampFloat(weight, .4, 1.5)-1)*clampFloat(weather.wind/10, 0, 1)
		}
	}
	if finiteWeatherValue(weather.fog) && weather.fog > 0 {
		if weight := weights["fog"]; weight > 0 {
			factor *= 1 + (clampFloat(weight, .4, 1.5)-1)*clampFloat(weather.fog, 0, 1)
		}
	}
	return clampFloat(factor, .55, 1.35)
}

func fishSpotBiteWeight(profile fishEcologyProfile, spot fishSpotEnvironment) float64 {
	if !spot.Known {
		return 1
	}
	substrate := fishEcologyJSONMap(profile.SubstrateJSON)[spot.Substrate]
	if substrate <= 0 {
		substrate = .75
	}
	current := 1 - math.Abs(profile.CurrentPref-spot.Current)*.32
	structure := 1 + (profile.Aggression-1)*spot.Structure*.18
	distance := 1 + (profile.Aggression-.95)*math.Log1p(spot.DistanceM)*.035
	depth := 1 + math.Min(.2, spot.DepthM/220)*profile.LayerPref
	return clampFloat(substrate*current*structure*distance*depth, .30, 1.60)
}

func fishMotionConditionWeight(profile fishEcologyProfile, c fishRollContext, water fishWaterConditions) float64 {
	factor := 1.0
	current := clampFloat(water.Turbulence, 0, 1)
	switch c.lureAction {
	case "marine_jig":
		factor *= 1 + (profile.CurrentPref-.5)*clampFloat(current-.35, 0, 1)*.25
		if c.rigType >= 50 && c.rigType <= 60 {
			factor *= 1.08
		}
	case "jig":
		factor *= 1 + (profile.CurrentPref-.5)*clampFloat(current-.35, 0, 1)*.18
	case "drift":
		if current > .5 {
			factor *= 1 + (profile.CurrentPref-.5)*.22
		} else if current < .2 && profile.CurrentPref > .5 {
			factor *= .90
		}
	case "trolling":
		if c.lureSpeed > 0 {
			factor *= 1 + math.Min(.12, float64(c.lureSpeed)*.008)
		}
		factor *= 1 + (profile.Activity-1)*.15
	}
	return clampFloat(factor, .70, 1.45)
}

func (s *Server) fishLureWeight(profile fishEcologyProfile, c fishRollContext, water fishWaterConditions) float64 {
	if c.runtime == nil || !c.runtime.lureKnown {
		return 1
	}
	lure := c.runtime.lure
	actionBonus := lureActionTypeWeight(lure.Type, c.lureAction)
	// 两侧必须同坐标系：targetLayer 是 0..1 名义刻度（5m 满刻度），
	// DiveDepth 已由 loadLureAttributes 归一化到同一刻度。曾经按落点
	// spotEnv.DepthM 再归一一次，但路亚族的 spotEnv.DepthM 是
	// fishSpotEnvironmentFor 的哈希模拟值（1.5~19.5m），拿它当除数等于
	// 用随机水深换算同一枚饵的泳层——基准错位（评审 P2-1）。
	diveDepth := normalizeWaterLayer(lure.DiveDepth)
	targetLayer := effectiveLureLayer(c)
	if c.marineLayerKnown {
		// 海钓有自己的水层状态机，DiveDepth 不再作海钓起点。
		targetLayer = normalizeWaterLayer(c.marineLayer)
	}
	// 淡水路亚直接用 effectiveLureLayer：14/7 的 f1/f10 实测相对水层
	// （0=水面、1=贴底）优先，无证据时退运动位/名义泳层，再退中层 .5。
	// LureLayer 与 DiveDepth 同为 0~1 相对水层比例——"5m 满刻度"只是这个
	// 比例的刻度约定（比例 1.0 对应 5m），不是可跨水域直接比较的米数。
	// 因此两者同量纲，可直接比。
	//
	// 不用 c.depthCM/500 覆盖：路亚路径 c.depthCM 恒 >0（最小 250cm），
	// 无条件覆盖会让 effectiveLureLayer 在判鱼权重里形同虚设，本 PR 的
	// 14/7 实测证据被作废；且真实绝对深度/500 在深水（如 215m）恒钳到
	// 1.0，失去水层分辨力。绝对饵深只用于资格判定/鱼获尺寸，不参与水层比。
	depthDistance := math.Abs(targetLayer - diveDepth)
	depthMatch := .72 + .28*math.Exp(-depthDistance*depthDistance*6)
	colorWeight := 1.0
	if lure.ColorKnown {
		colorWeight = fishEcologyJSONMap(profile.ColorJSON)[lure.Color]
		if colorWeight <= 0 {
			colorWeight = 1
		}
	} else if fallback := lureTypeDefaultColor(lure.Type); fallback != "" {
		// 官方饵名只有 5.6% 带颜色词（Spiker #2 018、Brilliance Colorado
		// 002 这类都没有），按名字识别颜色对绝大多数饵失效。此时用饵型的
		// 典型色系兜底，比一律按中性 1.0 更能区分「这款鱼认不认这种饵」。
		if w := fishEcologyJSONMap(profile.ColorJSON)[fallback]; w > 0 {
			colorWeight = .75 + .25*w
		}
	}
	reflect := 1 + (lure.Reflectivity-.5)*(water.Light-.45)*.45
	if water.Clarity < .5 && lure.Color == "dark" {
		reflect += .10
	}
	glow := 1 + lure.Glow*(1-water.Light)*.18
	vibration := 1 + (lure.Vibration-.45)*water.Turbulence*.20
	sound := 1 + math.Log1p(lure.Sound)*(water.Clarity-.45)*.06
	sizeClass := math.Max(1, float64(lure.SizeClass))
	size := 1 + math.Log1p(math.Max(1, lure.WeightG))*(profile.Aggression-1)*.035
	size *= 1 + (sizeClass-2.5)*.025
	return clampFloat(actionBonus*depthMatch*colorWeight*reflect*glow*vibration*sound*size, .28, 1.75)
}

// lureTypeDefaultColor 返回该型拟饵最常见的色系，用于饵名里没有颜色词时兜底。
// 依据是各型饵的官方产品构成：spinner/spoon 以金银色金属片为主，软饵与
// 虫型以自然色为主，表层饵（popper/surface）靠高对比度，深水铁板靠反光。
func lureTypeDefaultColor(typeName string) string {
	switch typeName {
	case "spinner", "spoon", "spinnerbait", "pilker":
		return "silver"
	case "foam", "tube", "soft_eel", "octopus", "shrimp", "worm", "jig_head":
		return "natural"
	case "crank", "jerkbait", "stickbait", "monojig", "jig":
		return "gold"
	case "popper", "surface":
		return "bright"
	case "fly":
		return "dark"
	default:
		return ""
	}
}

func lureActionTypeWeight(typeName, action string) float64 {
	if action == "" {
		return 1
	}
	weights := map[string]map[string]float64{
		"spinner":     {"steady": 1.20, "speed_up": 1.12, "bottom_layer_move": 1.08, "twitch": .92},
		"spoon":       {"steady": 1.20, "speed_up": 1.10, "trolling": 1.14, "jerk": 1.04},
		"foam":        {"jig": 1.12, "twitch": 1.10, "bottom_motionless": 1.05, "bottom_move": 1.08},
		"crank":       {"steady": 1.16, "trolling": 1.18, "stop_go": 1.08, "jerk": 1.04},
		"popper":      {"walk_dog": 1.28, "surface_motionless": 1.24, "twitch": 1.14, "splash": 1.15},
		"pilker":      {"marine_jig": 1.34, "vertical_dive": 1.18, "vertical_ascend": 1.14, "bottom_layer_move": 1.10},
		"jerkbait":    {"jerk": 1.34, "hard_twitch": 1.30, "twitch": 1.20, "stop_go": 1.14},
		"tube":        {"jig": 1.18, "bottom_motionless": 1.10, "bottom_move": 1.12, "vertical_dive": 1.08},
		"stickbait":   {"walk_dog": 1.24, "twitch": 1.16, "jerk": 1.12, "stop_go": 1.10},
		"surface":     {"walk_dog": 1.22, "surface_motionless": 1.22, "splash": 1.16},
		"fly":         {"drift": 1.18, "vertical_dive": 1.12, "steady": 1.06},
		"monojig":     {"jig": 1.26, "bottom_motionless": 1.15, "vertical_dive": 1.10},
		"soft_eel":    {"jig": 1.24, "bottom_move": 1.16, "vertical_dive": 1.12},
		"octopus":     {"steady": 1.12, "drift": 1.12, "bottom_motionless": 1.10},
		"shrimp":      {"jig": 1.12, "bottom_motionless": 1.10, "vertical_dive": 1.08},
		"worm":        {"jig": 1.08, "bottom_contact": 1.10, "bottom_move": 1.08},
		"jig_head":    {"jig": 1.24, "bottom_motionless": 1.12, "bottom_move": 1.14},
		"jig":         {"jig": 1.28, "hard_twitch": 1.12, "bottom_motionless": 1.10},
		"spinnerbait": {"steady": 1.18, "speed_up": 1.10, "bottom_layer_move": 1.12},
	}
	if value, ok := weights[typeName][action]; ok {
		return value
	}
	return 1
}

func fishSkillEnvironmentWeight(key string, c fishRollContext) float64 {
	bonus := c.skill
	factor := 1.0
	sp := strings.ToLower(key)
	switch {
	case containsAny(sp, "pike", "perch", "zander", "walleye", "bass", "asp", "piksha"):
		factor += bonus.PredatorBoost * .24
	case containsAny(sp, "salmon", "trout", "char", "taimen", "lenok", "omul", "muksun", "whitefish", "sig_", "vendace"):
		factor += bonus.SalmonidBoost * .22
	case bottomRigTypes[c.rigType]:
		factor += bonus.BottomBoost * .22
	}
	if c.rigType == 1 || c.rigType == 2 || c.rigType == 3 || c.rigType == 4 || c.rigType == 21 {
		factor += bonus.WormBoost * .12
	}
	if floatRigTypes[c.rigType] {
		factor += bonus.FloatBoost * .20
	}
	return clampFloat(factor, 1, 1.35)
}

func roundTo(v float64, places int) float64 {
	scale := math.Pow10(places)
	return math.Round(v*scale) / scale
}

func containsAny(s string, parts ...string) bool {
	for _, part := range parts {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}
