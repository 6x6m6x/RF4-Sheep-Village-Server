package gameserver

import "math"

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
