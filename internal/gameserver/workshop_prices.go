package gameserver

import (
	"context"
	"math"
	"sort"
	"sync"

	"rf4server/internal/store"
)

// 每次换油的银币基价（分），按静态库型号对应社区价目。
// https://nerest-lab.com/tools/reel-lubricants 和 https://rr4klev.ru/gear/lubricants
var reelOilSilver = map[string]int64{
	"ef_reel_oil": 490, "oil_aquatica": 1380, "syb_reel_oil": 2460,
	"spk_reel_oil": 2980, "msh_reel_oil": 3580, "tama_reel_oil": 4250,
	"trd_reel_oil": 4480, "blg_reel_oil": 4590, "zmn_reel_oil": 4770,
	"sat_reel_oil": 5490, "reef_reel_oil": 5990, "sl_b_reel_oil": 7890,
	"sb_b_reel_oil": 9880, "sb_s_reel_oil": 9880, "sl_d_reel_oil": 9980,
	"sl_hm_reel_oil": 9980, "m_g_reel_oil": 10980, "sb_e_reel_oil": 11880,
	"sb_r_reel_oil": 14880, "m_au_reel_oil": 15690, "c_zg_reel_oil": 15980,
}

// 未收录单件售价时，按原装整机价值估算（百分比）。这些是模拟器参数。
var workshopPercent = map[int64]int64{
	4: 10, 5: 5, 36: 50, // 竿柄、导环、竿坯
	7: 5, 8: 10, 9: 10, 34: 3, 52: 40, // 轴承、线杯、摩擦片、摇柄、齿轮
	63: 20, 81: 20, gearCatReel: 40, // 电机及缺少传动装置的老轮
}

type workshopPriceCache struct {
	mu   sync.Mutex
	db   *store.DB
	book *workshopPriceBook
}

type workshopModel struct {
	value, category, form, level, quality int64
	stock                                 map[int64]string
}

type workshopPriceBook struct {
	models        map[string]*workshopModel
	parts         map[string][2]int64
	quality       map[string]int64
	originalValue map[string]int64
}

// 缓存只属于本服务端的静态库。读失败时不发布半张价表，也不按零价结账。
func (s *Server) workshopPrices(ctx context.Context) (*workshopPriceBook, error) {
	c := &s.workshop
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.db == s.DB && c.book != nil {
		return c.book, nil
	}
	b := &workshopPriceBook{
		models: make(map[string]*workshopModel), parts: make(map[string][2]int64),
		quality: make(map[string]int64), originalValue: make(map[string]int64),
	}
	// 基准价不带地图溢价，工坊最后按实际所在地计费。
	rows, err := s.DB.SQL.QueryContext(ctx, `
		WITH shelf AS (
			SELECT item_id, MIN(NULLIF(silver,0)) silver, MIN(NULLIF(gold,0)) gold
			FROM shop_item GROUP BY item_id
		)
		SELECT d.item_id,d.category,COALESCE(d.attrs_json,''),
		       COALESCE(s.silver,p.silver,0),COALESCE(s.gold,p.gold,0)
		FROM item_def d LEFT JOIN shelf s USING(item_id) LEFT JOIN item_price p USING(item_id)
		WHERE d.category IN (3,4,5,6,7,8,9,10,34,36,52,63,81)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var listed []*workshopModel
	for rows.Next() {
		var def store.ItemDef
		var silver, gold int64
		if err := rows.Scan(&def.ItemID, &def.Category, &def.AttrsJSON, &silver, &gold); err != nil {
			return nil, err
		}
		attrs := defAttrs(&def)
		num := func(key string) int64 { n, _ := attrs[key].(float64); return int64(n) }
		q := num(reelPartQualityAttr)
		if def.Category != gearCatRod && def.Category != gearCatReel {
			b.quality[def.ItemID] = q
			if silver > 0 || gold > 0 {
				b.parts[def.ItemID] = [2]int64{silver, gold}
			}
			continue
		}
		m := &workshopModel{value: silver, category: def.Category, form: num("fopbhlmkcpe"),
			level: num("dlmaaeecbci"), quality: q, stock: make(map[int64]string)}
		if m.value == 0 {
			m.value = gold * 110
		}
		if m.value > 0 {
			listed = append(listed, m)
		}
		for _, v := range attrs {
			child, _ := v.(map[string]any)
			cat, _ := child["mgkfaekpnoj"].(float64)
			id, _ := child["nhjofmmmngl"].(string)
			if id != "" && workshopPartCategories[uint32(cat)] {
				m.stock[int64(cat)] = id
			}
		}
		b.models[def.ItemID] = m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	origins := map[string][]int64{}
	for _, m := range b.models {
		if m.value == 0 {
			m.value = m.comparableValue(listed)
		}
		for _, id := range m.stock {
			origins[id] = append(origins[id], m.value)
		}
	}
	for id, values := range origins {
		b.originalValue[id] = workshopMedian(values)
	}
	c.db, c.book = s.DB, b
	return b, nil
}

func workshopMedian(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return (values[(len(values)-1)/2] + values[len(values)/2]) / 2
}

// 未上架的装备只参考真实上架型号，避免估价递归。优先同形式，其次按等级、
// 品质距离选近邻，同距离取中位数，结果与遍历次序无关。
func (m *workshopModel) comparableValue(listed []*workshopModel) int64 {
	var values []int64
	best := math.Inf(1)
	for _, other := range listed {
		if other.category != m.category {
			continue
		}
		d := 5*math.Abs(float64(m.level-other.level)) + math.Abs(float64(m.quality-other.quality))
		if other.form != m.form {
			d += 1000
		}
		if d < best {
			best, values = d, values[:0]
		}
		if d == best {
			values = append(values, other.value)
		}
	}
	return workshopMedian(values)
}

type workshopRates struct {
	book  *workshopPriceBook
	model *workshopModel
	mult  float64
}

func (b *workshopPriceBook) rates(host string, mult float64) workshopRates {
	return workshopRates{book: b, model: b.models[host], mult: mult}
}

// 出厂件的基准跟随当前装备。改装件也要计入其来源机型的价值，否则同传动比
// 的 PLS2、PLS4 总是同价。只作为升级件出售的型号按与出厂件的品质差估算。
func (r workshopRates) base(id string, cat int64) (int64, int64) {
	if p, ok := r.book.parts[id]; ok {
		return p[0], p[1]
	}
	if oil, ok := reelOilSilver[id]; ok {
		return oil, (oil + 55) / 110
	}
	m := r.model
	if m == nil {
		return 0, 0
	}
	value := m.value
	if stock := m.stock[cat]; cat != gearCatReel && stock != id {
		if donor := r.book.originalValue[id]; donor > 0 {
			value = (value + donor) / 2
		} else {
			value = value * (100 + r.book.quality[id]) / (100 + r.book.quality[stock])
		}
	}
	silver := (value*workshopPercent[cat] + 50) / 100
	return silver, (silver + 55) / 110
}

// 诊断、预览、付款按相同顺序计算：取单件价、按需乘磨损、应用地图倍率，最后取整。
func (r workshopRates) line(id string, cat int64, condition float64, sameModel bool) (int64, int64) {
	if sameModel && condition >= 1 {
		return 0, 0
	}
	base, gold := r.base(id, cat)
	if base <= 0 {
		return 0, gold
	}
	price := float64(base) * r.mult
	if sameModel {
		gold = 0
		switch cat {
		case reelPartCatGuides, reelPartCatBearing, reelPartCatSpool, reelPartCatOil:
			// 固定更换费。
		default:
			price *= 1 - clampUnit(condition)
		}
	}
	return max(100, int64(math.Round(price))), gold
}
