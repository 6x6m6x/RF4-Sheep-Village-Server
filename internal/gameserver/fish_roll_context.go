package gameserver

import (
	"hash/fnv"
	"strconv"
	"time"
)

// fishRollContext 只传递本次判鱼的区域和钩上饵，不改动存档格式。
type fishRollContext struct {
	// 一次判鱼或查鱼固定一个刷新周期，避免热更新时不同步骤错期。
	distributionSeconds int64

	x, z   float64
	hasPos bool
	// playerPosOnly 表示坐标来自人物，缺少本竿饵落点。
	playerPosOnly bool
	spot          uint64
	loc           string
	// uid 本次判鱼的玩家。窝料账本按 (uid, loc, 落点格子) 结算，
	// 没有它就查不到窝。
	uid        int64
	now        time.Time
	baits      []string
	lureBait   bool
	forRig     bool
	depthCM    int64
	lureLayer  float64
	lureAction string
	lureMask   uint32
	lureSpeed  int64
	// 表水硬饵收线（PR872）：判鱼用本竿实测表层状态，查鱼用假设水层。
	topwaterLure  bool
	lureAtSurface bool
	// marineLayer 是海钓状态机输出的相对水层（0=水面，0.93=贴底）。
	// marineLayerKnown=false 表示该路径没有 14/7 序列（查鱼/声呐），回退旧口径。
	marineLayer      float64
	marineLayerKnown bool
	weather          fishingWeather
	rigType          int64
	happyBite        float64
	onBoat           bool
	boatKnown        bool
	biteRoll         func() float64
	cache            *fishingRollCache
	skill            fishingSkillBonus
	spotEnv          fishSpotEnvironment
	runtime          *fishRollRuntime
	hook             gearPhysicsSpec
	query            *fishQueryCapture
	// measuredWaterDepthM 由饵落点的水面与地形高差得到，0 表示未知。
	measuredWaterDepthM float64
	// gateBlocked 由 rollFishWithRules 挂指针：硬性鱼口门把本图名册剔空时置位，
	// 调用方据此跳过内置鱼池兜底——门拦下的杆就该空竿重排，不能从鱼池
	// 捞出不属于本图的鱼。指针随值拷贝存活。
	gateBlocked *bool
	// audit 把本次判鱼的位置与空因传回咬钩计时器。
	audit *fishRollAudit
	// pityEnv 是保底杂口标记：连续多轮空杆后由咬钩计时器置位，
	// 只放宽环境类因素（分布散布归零→0.15、水层地板≥0.05），
	// 食性硬门（G1 拟饵×非掠食鱼、明确禁饵）不放宽。
	pityEnv bool
	// paceOn 是饵效控速的路亚逐钩判定开关：rollFishForRig 在逐钩循环里
	// 直接用当前钩位的饵实时算复合档位与开口率，第一口命中即停、其它钩位
	// 跳过——与关闭 pace 时「每钩独立判鱼、哪口先上算哪口」同一条循环。
	paceOn bool

	// lurePromised 表示这一杆的路亚出鱼率骰已经命中（见 lure_cast_hit_percent），
	// 本杆必须给口：逐鱼接受骰不能再否决已经选中的鱼，池子被环境因素剔空时
	// 也要放宽一次重判。否则旋钮承诺的是整杆出鱼率，实际还要再乘一遍接受率。
	lurePromised bool
}

type fishRollAudit struct {
	statLoc     string
	runtime     *fishRollRuntime
	emptyReason string
}

type fishRollRuntime struct {
	lure      lureAttributes
	lureKnown bool
	// lureBaitsKey 是 lure 对应的饵集合。多钩逐钩循环会换 c.baits，
	// 只有集合变了才重新解析，避免把上一钩位的主导拟饵属性带过来。
	lureBaitsKey string
	// levelChecked 保证一次判鱼只解析一次地点与海图区号。
	levelChecked bool
	levelKey     string
	// chartKnown 表示该地点有没有海图，zoneKnown 表示是否定位到声呐网格。
	chartKnown bool
	zone       int
	zoneKnown  bool
	// guideKnown 表示拿到了纸图定位证据；此时 guideSpot=0 表示落点已知但在标注范围外。
	guideKnown bool
	guideSpot  int
	spotPref   map[string]float64
	spotData   bool
	// sonarSystemID 是海图声呐档案键（如 loc12_215）；内陆为空。
	sonarSystemID string
}

func (r *fishRollRuntime) chartZoneLabel() string {
	switch {
	case r == nil:
		return "未知"
	case !r.chartKnown:
		return "无海图"
	case !r.zoneKnown:
		return "未知"
	default:
		return strconv.Itoa(r.zone)
	}
}

func (r *fishRollRuntime) guideSpotLabel() string {
	if r == nil || !r.guideKnown {
		return "未知"
	}
	if r.guideSpot == 0 {
		return "标注范围外"
	}
	return strconv.Itoa(r.guideSpot)
}

func rollContext(contexts []fishRollContext) fishRollContext {
	var c fishRollContext
	if len(contexts) > 0 {
		c = contexts[0]
	}
	if c.now.IsZero() {
		c.now = time.Now()
	}
	if c.cache == nil {
		c.cache = newFishingRollCache()
	}
	return c
}

func fishVariation(key string) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return float64(h.Sum64()%10000) / 10000
}
