package store

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// 商店货架补齐：历史抓取的 shop_item 与内嵌 kind 模板都不完整，新商品
// （例如 2025 款限量产品）没有货架行，客户端就会显示"无库存"。
// 这里按“店内已有品类 +（品牌店）同品牌”把缺的商品补回货架，
// 价格缺失时用同类商品的中位价估价。管理机构按目录登记的 books 白名单
// 上架品类 80 的技能书（见 shopBookCategory）。

// partCategories 是装配零件品类，不单独在商店售卖。
var partCategories = map[int64]bool{
	4: true, 5: true, 7: true, 8: true, 9: true, 10: true,
	34: true, 36: true, 52: true, 63: true, 81: true,
}

// 管理机构的书籍货架：shop_kind_defs.json 按地区登记具体书目，
// 技能书品类为 80，与店内地图（40）不同类，且静态 item_def 中品牌为空，
// 通用补齐规则（同品类 + 同品牌）永远补不到它们，必须按白名单显式上架。
// 所有技能书统一挂银币 998500 / 金币 500 两个有效价，避免各店静态价目漂移。
const (
	shopBookCategory    int64 = 80
	shopBookSilverPrice int64 = 998500
	shopBookGoldPrice   int64 = 500
)

func shopBookIDs(def shopStoreDefinition) map[string]bool {
	out := make(map[string]bool, len(def.Books))
	for _, id := range def.Books {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = true
		}
	}
	return out
}

type shopItemMeta struct {
	Category int64
	Kind     string
	Brand    string
	Name     string
}

type shopSupplement struct {
	mu           sync.Mutex
	ready        bool
	err          error
	metas        map[string]shopItemMeta
	prices       map[string]*ShopPrice
	medianByKind map[string]int64
	medianByCat  map[int64]int64
	seriesMax    map[string]int64
	// boxPacks 汇总真实有价的箱装 SKU（box_<饵料>_<箱数>）：
	// 饵料 → 箱数 → 整箱价，用于给缺失箱位按同饵料的已知箱价折算。
	boxPacks map[string]map[int64]int64
	// boxMaxPacks 是目录里每个饵料登记的最大箱数，整组兜底估价以它为基准。
	boxMaxPacks map[string]int64
}

func (d *DB) loadShopSupplement(ctx context.Context) error {
	d.shopSupplement.mu.Lock()
	defer d.shopSupplement.mu.Unlock()
	if d.shopSupplement.ready {
		return nil
	}
	d.shopSupplement.err = nil
	func() {
		d.shopSupplement.metas = make(map[string]shopItemMeta, 4096)
		d.shopSupplement.prices = make(map[string]*ShopPrice, 4096)

		rows, err := d.SQL.QueryContext(ctx, `
			SELECT d.item_id, d.category, COALESCE(d.brand,''), COALESCE(c.kind,''), COALESCE(c.name,'')
			FROM item_def d
			LEFT JOIN item_catalog c ON c.item_id = d.item_id`)
		if err != nil {
			d.shopSupplement.err = err
			return
		}
		for rows.Next() {
			var id, brand, kind, name string
			var cat int64
			if err := rows.Scan(&id, &cat, &brand, &kind, &name); err != nil {
				rows.Close()
				d.shopSupplement.err = err
				return
			}
			d.shopSupplement.metas[id] = shopItemMeta{Category: cat, Kind: kind, Brand: brand, Name: name}
		}
		rowErr := rows.Err()
		rows.Close()
		if rowErr != nil {
			d.shopSupplement.err = rowErr
			return
		}

		prows, perr := d.SQL.QueryContext(ctx,
			`SELECT item_id, silver, gold, stock FROM item_price`)
		if perr != nil {
			d.shopSupplement.err = perr
			return
		}
		if perr == nil {
			for prows.Next() {
				p := &ShopPrice{}
				if err := prows.Scan(&p.ItemID, &p.Silver, &p.Gold, &p.Stock); err != nil {
					prows.Close()
					d.shopSupplement.err = err
					return
				}
				d.shopSupplement.prices[p.ItemID] = p
			}
			priceErr := prows.Err()
			prows.Close()
			if priceErr != nil {
				d.shopSupplement.err = priceErr
				return
			}
		}

		// shop_item 是真实货架价，覆盖 item_price 里没有的整件商品（竿/轮等）。
		srows, serr := d.SQL.QueryContext(ctx,
			`SELECT item_id, silver, gold, stock FROM shop_item`)
		if serr != nil {
			d.shopSupplement.err = serr
			return
		}
		if serr == nil {
			for srows.Next() {
				p := &ShopPrice{}
				if err := srows.Scan(&p.ItemID, &p.Silver, &p.Gold, &p.Stock); err != nil {
					srows.Close()
					d.shopSupplement.err = err
					return
				}
				cur, ok := d.shopSupplement.prices[p.ItemID]
				if !ok || (cur.Silver <= 0 && p.Silver > 0) {
					d.shopSupplement.prices[p.ItemID] = p
				}
			}
			shelfErr := srows.Err()
			srows.Close()
			if shelfErr != nil {
				d.shopSupplement.err = shelfErr
				return
			}
		}

		// 箱装 SKU 的真实价目：box_<饵料>_<箱数>。缺失箱位不能走跨品类估价：
		// 那样会拿"同类最贵/中位价"去填几十份的小箱，出现 300 份比 600 份还贵。
		d.shopSupplement.boxPacks = make(map[string]map[int64]int64, 512)
		for id, p := range d.shopSupplement.prices {
			if p.Silver <= 0 {
				continue
			}
			base, packs, ok := splitBoxSKU(id)
			if !ok {
				continue
			}
			m := d.shopSupplement.boxPacks[base]
			if m == nil {
				m = make(map[int64]int64, 4)
				d.shopSupplement.boxPacks[base] = m
			}
			m[packs] = p.Silver
		}

		// 目录里每种饵料登记了哪些箱位（不管有没有价），整组兜底估价要用最大箱做基准。
		d.shopSupplement.boxMaxPacks = make(map[string]int64, len(d.shopSupplement.boxPacks))
		for id := range d.shopSupplement.metas {
			base, packs, ok := splitBoxSKU(id)
			if ok && packs > d.shopSupplement.boxMaxPacks[base] {
				d.shopSupplement.boxMaxPacks[base] = packs
			}
		}

		// 中位价：先按 item_catalog.kind，再按 item_def.category 兜底。
		byKind := map[string][]int64{}
		byCat := map[int64][]int64{}
		for id, p := range d.shopSupplement.prices {
			if p.Silver <= 0 {
				continue
			}
			m, ok := d.shopSupplement.metas[id]
			if !ok {
				continue
			}
			if m.Kind != "" {
				byKind[m.Kind] = append(byKind[m.Kind], p.Silver)
			}
			byCat[m.Category] = append(byCat[m.Category], p.Silver)
		}
		d.shopSupplement.medianByKind = medianMap(byKind)
		d.shopSupplement.medianByCat = medianMapInt64(byCat)

		// 系列最高价：同 kind + 同系列首词 + 同尺寸数字。
		// 估价时取“同类同级里最贵的那个”，保证只高不低。
		d.shopSupplement.seriesMax = make(map[string]int64, len(d.shopSupplement.prices))
		for id, p := range d.shopSupplement.prices {
			eff := p.Silver
			if eff <= 0 && p.Gold > 0 {
				eff = p.Gold * 100
			}
			if eff <= 0 {
				continue
			}
			m, ok := d.shopSupplement.metas[id]
			if !ok {
				continue
			}
			key := shopSeriesKey(m.Kind, m.Name)
			if key == "" {
				continue
			}
			if eff > d.shopSupplement.seriesMax[key] {
				d.shopSupplement.seriesMax[key] = eff
			}
		}
	}()
	d.shopSupplement.ready = d.shopSupplement.err == nil
	return d.shopSupplement.err
}

func medianMap(in map[string][]int64) map[string]int64 {
	out := make(map[string]int64, len(in))
	for k, v := range in {
		if len(v) == 0 {
			continue
		}
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
		out[k] = v[len(v)/2]
	}
	return out
}

func medianMapInt64(in map[int64][]int64) map[int64]int64 {
	out := make(map[int64]int64, len(in))
	for k, v := range in {
		if len(v) == 0 {
			continue
		}
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
		out[k] = v[len(v)/2]
	}
	return out
}

func brandMatches(brand string, brands []string) bool {
	b := strings.ToLower(strings.TrimSpace(brand))
	if b == "" {
		return false
	}
	for _, want := range brands {
		w := strings.ToLower(strings.TrimSpace(want))
		if w != "" && strings.HasPrefix(b, w) {
			return true
		}
	}
	return false
}

// augmentShopShelf 补齐货架，返回补齐后的货架与新增条数。
//
// overrides 是该店的后台覆盖价：它不会让商品上架，但会作为本店生效价参与
// 箱装折算——覆盖价落在箱位上时，同组生成行必须按覆盖后的档位重算。
func (d *DB) augmentShopShelf(ctx context.Context, def shopStoreDefinition, shelf []*ShopPrice, overrides map[string]shopOverrideValue) ([]*ShopPrice, int, error) {
	// 用户补丁：工坊店(kind=2)上游货架为空 → 客户端"原件库房"全显示缺货。
	// 代码层补一份全品类配件货架（不动静态库）；只在还没有配件行时补。
	if def.Kind == 2 {
		ws := d.workshopShelfFor(ctx, def)
		if len(ws) > 0 {
			have := map[string]bool{}
			for _, p := range shelf {
				if p != nil {
					have[p.ItemID] = true
				}
			}
			add := make([]*ShopPrice, 0, len(ws))
			for _, p := range ws {
				if !have[p.ItemID] {
					add = append(add, p)
				}
			}
			if len(add) > 0 {
				out := append(append([]*ShopPrice{}, shelf...), add...)
				return out, len(add), nil
			}
		}
	}
	if len(shelf) == 0 {
		return shelf, 0, nil
	}
	if err := d.loadShopSupplement(ctx); err != nil {
		return shelf, 0, err
	}
	have := make(map[string]bool, len(shelf))
	cats := make(map[int64]bool)
	bookIDs := shopBookIDs(def)
	// 本店货架里已有的生效价：单件价与各饵料的已知箱价（可能在 DB 之外，
	// 例如来自内嵌 kind 模板），箱装估价优先用它们；后台覆盖价优先于实录价。
	shelfBase := make(map[string]int64, len(shelf))
	shelfBoxes := make(map[string]map[int64]int64, 256)
	// 覆盖价先单独收集，验过可信性才并入折算档位：一次误录入（例如把 20 箱
	// 多打一位）不能把真实大箱档挤出可信集，再放大到同组的生成行上。
	overrideBoxes := make(map[string]map[int64]int64, 16)
	shelfSilver := func(p *ShopPrice) int64 {
		if ov, ok := overrides[p.ItemID]; ok && ov.Silver.Valid {
			return ov.Silver.Int64
		}
		return p.Silver
	}
	for _, p := range shelf {
		if p == nil {
			continue
		}
		have[p.ItemID] = true
		if silver := shelfSilver(p); silver > 0 {
			shelfBase[p.ItemID] = silver
		}
		// 折算档位只收真实货架价；覆盖价是否可信要等整组真实档收齐后再判。
		if p.Silver > 0 {
			if base, packs, ok := splitBoxSKU(p.ItemID); ok {
				if shelfBoxes[base] == nil {
					shelfBoxes[base] = make(map[int64]int64, 4)
				}
				shelfBoxes[base][packs] = p.Silver
			}
		}
		if m, ok := d.shopSupplement.metas[p.ItemID]; ok && !partCategories[m.Category] {
			cats[m.Category] = true
		}
	}
	if len(bookIDs) > 0 {
		cats[shopBookCategory] = true
	}
	if len(cats) == 0 {
		return shelf, 0, nil
	}
	addable := func(id string, m shopItemMeta) bool {
		if have[id] || !cats[m.Category] || partCategories[m.Category] {
			return false
		}
		if m.Category == shopBookCategory {
			// 技能书只按地区白名单上架，未登记的书一律不补。
			return bookIDs[id]
		}
		return len(def.Brands) == 0 || brandMatches(m.Brand, def.Brands)
	}
	// 覆盖价可能落在本次才补齐的箱位上：先并入折算档位再统一估算，
	// 否则生成行仍按覆盖前的旧档位算价，出现「小箱比覆盖后的大箱还贵」。
	for id, ov := range overrides {
		if !ov.Silver.Valid || ov.Silver.Int64 <= 0 {
			continue
		}
		if !have[id] {
			m, ok := d.shopSupplement.metas[id]
			if !ok || !addable(id, m) {
				continue
			}
		}
		shelfBase[id] = ov.Silver.Int64
		if base, packs, ok := splitBoxSKU(id); ok {
			if overrideBoxes[base] == nil {
				overrideBoxes[base] = make(map[int64]int64, 4)
			}
			overrideBoxes[base][packs] = ov.Silver.Int64
		}
	}
	// 覆盖价只有可信时才并入折算档位：超过「单件价 × 箱数」、超过同组真实
	// 最大档总价，或与某个真实档总价相同的覆盖值，只影响它自己，不参与
	// 插值/外推。否则一次误录入（例如把 20 箱 9604 打成 100000）会把真实
	// 大箱档挤出可信集，生成的 10 箱反而按错价外推成 50000；与真实档同价时
	// 也会因「总价不增」被去重，把真实档当成冗余剔掉。
	for base, boxes := range overrideBoxes {
		unit := d.boxUnitSilver(shelfBase, base)
		var realMax int64
		realTotals := make(map[int64]bool, len(shelfBoxes[base])+len(d.shopSupplement.boxPacks[base]))
		for _, silver := range shelfBoxes[base] {
			if silver > realMax {
				realMax = silver
			}
			realTotals[silver] = true
		}
		for _, silver := range d.shopSupplement.boxPacks[base] {
			if silver > realMax {
				realMax = silver
			}
			realTotals[silver] = true
		}
		for packs, silver := range boxes {
			if unit > 0 && silver > unit*packs {
				continue
			}
			if realMax > 0 && silver > realMax {
				continue
			}
			// 与真实档同价时保留真实档：并入会让 boxTiers 的去重把真实档剔掉，
			// 相邻生成档按被放大的覆盖档外推（覆盖价 10000 == 真实最大档时，
			// 50 箱会被算成 25000，比真实的 100 箱还贵）。
			if realTotals[silver] {
				continue
			}
			if shelfBoxes[base] == nil {
				shelfBoxes[base] = make(map[int64]int64, 4)
			}
			shelfBoxes[base][packs] = silver
		}
	}
	add := make([]*ShopPrice, 0, 1024)
	for id, m := range d.shopSupplement.metas {
		if !addable(id, m) {
			continue
		}
		isBook := m.Category == shopBookCategory
		if p, ok := d.shopSupplement.prices[id]; ok && (p.Silver > 0 || p.Gold > 0) {
			cp := *p
			if isBook {
				cp.Silver = shopBookSilverPrice
				cp.Gold = shopBookGoldPrice
			}
			// 补齐商品同样只补展示库存，见 shopShelfRestockStock。
			if cp.Stock <= 0 {
				cp.Stock = shopShelfRestockStock
			}
			add = append(add, &cp)
			continue
		}
		if isBook {
			// 书籍只按静态价目上架，缺价时不估价，避免生成错误的价格。
			continue
		}
		// 箱装商品优先按同饵料的已知箱价折算；估不到才回退到品类估价。
		if base, packs, isBox := splitBoxSKU(id); isBox {
			if silver, priced := d.boxSkuSilver(shelfBase, shelfBoxes, base, packs); priced {
				add = append(add, &ShopPrice{ItemID: id, Silver: silver, Stock: shopShelfRestockStock})
				continue
			}
		}
		// 优先用“同类同级最贵”的价格，其次同类型中位价。
		silver := d.estimateSilver(id, m)
		add = append(add, &ShopPrice{ItemID: id, Silver: silver, Stock: shopShelfRestockStock})
	}
	if len(add) == 0 {
		return shelf, 0, nil
	}
	sort.Slice(add, func(i, j int) bool { return add[i].ItemID < add[j].ItemID })
	out := make([]*ShopPrice, 0, len(shelf)+len(add))
	out = append(out, shelf...)
	out = append(out, add...)
	return out, len(add), nil
}

// splitBoxSKU 拆箱装 SKU：box_<饵料>_<箱数>。末段必须是正整数，
// 前面的整段（可含下划线）是饵料 id，例如 box_feedadds_flymaggots_10。
func splitBoxSKU(id string) (base string, packs int64, ok bool) {
	if !strings.HasPrefix(id, "box_") {
		return "", 0, false
	}
	i := strings.LastIndexByte(id, '_')
	if i <= len("box_")-1 || i == len(id)-1 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(id[i+1:], 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return id[len("box_"):i], n, true
}

// boxSkuSilver 给缺失箱位估价。一箱是同一饵料的 N 份，价格必须满足
// 「总价随箱数递增、每箱单价不随箱数上升、不高于任何可信的更大箱总价」：
//
//   - 有同饵料箱价：相邻档位之间按总价线性插值；比最小已知档更小时按该档
//     每箱价折算；比最大已知档更大时按最大档每箱价外推，不做压平。
//   - 没有箱价但有单件价：单件价 × 箱数（不打折）。
//   - 两者都没有：同一饵料的整组箱位共用一次兜底估价再按箱数折算，避免
//     逐个 SKU 独立上浮，再次出现「小箱比大箱贵」。
func (d *DB) boxSkuSilver(shelfBase map[string]int64, shelfBoxes map[string]map[int64]int64, base string, packs int64) (int64, bool) {
	if packs <= 0 {
		return 0, false
	}
	tiers := d.boxTiers(shelfBoxes, base)
	var price int64
	if len(tiers) > 0 {
		price = boxTieredSilver(tiers, packs)
	} else if unit := d.boxUnitSilver(shelfBase, base); unit > 0 {
		price = unit * packs
	} else if est, ref, ok := d.boxGroupSilver(base); ok {
		price = ceilDiv(est*packs, ref)
	}
	if price <= 0 {
		return 0, false
	}
	// 真上界：不得 ≥ 任何可信的更大箱总价。异常档位已在 boxTiers 剔除，
	// 不能拿违反单调的坏数据当上界，否则又会把大箱压成小箱价。
	for _, t := range tiers {
		if t.packs > packs && price >= t.silver {
			price = t.silver - 1
		}
	}
	if price <= 0 {
		return 0, false
	}
	return price, true
}

// shopBoxTier 是一个可信的已知箱价档位。
type shopBoxTier struct {
	packs  int64
	silver int64
}

// boxTiers 返回某饵料可信的已知箱价档位（按箱数升序）：全局价目与本店
// 货架价合并（本店优先），再剔除总价没有随箱数增长的异常档位
// （例如官方数据 box_worm_volh_100 的 9980 反而低于 50 箱的 141550）。
func (d *DB) boxTiers(shelfBoxes map[string]map[int64]int64, base string) []shopBoxTier {
	merged := make(map[int64]int64, 8)
	for packs, silver := range d.shopSupplement.boxPacks[base] {
		if packs > 0 && silver > 0 {
			merged[packs] = silver
		}
	}
	for packs, silver := range shelfBoxes[base] {
		if packs > 0 && silver > 0 {
			merged[packs] = silver
		}
	}
	tiers := make([]shopBoxTier, 0, len(merged))
	for packs, silver := range merged {
		tiers = append(tiers, shopBoxTier{packs: packs, silver: silver})
	}
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].packs < tiers[j].packs })
	kept := tiers[:0]
	for _, t := range tiers {
		if len(kept) > 0 && t.silver <= kept[len(kept)-1].silver {
			continue
		}
		kept = append(kept, t)
	}
	return kept
}

// boxTieredSilver 在已知档位之间按总价线性插值，超出两端时按最近档的
// 每箱价外推。向上取整保证买 N 个小箱不会比 1 个大箱还便宜。
func boxTieredSilver(tiers []shopBoxTier, packs int64) int64 {
	first := tiers[0]
	if packs <= first.packs {
		return ceilDiv(first.silver*packs, first.packs)
	}
	last := tiers[len(tiers)-1]
	if packs >= last.packs {
		return ceilDiv(last.silver*packs, last.packs)
	}
	for i := 1; i < len(tiers); i++ {
		lo, hi := tiers[i-1], tiers[i]
		if packs >= hi.packs {
			continue
		}
		return lo.silver + ceilDiv((hi.silver-lo.silver)*(packs-lo.packs), hi.packs-lo.packs)
	}
	return last.silver
}

// boxUnitSilver 取饵料单件在本店或全局价目里的银价。
func (d *DB) boxUnitSilver(shelfBase map[string]int64, base string) int64 {
	if silver := shelfBase[base]; silver > 0 {
		return silver
	}
	if p, ok := d.shopSupplement.prices[base]; ok && p.Silver > 0 {
		return p.Silver
	}
	return 0
}

// boxGroupSilver 给完全没有箱价、也没有单件价的饵料做整组估价：按目录里
// 最大箱位估价一次（兜底链），同组箱位再按箱数等比例折算。
func (d *DB) boxGroupSilver(base string) (est, ref int64, ok bool) {
	ref = d.shopSupplement.boxMaxPacks[base]
	if ref <= 0 {
		return 0, 0, false
	}
	id := "box_" + base + "_" + strconv.FormatInt(ref, 10)
	meta, found := d.shopSupplement.metas[id]
	if !found {
		meta = d.shopSupplement.metas[base]
	}
	if est = d.estimateSilver(id, meta); est <= 0 {
		return 0, 0, false
	}
	return est, ref, true
}

// estimateSilver 是补齐商品的兜底估价：同系列最贵 → 同 kind 中位 →
// 同品类中位 → 1000，再按 item_id 稳定上浮 0~10%。
func (d *DB) estimateSilver(id string, m shopItemMeta) int64 {
	silver := d.shopSupplement.seriesMax[shopSeriesKey(m.Kind, m.Name)]
	if silver <= 0 {
		silver = d.shopSupplement.medianByKind[m.Kind]
	}
	if silver <= 0 {
		silver = d.shopSupplement.medianByCat[m.Category]
	}
	if silver <= 0 {
		silver = 1000
	}
	// 价格随机上浮 0~10%（按 item_id 稳定，不会每次刷新都变）
	return silver + silver*int64(stableHash(id)%11)/100
}

// ceilDiv 是正整数的向上取整除法。
func ceilDiv(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	return (a + b - 1) / b
}

// 枪柄竿型号把长度写在强度档前，如 Ultima CST-M88HH 和 CST-M100HH。
var castingRodModel = regexp.MustCompile(`^(.+[^0-9])[0-9]+([a-z]+)$`)

// shopSeriesKey 生成"同类型+同系列首词+同尺寸"的键，例如
// rod_spinning|venga|10000。取不到尺寸时返回空串。
func shopSeriesKey(kind, name string) string {
	tokens := strings.Fields(strings.ToLower(name))
	if len(tokens) == 0 || kind == "" {
		return ""
	}
	size := ""
	for i := len(tokens) - 1; i >= 0; i-- {
		if isAllDigits(tokens[i]) {
			size = tokens[i]
			break
		}
	}
	if size == "" {
		if kind == "rod_casting" {
			if model := castingRodModel.FindStringSubmatch(strings.Join(tokens, " ")); model != nil {
				return kind + "|" + model[1] + "|" + model[2]
			}
		}
		return ""
	}
	return kind + "|" + tokens[0] + "|" + size
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// stableHash 是 item_id 的稳定散列，用于价格微浮动。
func stableHash(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
