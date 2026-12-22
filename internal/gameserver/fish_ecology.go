package gameserver

import (
	"context"
	_ "embed"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	fishEcologyProfileVersion = 5
	fishDielCurveMin          = 0.08
)

//go:embed assets/fish_ecology_defs.json
var fishEcologyDefsJSON []byte

var (
	fishEcologyDefsOnce sync.Once
	fishEcologyDefs     map[string]fishEcologyProfile
)

// fishEcologyProfile 是鱼口系统使用的鱼种生态基线。水层使用 0=水面、1=水底
// 的归一化坐标，后续可叠加具体钓点水深，不把某条河的实际米数写死在鱼种上。
type fishEcologyProfile struct {
	FishKey       string  `json:"fish_key"`
	LayerMin      float64 `json:"layer_min"`
	LayerPref     float64 `json:"layer_pref"`
	LayerMax      float64 `json:"layer_max"`
	TempMinC      float64 `json:"temp_min_c"`
	TempPrefC     float64 `json:"temp_pref_c"`
	TempMaxC      float64 `json:"temp_max_c"`
	DielMask      int64   `json:"diel_mask"`
	DielCurve     string  `json:"diel_curve"`
	SeasonMask    int64   `json:"season_mask"`
	DietJSON      string  `json:"diet_json"`
	WeatherJSON   string  `json:"weather_json"`
	ActionJSON    string  `json:"action_json"`
	SubstrateJSON string  `json:"substrate_json"`
	ColorJSON     string  `json:"color_json"`
	CurrentPref   float64 `json:"current_pref"`
	Activity      float64 `json:"activity"`
	LightPref     float64 `json:"light_pref"`
	ClarityPref   float64 `json:"clarity_pref"`
	Aggression    float64 `json:"aggression"`
	RarityTier    int     `json:"rarity_tier"`
	// Rarity 是客户端/官方口径的真实稀有度（0=普通 1=稀有 2=超稀有），
	// 来自静态表 species_rarity；判鱼加成一律用它，不用合成出来的
	// rarity_tier（后者与真实标签有 193/253 条对不上）。
	Rarity         int    `json:"-"`
	Enabled        bool   `json:"enabled"`
	ProfileVersion int    `json:"profile_version"`
	Source         string `json:"-"`
}

func (s *Server) ensureFishEcology(ctx context.Context) (int, error) {
	if s == nil || s.DB == nil {
		return 0, nil
	}
	rows, err := s.DB.SQL.QueryContext(ctx, `SELECT fish_key FROM species_weight`)
	if err != nil {
		return 0, err
	}
	var keys []string
	for rows.Next() {
		var key string
		if rows.Scan(&key) == nil && strings.TrimSpace(key) != "" {
			keys = append(keys, key)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}
	now := float64(time.Now().Unix())
	inserted := 0
	for _, key := range keys {
		p := defaultFishEcology(key)
		res, ierr := s.DB.SQL.ExecContext(ctx, `
			INSERT INTO fish_ecology(
				fish_key, layer_min, layer_pref, layer_max,
				temp_min_c, temp_pref_c, temp_max_c, diel_mask, diel_curve,
				season_mask, diet_json, weather_json, action_json, substrate_json,
				color_json, current_pref, activity, light_pref, clarity_pref,
				aggression, rarity_tier, enabled, profile_version, source, updated_ts
			) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(fish_key) DO UPDATE SET
				layer_min=excluded.layer_min, layer_pref=excluded.layer_pref,
				layer_max=excluded.layer_max, temp_min_c=excluded.temp_min_c,
				temp_pref_c=excluded.temp_pref_c, temp_max_c=excluded.temp_max_c,
				diel_mask=excluded.diel_mask, diel_curve=excluded.diel_curve,
				season_mask=excluded.season_mask,
				diet_json=excluded.diet_json, weather_json=excluded.weather_json,
				action_json=excluded.action_json, substrate_json=excluded.substrate_json,
				color_json=excluded.color_json, current_pref=excluded.current_pref,
				activity=excluded.activity, light_pref=excluded.light_pref,
				clarity_pref=excluded.clarity_pref, aggression=excluded.aggression,
				rarity_tier=excluded.rarity_tier,
				profile_version=excluded.profile_version, source=excluded.source,
				updated_ts=excluded.updated_ts
			WHERE fish_ecology.profile_version < excluded.profile_version`,
			p.FishKey, p.LayerMin, p.LayerPref, p.LayerMax,
			p.TempMinC, p.TempPrefC, p.TempMaxC, p.DielMask, p.DielCurve,
			p.SeasonMask, p.DietJSON, p.WeatherJSON, p.ActionJSON, p.SubstrateJSON,
			p.ColorJSON, p.CurrentPref, p.Activity, p.LightPref, p.ClarityPref,
			p.Aggression, p.RarityTier, boolInt(p.Enabled), p.ProfileVersion, p.Source, now)
		if ierr != nil {
			return inserted, ierr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted++
		}
	}
	return inserted, nil
}

func (s *Server) reloadFishEcologyCache(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return nil
	}
	rows, err := s.DB.SQL.QueryContext(ctx, `
		SELECT e.fish_key, e.layer_min, e.layer_pref, e.layer_max,
		       e.temp_min_c, e.temp_pref_c, e.temp_max_c, e.diel_mask, e.diel_curve,
		       e.season_mask, e.diet_json, e.weather_json, e.action_json, e.substrate_json,
		       e.color_json, e.current_pref, e.activity, e.light_pref, e.clarity_pref,
		       e.aggression, e.rarity_tier, e.enabled, e.profile_version, e.source,
		       COALESCE(r.rarity, 0)
		FROM fish_ecology e LEFT JOIN species_rarity r ON r.fish_key = e.fish_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	cache := make(map[string]fishEcologyProfile, 252)
	for rows.Next() {
		var p fishEcologyProfile
		var enabled int
		if err := rows.Scan(
			&p.FishKey, &p.LayerMin, &p.LayerPref, &p.LayerMax,
			&p.TempMinC, &p.TempPrefC, &p.TempMaxC, &p.DielMask, &p.DielCurve,
			&p.SeasonMask, &p.DietJSON, &p.WeatherJSON, &p.ActionJSON, &p.SubstrateJSON,
			&p.ColorJSON, &p.CurrentPref, &p.Activity, &p.LightPref, &p.ClarityPref,
			&p.Aggression, &p.RarityTier, &enabled, &p.ProfileVersion, &p.Source,
			&p.Rarity,
		); err != nil {
			return err
		}
		p.Enabled = enabled != 0
		cache[p.FishKey] = p
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.fishEcologyMu.Lock()
	s.fishEcologyCache = cache
	s.fishEcologyCacheLoaded = true
	s.fishEcologyMu.Unlock()
	// 生态全量重载后，节奏通路的名册食性聚合必须同步作废，否则旧聚合
	// 活过 TTL（PR #531 审查 P2-4）。
	s.invalidatePaceDietCache()
	return nil
}

func (s *Server) invalidateFishEcologyCache() {
	if s == nil {
		return
	}
	s.fishEcologyMu.Lock()
	s.fishEcologyCache = nil
	s.fishEcologyCacheLoaded = false
	s.fishEcologyMu.Unlock()
	s.invalidatePaceDietCache()
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func defaultFishEcology(key string) fishEcologyProfile {
	fishEcologyDefsOnce.Do(func() {
		fishEcologyDefs = map[string]fishEcologyProfile{}
		var profiles []fishEcologyProfile
		if json.Unmarshal(fishEcologyDefsJSON, &profiles) != nil {
			return
		}
		for _, profile := range profiles {
			fishEcologyDefs[profile.FishKey] = profile
		}
	})
	if profile, ok := fishEcologyDefs[key]; ok {
		if profile.Source == "" {
			profile.Source = "local-sim:deterministic-v3"
		}
		return profile
	}
	return fishEcologyProfile{
		FishKey: key, LayerPref: .55, LayerMax: 1,
		TempMinC: 5, TempPrefC: 17, TempMaxC: 27, DielMask: 0b1111,
		SeasonMask: 0b1111, DietJSON: `{"worm":1,"plant":1,"fish":1}`,
		WeatherJSON: `{"clear":1,"cloudy":1,"rain":1}`,
		ActionJSON:  `{"steady":1,"sinking":1}`, SubstrateJSON: `{"sand":1,"mud":1}`,
		ColorJSON: `{"silver":1,"natural":1}`, CurrentPref: .5, Activity: 1,
		LightPref: .5, ClarityPref: .5, Aggression: 1, RarityTier: 1, Enabled: true,
		ProfileVersion: fishEcologyProfileVersion, Source: "local-sim:fallback",
	}
}

func (s *Server) fishEcology(ctx context.Context, key string) fishEcologyProfile {
	if s == nil || s.DB == nil {
		return defaultFishEcology(key)
	}
	s.fishEcologyMu.RLock()
	if s.fishEcologyCacheLoaded {
		profile, ok := s.fishEcologyCache[key]
		s.fishEcologyMu.RUnlock()
		if !ok {
			return defaultFishEcology(key)
		}
		return profile
	}
	s.fishEcologyMu.RUnlock()
	var p fishEcologyProfile
	var enabled, profileVersion int
	err := s.DB.SQL.QueryRowContext(ctx, `
		SELECT e.fish_key, e.layer_min, e.layer_pref, e.layer_max,
		       e.temp_min_c, e.temp_pref_c, e.temp_max_c, e.diel_mask, e.diel_curve,
		       e.season_mask, e.diet_json, e.weather_json, e.action_json, e.substrate_json,
		       e.color_json, e.current_pref, e.activity, e.light_pref, e.clarity_pref,
		       e.aggression, e.rarity_tier, e.enabled, e.profile_version, e.source,
		       COALESCE(r.rarity, 0)
		FROM fish_ecology e LEFT JOIN species_rarity r ON r.fish_key = e.fish_key
		WHERE e.fish_key=?`, key).Scan(
		&p.FishKey, &p.LayerMin, &p.LayerPref, &p.LayerMax,
		&p.TempMinC, &p.TempPrefC, &p.TempMaxC, &p.DielMask, &p.DielCurve,
		&p.SeasonMask, &p.DietJSON, &p.WeatherJSON, &p.ActionJSON, &p.SubstrateJSON,
		&p.ColorJSON, &p.CurrentPref, &p.Activity, &p.LightPref, &p.ClarityPref,
		&p.Aggression, &p.RarityTier, &enabled, &profileVersion, &p.Source, &p.Rarity)
	if err != nil {
		return defaultFishEcology(key)
	}
	p.Enabled = enabled != 0
	p.ProfileVersion = profileVersion
	return p
}

func normalizeWaterLayer(v float64) float64 {
	return math.Max(0, math.Min(1, v))
}

// effectiveLureLayer 返回判鱼用的路亚实时水层（评审 P3 统一口径）：
// 14/7 证据优先；无证据按 runtime 拟饵名义泳层兜底；再兜底中层 .5。
// 三处消费者（rigWaterLayer / effectiveBaitDepthCMLocked / fishLureWeight）
// 必须同口径，避免 LureLayer=0 的"未知"态被各处解释成不同泳层。
//
// P2-1 契约：0 唯一表示"无证据"（14/1 主动清零）；所有产出 LureLayer 的
// 证据路径（lureLayerFromDepth / lureLayerFromMotion / 表层哨兵）已钳到
// >= lureSurfaceLayer(0.01)，故下面的 >0 判断不会再误伤"证据态的水面层"。
func effectiveLureLayer(c fishRollContext) float64 {
	if c.lureLayer > 0 {
		return normalizeWaterLayer(c.lureLayer)
	}
	if c.runtime != nil && c.runtime.lureKnown && c.runtime.lure.DiveDepth > 0 {
		return normalizeWaterLayer(c.runtime.lure.DiveDepth)
	}
	return .5
}

// rigWaterLayer 返回饵从水面（0）到水底（1）的相对位置。浮钓需要有效饵深与落点水深。
func (s *Server) rigWaterLayer(c fishRollContext) (float64, bool) {
	if marineRigType(c.rigType) && c.marineLayerKnown {
		return normalizeWaterLayer(c.marineLayer), true
	}
	if floatRigTypes[c.rigType] {
		if c.depthCM <= 0 || !(c.measuredWaterDepthM > 0) || math.IsInf(c.measuredWaterDepthM, 1) {
			return 0, false
		}
		return normalizeWaterLayer(float64(c.depthCM) / 100 / c.measuredWaterDepthM), true
	}
	if bottomRigTypes[c.rigType] {
		return .93, true
	}
	if rigTypeLureFamily[c.rigType] {
		// 无运动证据时按饵的名义泳层兜底，而不是一律中层 .5——水面系饵
		// 刚入水还没上报动作时按 .5 判鱼会错过表层掠食鱼。
		return effectiveLureLayer(c), true
	}
	if c.depthCM > 0 {
		return normalizeWaterLayer(float64(c.depthCM) / 500), true
	}
	return .45, true
}

// fishLayerWeight 按当前钓法水层与鱼种范围计算软匹配权重。
// 底层杆对明显不属于底层水层的鱼保留极小杂口，而不是绝对删除。
func (s *Server) fishLayerWeight(ctx context.Context, key string, c fishRollContext) float64 {
	p := s.effectiveFishEcology(ctx, c, key)
	if !p.Enabled {
		return 0
	}
	return s.fishLayerWeightProfile(p, c)
}

// fishLayerWeightProfile 按当前钓法水层与鱼种区间计算软匹配权重：
// 区间（±0.08 容差）内保留 pref 高斯峰（精确命中偏好层 ≈1.0）与 0.75 地板，
// 区间外对称指数衰减（k=2），下限 0.02 保留杂口。旧版只罚"底钓打表层鱼"
// 与"路亚比鱼深"两个方向，水面饵打底层鱼只走高斯尾巴（v4 区间收窄后
// 仍有 ~0.27），是水面系上底鱼的根因之一；对称化后衰减与方向无关。
func (s *Server) fishLayerWeightProfile(p fishEcologyProfile, c fishRollContext) float64 {
	target, known := s.rigWaterLayer(c)
	if !known {
		return 1
	}
	half := math.Max(.08, (p.LayerMax-p.LayerMin)/2)
	edge := clampFloat(target, p.LayerMin-.08, p.LayerMax+.08)
	out := math.Abs(target-edge) / half
	weight := .75
	if out == 0 || floatRigTypes[c.rigType] {
		// 浮钓从最近边界的实际权重开始衰减。偏好靠近区间一端时也能平滑过渡。
		z := (edge - p.LayerPref) / half
		weight = math.Max(.75, .12+.88*math.Exp(-.5*z*z))
	}
	return math.Max(.02, weight*math.Exp(-2*out))
}

func (s *Server) fishBiteEnvironmentWeight(ctx context.Context, key string, c fishRollContext) float64 {
	if c.rigType == 0 && c.depthCM == 0 && c.lureLayer == 0 {
		return 1
	}
	if s.tunableF("fish_ecology_enabled", 0) != 1 {
		return 1
	}
	p := s.effectiveFishEcology(ctx, c, key)
	if !p.Enabled {
		return 0
	}
	type weightedFactor struct {
		value     float64
		tolerance float64
	}
	// 补丁：跳过水层因子时置中性 1，保留它在 factors[0] 的位置与后续
	// floor/exponent 分支（不改层级、不移动其它因子的 index）。
	layerValue := s.fishLayerWeightProfile(p, c)
	if s.skipLayerFactor() {
		layerValue = 1
	}
	factors := []weightedFactor{{
		value: layerValue, tolerance: c.skill.LayerAccuracy,
	}}
	_, hour := worldDayAndHour(c.now.Unix())
	factors = append(factors, weightedFactor{fishDielWeight(p, hour), c.skill.EcologyInterest})
	water := fishWaterConditionsFor(p, c)
	factors = append(factors,
		weightedFactor{fishSeasonWeight(p, water.Season), c.skill.WeatherAdaptation},
		weightedFactor{fishWeatherKindWeight(p, c.weather.kind), c.skill.WeatherAdaptation},
		weightedFactor{fishWeatherExtraWeight(p, c.weather), c.skill.WeatherAdaptation},
	)
	tolerance := math.Max(2.2, (p.TempMaxC-p.TempMinC)/2)
	z := (water.WaterTempC - p.TempPrefC) / tolerance
	factors = append(factors,
		weightedFactor{.35 + .65*math.Exp(-.5*z*z), c.skill.WeatherAdaptation},
		weightedFactor{1 - math.Abs(p.ClarityPref-water.Clarity)*.28, c.skill.EcologyInterest},
		weightedFactor{1 - math.Abs(p.LightPref-water.Light)*.18, c.skill.EcologyInterest},
		weightedFactor{fishSpotBiteWeight(p, c.spotEnv), c.skill.EcologyInterest},
	)
	if c.lureAction != "" {
		if weights := fishEcologyJSONMap(p.ActionJSON); len(weights) > 0 {
			if weight, ok := fishEcologyActionWeight(weights, c.lureAction); ok {
				factors = append(factors, weightedFactor{weight, c.skill.LureTolerance})
			}
		}
	}
	factors = append(factors,
		weightedFactor{fishMotionConditionWeight(p, c, water), c.skill.LureTolerance},
	)
	factors = append(factors,
		weightedFactor{1 + c.skill.RareFish*float64(p.Rarity)*.12, 0},
		weightedFactor{fishSkillEnvironmentWeight(key, c), 0},
	)
	factor := 1.0
	for i, raw := range factors {
		if raw.value <= 0 || math.IsNaN(raw.value) || math.IsInf(raw.value, 0) {
			continue
		}
		value := raw.value
		if value < 1 && raw.tolerance > 0 {
			value += (1 - value) * clampFloat(raw.tolerance, 0, .45)
		}
		floor, exponent := .25, .35
		if i == 0 {
			floor, exponent = .05, .60
		}
		factor *= math.Pow(clampFloat(value, floor, 2.0), exponent)
	}
	// 拟饵属性链单独成一层，指数 1.0：它回答的是「这款饵对这条鱼有多大
	// 吸引力」，混进上面的 .35 指数后 1.27 倍的饵差只剩 1.09 倍，等于换饵
	// 不换饵。这条链只在装配了拟饵时生效（无拟饵返回 1），不影响手竿。
	if lure := s.fishLureWeight(p, c, water); lure > 0 && !math.IsNaN(lure) {
		if lure < 1 && c.skill.LureTolerance > 0 {
			lure += (1 - lure) * clampFloat(c.skill.LureTolerance, 0, .45)
		}
		factor *= clampFloat(lure, .28, 1.75)
	}
	return clampFloat(factor, .08, 2.5)
}

// activityForDiel 将游戏小时映射到夜、晨、日、昏四段。
func fishActivityForHour(hour int64) float64 {
	hour = (hour%24 + 24) % 24
	switch {
	case hour >= 5 && hour < 9:
		return 1
	case hour >= 9 && hour < 16:
		return 2
	case hour >= 16 && hour < 20:
		return 3
	default:
		return 0
	}
}

// dielCurveWeights 解析四段权重（夜、晨、昼、昏）。为空表示该鱼只有旧版
// diel_mask 位图，调用方回退到位图判断。
func dielCurveWeights(raw string) []float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var w []float64
	if err := json.Unmarshal([]byte(raw), &w); err != nil || len(w) != 4 {
		return nil
	}
	for i := range w {
		w[i] = clampFloat(w[i], 0, 1)
	}
	return w
}

// fishDielWeight 返回当前时段对吃口的影响系数。有曲线时按窗口期加权：
// 峰值段 1.0、次优段按观测比例衰减、非活跃段最低 0.08（接近不出但不置零）。
func fishDielWeight(profile fishEcologyProfile, hour int64) float64 {
	bit := int(fishActivityForHour(hour))
	weight := 1.0
	if curve := dielCurveWeights(profile.DielCurve); curve != nil {
		weight = clampFloat(curve[bit], fishDielCurveMin, 1)
	} else if profile.DielMask&(1<<uint(bit)) == 0 {
		weight = .35
	}
	// 图鉴评为低活跃的那半天（白天或夜里）设硬上限：社区渔获时刻样本少时，
	// 夜行鱼的曲线会被平均抬高，白天仍能出鱼，与「低活跃＝基本不咬」冲突。
	if half := dielHalf(bit); half != "" && fishDielBlockedFor(profile.FishKey, half) {
		weight = math.Min(weight, fishDielBlockedCap)
	}
	// 少数夜行鱼种在图鉴里没有条目，但白天基本不咬，兜住整个白天段
	// （晨/昼/昏三段），不能只压 bit==2 那一段。
	if dielHalf(bit) == "day" && strictNocturnalFish[profile.FishKey] {
		weight = math.Min(weight, fishDielNocturnalDayCap)
	}
	return weight
}

// dielHalf 把时间段映射成半天：夜段（0）算 night，其余三段算 day。
func dielHalf(bit int) string {
	if bit == 0 {
		return "night"
	}
	if bit >= 1 && bit <= 3 {
		return "day"
	}
	return ""
}

// strictNocturnalFish 是白天基本不咬的夜行鱼种（与分布层的夜行名单不同：
// 梅花鲈这类「白天也出、夜里更多」的鱼不在此列）。
var strictNocturnalFish = map[string]bool{
	"eel": true, "burbot": true, "w_catfish": true, "w_catfish_a": true,
	"bullhead_syb": true, "ch_catfish": true, "fhcatfish": true,
}

// fishDielNocturnalDayCap 是夜行鱼昼段权重的硬上限。
const fishDielNocturnalDayCap = 0.05

// fishDielBlockedCap 是图鉴评为低活跃的那半天的权重上限（接近不咬）。
const fishDielBlockedCap = 0.05

func fishEcologyJSONMap(raw string) map[string]float64 {
	var m map[string]float64
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

// lureMotionStatusMask 覆盖客户端 Gmkegncajem 已知的 0..22 位动作状态。
// 0xD0000000/0xD1000000 的高位是钓组阶段，不属于拟饵动作。
const lureMotionStatusMask uint32 = 0x007FFFFF

// 客户端 4.0.25034 把钓组动作定义成 23 个状态：托管元数据里的动作枚举
// （fhiclnhgoge）取值 0x1..0x800000 共 23 个单位。resources.assets 偏移 0x12722da1
// 起内嵌 kRigAnimationType_* 本地化表，每条 16 个语言列、第 15 列是简体，23 个显示名
// 已全部提出：Hooking 鱼咬钩时抖竿、UniformMotion 收线、StopAndGo 搅动及静止、
// SpeedUp 加收线速度、Hanging 大动作扯动、BottomTouch 接触底部、Twitch 搐动、Splash
// 激溅、StreamMoving 顺水漂流、JigStep Jig梯阶、WalkDog 犬步、LittleJerk 轻微的抽停、
// MediumJerk 强烈的抽动、FreshWaterLittleJerk 轻度抽停、FreshWaterMediumJerk 中度抽停、
// MotionlessInWaterColumn 悬挂在水底深处、MotionlessOnBottom 在水底无移动、
// MotionlessOnWaterSurface 水面上无移动、MotionOnBottom 在水底动、VerticalDive 下沉、
// VerticalAscend 垂直上升、Trolling 拖钓、MotionInBottomLayer 底层的运动。
// 本地化表按名称排列不带位序，键名仍需实机 14/7 上报对位。
//
// 已对位的位（实机 14/7 与客户端弹字互证，客户端 4.0.25034）：
// 0x8=BottomTouch、0x10=Twitch、0x20=Splash、0x40=StreamMoving、0x80=JigStep、
// 0x100=WalkDog、0x200=MotionlessInWaterColumn、0x400=UniformMotion、0x4000=Trolling、
// 0x80000=VerticalDive；0x20000=MediumJerk、0x40000=LittleJerk，两者只在海图出现
// （loc12_27 铁板钓组 rig=50 分别弹“强烈的抽动”“轻微抽停了”，铁板垂直抖法），
// 官方英文原文是 Strong pirking / Pirking，中文名里的"抽停"与淡水抽停饵无关；
// 0x4=Hanging，旧奥挂底时独亮且不伴 0x400，官方简体名“大动作扯动”、英俄德等语言
// 均为“带停顿的收线”，按“收线中带停顿”理解，仍属于饵在水中运动。
//
// 未对位的位：0x1（权重表占位名 stir）、0x8000、0x100000（占位名 motion_15/motion_20）。
// 2026-11-06 用抽停竿（竿型 12）加抽停饵（拟饵类型 7 jerkbait）在旧奥实测得到 rig=22，
// 客户端只上报 0x400 收线、0x20 激溅和 0x100 犬步，淡水未触发 FreshWaterLittleJerk/
// FreshWaterMediumJerk；两次刺鱼也只有 14/9 抬杆，未见 14/7 新位。这三位保持中性，
// 不进攻略前置条件。
//
// 攻略前置条件要用的三个客户端动作位（kRigAnimationType_*）：
// 顺流移动、jig 阶梯，以及“饵在水中运动”对应的动到位集合。
const (
	lureMotionDriftBit uint32 = 0x40
	lureMotionJigBit   uint32 = 0x80
)

// lureMotionInWaterMask 排除浮漂/水层/底部静置和触底姿态，剩下的都是饵在
// 水里移动的状态位。0x4 Hanging 是“带停顿的收线”、0x1000 水面静置不在其中，
// 0x1/0x8000/0x100000 三个未对位位仍留在集合里，宁可多判在动也不误判静止。
const lureMotionInWaterMask uint32 = lureMotionStatusMask &^ (0x1000 | 0x200 | 0x800 | 0x8)

// lureMotionEvidence 判断本次判鱼是否真的拿到动作上报。没有上报时掩码为 0，
// 不能当成“玩家没做这个动作”。
func lureMotionEvidence(mask uint32) bool {
	return mask&lureMotionStatusMask != 0
}

// classifyLureMotion 映射客户端 kRigAnimationType_* 状态位。优先级按
// “瞬时主动作 > 水层姿态 > 收线兜底”排列，避免 0x400 收线盖住抽、跳等动作。
func classifyLureMotion(mask uint32) string {
	mask &= lureMotionStatusMask
	switch {
	case mask&0x40000 != 0:
		return "little_jerk"
	case mask&0x20000 != 0:
		return "medium_jerk"
	case mask&0x10000 != 0:
		return "stop_go"
	case mask&0x10 != 0:
		return "twitch"
	case mask&0x80 != 0:
		return "jig"
	case mask&0x100 != 0:
		return "walk_dog"
	case mask&0x400000 != 0:
		return "bottom_layer_move"
	case mask&0x4000 != 0:
		return "trolling"
	case mask&0x2000 != 0:
		return "bottom_move"
	case mask&0x80000 != 0:
		return "vertical_dive"
	case mask&0x20 != 0:
		return "splash"
	case mask&0x800 != 0:
		return "bottom_motionless"
	case mask&0x200 != 0:
		return "water_column_motionless"
	case mask&0x1000 != 0:
		return "surface_motionless"
	case mask&0x40 != 0:
		return "drift"
	case mask&0x8 != 0:
		return "bottom_contact"
	case mask&0x4 != 0:
		return "retrieval_pause"
	case mask&0x2 != 0:
		return "speed_up"
	case mask&0x200000 != 0:
		return "vertical_ascend"
	case mask&0x400 != 0:
		return "steady"
	case mask&0x1 != 0:
		return "stir"
	default:
		return ""
	}
}

// fishEcologyActionWeight 兼容旧 fish_ecology.action_json 键。已有数据库行
// 不会被 INSERT OR IGNORE 更新，因此新细分动作必须能回退到旧粗分类。
func fishEcologyActionWeight(weights map[string]float64, action string) (float64, bool) {
	if weight, ok := weights[action]; ok {
		return weight, true
	}
	aliases := map[string][]string{
		"bottom_motionless":       {"bottom", "bottom_hang"},
		"little_jerk":             {"jig", "hard_twitch", "motion_18"},
		"medium_jerk":             {"hard_twitch", "jig", "motion_18"},
		"retrieval_pause":         {"stop_go", "moving"},
		"surface_motionless":      {"surface"},
		"vertical_dive":           {"sinking", "vertical_rise"},
		"water_column_motionless": {"sinking", "bottom_hang"},
		"marine_jig":              {"jig"},
	}
	for _, candidate := range aliases[action] {
		if weight, ok := weights[candidate]; ok {
			return weight, true
		}
	}
	var candidates []string
	switch action {
	case "steady", "speed_up", "trolling", "drift", "twitch", "jerk", "hard_twitch", "stop_go",
		"little_jerk", "medium_jerk", "retrieval_pause":
		candidates = []string{"moving"}
	case "bottom_motionless", "bottom_contact", "water_column_motionless":
		candidates = []string{"bottom_motionless"}
	case "bottom_move", "bottom_layer_move":
		candidates = []string{"bottom_motionless", "moving"}
	case "jig", "walk_dog":
		candidates = []string{"moving", "bottom_motionless"}
	case "surface", "surface_motionless", "splash":
		candidates = []string{"surface_motionless", "moving"}
	case "sinking", "vertical_rise", "vertical_dive", "vertical_ascend":
		candidates = []string{"water_column_motionless", "moving"}
	case "stir":
		candidates = []string{"moving", "water_column_motionless"}
	}
	for _, candidate := range candidates {
		if weight, ok := weights[candidate]; ok {
			return weight, true
		}
	}
	return 0, false
}

// lureLayerFromMotion 由 14/7 运动位推导实时水层。dive 是当前拟饵的名义泳层
// （loadLureAttributes 的 DiveDepth），>0 时把结果钳进 dive+0.15 以内：运动位
// 是玩家操作意图，但饵的物理泳层有上限——水面系饵（dive≈0.10）的匀速收线
// 旧版会按 +0.03 无界漂到中层甚至底层，深潜铁板的跳底位也会越过物理深度。
// 水面动作位（0x1000/0x100/0x20）不受钳制：把深潜饵快收到水面是真实操作。
func lureLayerFromMotion(mask uint32, previous, dive float64) float64 {
	if previous <= 0 {
		previous = .5
	}
	mask &= lureMotionStatusMask
	layer := previous
	switch {
	case mask&0x1000 != 0:
		layer = .08
	// 犬步（WalkDog）是水面系的收线动作：没有这个分支时会落到 default，
	// 水面拟饵被当成中层（previous≈.5）判鱼，只能抽到中层鱼，客户端
	// 表现为"鱼来了但不咬"。激溅（0x20）同理，只是可能同时带收线位。
	case mask&0x100 != 0:
		layer = .06
	case mask&0x80000 != 0:
		layer = normalizeWaterLayer(previous + .08)
	case mask&0x20 != 0:
		// 激溅是主动作，可能同时带收线位 0x400 或其它水层位；必须优先于
		// 收线/静止分支，保持与 classifyLureMotion 一致。
		layer = .08
	case mask&0x200000 != 0:
		layer = normalizeWaterLayer(previous - .08)
	case mask&0x2000 != 0, mask&0x400000 != 0:
		layer = .94
	case mask&0x800 != 0:
		layer = .92
	case mask&0x200 != 0:
		layer = .55
	case mask&0x400 != 0:
		layer = normalizeWaterLayer(previous + .03)
	}
	if dive > 0 {
		layer = math.Min(layer, dive+.15)
	}
	layer = normalizeWaterLayer(layer)
	// P2-1：上升分支 previous-.08（previous 可能在表层哨兵 .01）会把结果
	// 压到 0，而 effectiveLureLayer 以 c.lureLayer>0 判断有无证据——0 会被
	// 当成未知回退名义泳层/中层。深度证据路径 lureLayerFromDepth 已钳到
	// lureSurfaceLayer，这里同样钳制，保证"有证据"的 LureLayer 严格 > 0；
	// 只有 14/1 主动清零才是未知态。
	if layer < lureSurfaceLayer {
		layer = lureSurfaceLayer
	}
	return layer
}

// lureWaterDepthValid 判断 14/7 f10 是否是可靠的钩位水深归一化基准。
// LureLayer 语义是从水面(0)到水底(1)的相对位置，必须用实测 f10 归一化。
// f10 缺失/非有限/过浅时不能拿固定 5m 兜底分母：海钓 100m+ 场景若用 5m
// 分母，下沉 5m 的铁板会被钳成 LureLayer=1.0（贴底），与真实水层严重不符
// （评审 P1-1）。这类帧应回退运动位，而不是伪造一个水层。
func lureWaterDepthValid(waterDepthM float64) bool {
	return !math.IsNaN(waterDepthM) && !math.IsInf(waterDepthM, 0) && waterDepthM > 0.05
}

// lureSurfaceLayer 是表层哨兵。LureLayer=0 会被 effectiveLureLayer 当成"未知"
// 回退到 .5，所以实测 y=0 或离水态必须给一个极小正值。
const lureSurfaceLayer = 0.01

// lureSurfaceBandM 是 f1 零点之上的表层容差带。表水饵（topwater，如白河表水饵
// 抓包）正常浮在水面时 f1 是微小正值（实测 0.006~0.105m），属正常浮态而非离水；
// 只有明显超过该带（如高点收回时的 +3.19m）才算真正离水。两者都写表层哨兵，
// 但只在真正离水时打日志，避免把表水饵误报成 P0-2 的跨地图零点异常。
const lureSurfaceBandM = 0.15

// lureLayerFromDepth 把 14/7 f1（钩体垂直坐标，y<=0 表示在水下或恰在水面）
// 与 f10（当前钩位水深）换算成 LureLayer = -f1/f10，表示从水面(0)到水底(1)
// 的相对位置；层值钳到 lureSurfaceLayer 以上，避免被当成未知水层。
//
// 返回 false 有两类语义，调用方必须区分（P3-3）：
//   - 字段缺失/非有限值/f10 无效：没有可信深度证据，回退运动位；绝不用
//     固定 5m 分母伪造贴底，海钓 100m+ 铁板因此不会被钳成 1.0（P1-1）。
//   - y>0（水面之上，含表水饵微小正值与高点收回的离水态）：并非"缺少证据"，
//     调用方写表层哨兵并清 LureDepthCM，绝不用运动位覆盖（P0-1）。
//
// f1/f10 都是实测值，不再套名义泳层 dive+.15。
func lureLayerFromDepth(y, waterDepthM float64) (float64, bool) {
	if math.IsNaN(y) || math.IsInf(y, 0) || y > 0 || !lureWaterDepthValid(waterDepthM) {
		return 0, false
	}
	layer := normalizeWaterLayer(-y / waterDepthM)
	if layer < lureSurfaceLayer {
		layer = lureSurfaceLayer
	}
	return layer, true
}

// 实测深度明显超过当前钩位水深时，认为 f1 的零点不是水面（或帧异常），
// 不能拿它算饵深。5% 相对容差 + 10cm 绝对容差覆盖波浪与浮点精度。
const (
	lureDepthAnomalyRatio = 0.05
	lureDepthAnomalyAbsM  = 0.10
)

func lureDepthAnomalous(y, waterDepthM float64) bool {
	if math.IsNaN(waterDepthM) || math.IsInf(waterDepthM, 0) || waterDepthM <= 0 {
		return false
	}
	if math.IsNaN(y) || math.IsInf(y, 0) || y > 0 {
		return false
	}
	return -y > waterDepthM*(1+lureDepthAnomalyRatio)+lureDepthAnomalyAbsM
}

// lureDepthMaxM 是 14/7 f1 换算绝对饵深的安全上限（500m / 50000cm）。
// 客户端 float32 极端负值（如 -1e30）乘 100 后若直接转 int64 会溢出成负数或
// 极小值，穿模下坠也会污染 >=120m 的深水资格判定；钳到上限后再转换。
const lureDepthMaxM = 500.0

// lureDepthCMFromY 把 14/7 f1（钩体垂直坐标，y<=0 在水下）换算成绝对饵深 cm。
// 只在调用方已判定 y<=0 且非异常帧后调用；这里再做三层防御：
//  1. f10 有效（有限且 >0.05）时先按当前钩位水深 + 同一容差钳制，防穿模下坠；
//  2. 全局 500m 上限兜住 f10 缺失/异常时的极端上报；
//  3. int64 边界检查，避免 float64→int64 溢出污染状态。
//
// 非水下坐标返回 0，让调用方按“无实测证据”退旧口径。
func lureDepthCMFromY(y, waterDepthM float64) int64 {
	if math.IsNaN(y) || math.IsInf(y, 0) || y >= 0 {
		return 0
	}
	depthM := -y
	if !math.IsNaN(waterDepthM) && !math.IsInf(waterDepthM, 0) && waterDepthM > 0.05 {
		limit := waterDepthM*(1+lureDepthAnomalyRatio) + lureDepthAnomalyAbsM
		if depthM > limit {
			depthM = limit
		}
	}
	if depthM > lureDepthMaxM {
		depthM = lureDepthMaxM
	}
	cm := math.Round(depthM * 100)
	// 500m 上限下 cm<=50000，这里只是防止未来改动上限时越界。
	if cm >= float64(math.MaxInt64) || cm <= float64(math.MinInt64) {
		return 0
	}
	return int64(cm)
}

// surfaceBiteLocked 判断当前咬口是否为表水扑咬。需要本帧实测的表层坐标、
// 路亚钓组且非海钓、且 14/7 帧未过期。调用方需持有 st.mu。
func (st *FishState) surfaceBiteLocked(now time.Time) bool {
	if st == nil {
		return false
	}
	age := now.Sub(st.LureTickAt)
	return st.LureAtSurface && rigTypeLureFamily[st.RigType] && !marineRigType(st.RigType) &&
		!st.LureTickAt.IsZero() && age >= 0 && age <= lureTickStale
}

// resetLureRuntimeLocked 清空一杆的拟饵运行态，调用方需持有 st.mu。
// 14/1 新抛竿、14/4 收竿、装备移除/回收都必须走这里，避免上一杆的
// LureDepthCM/LureLayer 等残留被 effectiveBaitDepthCMLocked 或声呐上下文读到。
// LureWorkAt/LureVoid/LureTickAt 由 resetCast 单独管理（重排咬钩沿用本杆结论），
// 不在这里清。
func resetLureRuntimeLocked(st *FishState) {
	if st == nil {
		return
	}
	st.LureMotionMask = 0
	st.LureAction = ""
	st.LureLayer = 0 // 0=未知：无运动证据时判鱼走 runtime DiveDepth 兜底
	st.LureDive = 0
	st.LureDepthCM = 0
	st.LureAtSurface = false
	st.LureType = ""
	st.LurePulseCount = 0
	st.LurePulseAt = time.Time{}
	st.LureToggleCount = 0
	st.LureToggleAt = time.Time{}
	st.LureStateAt = time.Time{}
	st.LureLayerAt = time.Time{}
	st.LureTelemetryLogAt = time.Time{}
}
