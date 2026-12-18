package gameserver

import (
	"math"
	"strings"
)

// 客户端 4.0.25034 仅将 300/301/302/304/305/306/309 收进搏鱼池。
// 307、308 和跳跃动作由客户端自行处理。开场同样使用已支持的动作号。
const (
	freeStart = 0
	diveStart = 302
	dashStart = 304
	rollStart = 305
)

type fightPlan struct {
	opening                int
	dash, roll, hold, swim float64 // 水下权重（总计 100，剩余分给原池的下潜段）
	surface                float64 // 仅近水面生效，客户端会再乘动态权重
	seconds, speed         float64
}

// 表水咬口和中钩后第一次翻水的时长（秒）。取值是模拟调校，
// 鱼种依据及限制见 specs/changes/topwater-strikes/spec.md。
type surfaceStrike struct {
	biteMin, biteMax float64
	rollMin, rollMax float64
}

func (f *RolledFish) topwaterStrike() surfaceStrike {
	b := f.QualBait
	if !f.SurfaceBite || b.Cat != catLure || b.ID == "" || (f.BaitItem != "" && f.BaitItem != b.ID) {
		return surfaceStrike{}
	}
	// 已知的非表水类型（如彩珠）不能按前缀误认。缺类型时鼠饵也不按波扒处理。
	if b.LureType == 0 {
		if strings.HasPrefix(b.ID, "popper_") || lureFamily(b.ID) != "topwater" {
			return surfaceStrike{}
		}
	} else if lureTypeFamilies[b.LureType] != "topwater" {
		return surfaceStrike{}
	}
	// 老鼠、松鼠等大型仿生饵和普通波扒同属表水系，但不把小饵的
	// 扑食资料外推到每一种大饵。这里仅选择动作，不参与食性判定。
	if b.LureType == 10 {
		switch f.Species {
		case "n.pike", "taimen", "kijuch", "mikija", "lenok_o", "lenok_t", "a_char", "malma", "kunja", "keta", "gorbusha":
		default:
			return surfaceStrike{}
		}
	}
	// 这些鱼的表层截食资料集中在昆虫和小波扒，不能外推到大号犬步饵。
	if b.SmallTopwater {
		switch f.Species {
		case "a_grayling", "os_grayling", "zs_grayling", "onkor_mg":
			return surfaceStrike{.15, .30, .08, .14}
		case "b_gill", "s.orfe":
			return surfaceStrike{.12, .24, 0, 0} // 轻啄小饵，随即恢复本种动作
		}
	}
	switch f.Species {
	case "n.pike":
		// 4.0.25034 的 105 只有采样时长严格大于 0.5 秒才会调度子动作。
		return surfaceStrike{.60, .75, .30, .50}
	case "taimen", "kijuch", "asp": // 强烈破水扑咬
		return surfaceStrike{.30, .50, .30, .50}
	case "lm_b_bass", "sm_bass", "sp_bass", "bp_bass", "s_bass", "hs_bass",
		"e.chub", "riv_brown_trout", "riv_rb_trout", "mikija": // 快速截击、短翻水
		return surfaceStrike{.20, .40, .14, .25}
	case "wh_bass", "chan_m", "gorbusha", "keta":
		return surfaceStrike{.15, .30, .08, .14} // 贴面抢食，翻水更短
	case "perch", "a_char", "malma", "kunja", "lenok_o", "lenok_t", "sgar", "a_salmon":
		return surfaceStrike{.35, .65, 0, 0} // 追咬，保留原有水面动作调度
	}
	return surfaceStrike{}
}

// 有的池含多条 105。只取各阶段权重最高的一行做一次性副本，
// 保留原来的拉力和后续动作。306 仍须客户端判定近水面，不能指令腾跃。
func (p surfaceStrike) addTo(rows [][19]float64, species string) [][19]float64 {
	var bite, roll, kick [19]float64
	for _, r := range rows {
		switch r[0] {
		case 104:
			if r[1] > kick[1] {
				kick = r
			}
		case 105:
			if r[1] > bite[1] {
				bite = r
			}
		case 306:
			if r[1] > roll[1] {
				roll = r
			}
		}
	}
	if bite[1] == 0 {
		return rows
	}
	bite[2], bite[3], bite[4] = p.biteMin, p.biteMax, .9*bite[5]
	bite[1], bite[15], bite[16], bite[17], bite[18] = 1, 100, 1, 1, 1
	if species == "n.pike" {
		// 客户端把 f10、f11 采样值乘 90° 作局部俯仰。只改开场副本。
		bite[10], bite[11] = .65, .90
	}
	rows = append(rows[:len(rows):len(rows)], bite)
	if p.rollMax > 0 && roll[1] > 0 {
		roll[2], roll[3] = 100*p.rollMin, 100*p.rollMax // 客户端按 1% 折算
		roll[1], roll[15], roll[16], roll[17], roll[18] = 1, 101, 1, 1, 1
		rows = append(rows, roll)
	}
	if species == "n.pike" && kick[1] > 0 {
		// 105 开始后从同一咬饵池再选一次。104 紧随其后，沿用本鱼原有力度。
		kick[10], kick[11] = bite[10], bite[11]
		kick[1], kick[15], kick[16], kick[17], kick[18] = 1, 99, 1, 1, 1
		rows = append(rows, kick)
	}
	return rows
}

// maneuvers 保留刺鱼阶段和原池的张力标定。只操作行副本，避免一个鱼种
// 的节奏影响其他鱼或下次装配。所有张力随后仍统一按 pull/基准换算。
func (p fightPlan) maneuvers(base [][19]float64) [][19]float64 {
	var swim, turnBack, dive float64
	turnRow := -1
	for i, r := range base {
		switch r[0] {
		case 300, 301:
			swim += r[1]
			if r[0] == 301 {
				turnBack += r[1]
				if turnRow < 0 || r[1] > base[turnRow][1] {
					turnRow = i
				}
			}
		case 302:
			dive += r[1]
		}
	}

	rows := make([][19]float64, 0, len(base)+5)
	diveWeight := 100 - p.dash - p.roll - p.hold - p.swim
	returnSeconds := min(p.seconds, 2.25) // 301 进入加速接近前结束，留出变向机会。
	for i, r := range base {
		switch r[0] {
		case 300, 301:
			// 客户端只排除当前行。合并 301 并沿用原池中权重最高的行，
			// 防止多行交替绕过单段回游时限。保留它和 300 的权重比例。
			r[15], r[16] = 0, 0
			seconds := p.seconds
			if r[0] == 301 {
				if i != turnRow {
					continue
				}
				r[1] = turnBack
				seconds = returnSeconds
				r[17], r[18] = 1, 1
			}
			r[1] *= p.swim / (100 * swim)
			r[2], r[3] = min(r[2], seconds*.45), min(r[3], seconds)
			r[4], r[5] = min(r[4], p.speed*.6), min(r[5], p.speed)
		case 302:
			// 保留原池里弱短潜与强冲刺的相对占比和张力区间。
			r[1] *= diveWeight / (100 * dive)
			r[4], r[5] = min(r[4], p.speed*.8), min(r[5], p.speed*1.25)
		case 304, 305:
			continue // 在下方按鱼种分别设置横切、翻滚与重复次数。
		case 306:
			if p.surface == 0 {
				continue
			}
			// 306 的实际时长为行时长的 1%，由客户端判定能否在近水面触发。
			r[1] = p.surface / 100
			r[2], r[3] = 6+p.surface*.15, 12+p.surface*.30
		}
		rows = append(rows, r)
	}

	tension := base[0][8]
	// 侧向折返和翻滚的参数范围参照已有狗鱼和诸子鲦曲线。水下
	// 常规段使用优先级 0 和无限次，每个开场仅允许被抽中一次。
	add := func(id int, weight, minSec, maxSec, lowSpeed, highSpeed, lowPull float64) {
		if weight == 0 {
			return
		}
		r := [19]float64{float64(id), weight / 100, minSec, maxSec,
			lowSpeed * p.speed, highSpeed * p.speed, .8, 1, lowPull * tension, tension,
			17: 1, 18: 1}
		if id == dashStart && p.dash >= 25 {
			r[18] = 3 // 快速横切的鱼种可以连续折返。
		}
		rows = append(rows, r)
		if p.opening == id {
			r[1], r[15], r[16] = 1, 100, 1
			r[2], r[3], r[18] = min(minSec, .75), min(maxSec, 1.5), 1
			// 刺鱼后的第一段先发力再收力。客户端在 f6、f7 间插值，
			// 交换两端即可保留平均强度和峰值，不改 f8、f9 张力。
			r[6], r[7] = r[7], r[6]
			switch id {
			case dashStart:
				r[4] = .9 * p.speed
			case rollStart:
				r[4] = .8 * p.speed
			case diveStart:
				// 首次向下逃逸与后续低速顶线分开。
				r[4], r[5] = .65*p.speed, .9*p.speed
			}
			rows = append(rows, r)
		}
	}
	if swim == 0 {
		add(301, p.swim, .45*returnSeconds, returnSeconds, .5, .9, .7)
	}
	add(diveStart, p.hold, .5*p.seconds, p.seconds, .18, .4, .75)
	beat := math.Sqrt(p.seconds)
	add(dashStart, p.dash, .38*beat, .85*beat, .75, 1, .7)
	add(rollStart, p.roll, .45*beat, 1.1*beat, .65, .95, .5)
	return rows
}
