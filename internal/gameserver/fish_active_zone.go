package gameserver

import (
	"context"
	"math"
	"math/rand"
	"time"

	"rf4server/internal/ecology/paint"

	"rf4server/internal/store"
)

// 临时活跃区机制的全部算法与分组规则已封装在 rf4mod/paint。
// 本文件只保留缓存、DB 读写、tunables 读取与管理队列接入；下列薄包装
// 仅为兼容既有测试与旁路调用，不含任何业务规则。
const (
	fishActiveZoneCellM    = paint.ZoneCellM
	fishActiveZoneSide     = paint.ZoneSide
	fishActiveZoneDays     = paint.ZoneDays
	fishActiveZoneCacheTTL = 5 * time.Minute
)

type fishZoneOpts struct {
	side     int
	extra    int
	zoneMode string
	points   [][2]int
}

func fishZoneMode(v string) string                  { return paint.NormalizeZoneMode(v) }
func fishActiveZoneProfile(n int) (side, extra int) { return paint.Profile(n) }
func fishActiveEpoch(now time.Time) int64           { return paint.Epoch(now) }
func fishActiveResetUnix(epoch int64) int64         { return paint.ResetUnix(epoch) }
func fishActiveSeed(loc, key string, epoch, salt int64) int64 {
	return paint.Seed(loc, key, epoch, salt)
}
func fishActiveCellKey(gx, gz int) int64                  { return paint.CellKey(gx, gz) }
func fishActiveCellSet(cells [][2]int) map[int64]struct{} { return paint.CellSet(cells) }
func dedupActivePoints(src [][2]int) [][2]int             { return paint.DedupPoints(src) }
func deriveActiveZoneCenters(cells [][2]int, side int) [][2]int {
	return paint.DeriveCenters(cells, side)
}
func fishActiveZoneBlockCount(mode string, rng *rand.Rand, extraOpt ...int) int {
	return paint.BlockCount(mode, rng, extraOpt...)
}
func fishActiveZoneOverlaps(cells [][2]int, occupied map[int64]struct{}) bool {
	return paint.ZoneOverlaps(cells, occupied)
}
func freeActiveZoneCenters(painted [][2]int, occupied map[int64]struct{}, sideOpt ...int) [][2]int {
	return paint.FreeCenters(painted, occupied, sideOpt...)
}

func generateFishActiveZone(loc, fishKey, mode string, painted [][2]int, epoch int64, span int, boost float64, salt int64, water []store.WaterCell, opts ...fishZoneOpts) store.FishActiveZone {
	converted := make([]paint.ZoneOpts, 0, len(opts))
	for _, o := range opts {
		converted = append(converted, paint.ZoneOpts{Side: o.side, Extra: o.extra, ZoneMode: o.zoneMode, Points: o.points})
	}
	return paint.GenerateZone(loc, fishKey, mode, painted, epoch, span, boost, salt, water, converted...)
}

// fishActiveBoostFor 读取 (水域,鱼种) 的活跃倍率真源。缓存整水域一份，
// 30 秒 TTL 对齐 tunables 热更；库里没有该鱼种时 ok=false，由调用方回退全局 boost。
// 这是持久配置，不随 3 天 epoch 重掷改变（与 temp_weight 快照解耦）。
func (s *Server) fishActiveBoostFor(ctx context.Context, loc, fishKey string) (boost float64, rarityClass int64, ok bool) {
	if s.DB == nil || loc == "" || fishKey == "" {
		return 0, 0, false
	}
	s.fishBoostMu.RLock()
	if s.fishBoostCache != nil && s.fishBoostCache[loc] != nil && time.Since(s.fishBoostAt) < 30*time.Second {
		b, hit := s.fishBoostCache[loc][fishKey]
		s.fishBoostMu.RUnlock()
		if hit {
			return b.Boost, b.RarityClass, true
		}
		return 0, 0, false
	}
	s.fishBoostMu.RUnlock()

	s.fishBoostMu.Lock()
	defer s.fishBoostMu.Unlock()
	if s.fishBoostCache == nil || time.Since(s.fishBoostAt) >= 30*time.Second {
		all := make(map[string]map[string]store.FishActiveBoost)
		// 一次性读全表，避免每鱼一次查询。
		rows, err := s.DB.SQL.QueryContext(ctx, `
			SELECT b.loc,b.fish_key,
			       CASE
			           WHEN b.source LIKE 'fish_config_all%' AND COALESCE(p.weight,0)>0 THEN
			               CASE WHEN p.weight<=5 THEN 3 WHEN p.weight<=12 THEN 6 ELSE 12 END
			           ELSE b.boost
			       END,
			       CASE
			           WHEN b.source LIKE 'fish_config_all%' AND COALESCE(p.weight,0)>0 THEN
			               CASE WHEN p.weight<=5 THEN 1 WHEN p.weight<=12 THEN 2 ELSE 4 END
			           ELSE b.rarity_class
			       END
			  FROM fish_active_boost b
			  LEFT JOIN fish_paint p ON p.loc=b.loc AND p.fish_key=b.fish_key`)
		if err == nil {
			for rows.Next() {
				var b store.FishActiveBoost
				if err2 := rows.Scan(&b.Loc, &b.FishKey, &b.Boost, &b.RarityClass); err2 == nil {
					if all[b.Loc] == nil {
						all[b.Loc] = make(map[string]store.FishActiveBoost)
					}
					all[b.Loc][b.FishKey] = b
				}
			}
			_ = rows.Close()
		}
		// 缺省分档跟随当前画笔基础权重；自定义权重也不需要额外写表。
		paintRows, paintErr := s.DB.SQL.QueryContext(ctx, `SELECT loc,fish_key,weight FROM fish_paint`)
		if paintErr == nil {
			for paintRows.Next() {
				var loc, fishKey string
				var weight float64
				if paintRows.Scan(&loc, &fishKey, &weight) != nil || weight <= 0 {
					continue
				}
				if all[loc] != nil {
					if _, configured := all[loc][fishKey]; configured {
						continue
					}
				} else {
					all[loc] = make(map[string]store.FishActiveBoost)
				}
				boost, rarity := fishActiveBoostDefault(weight)
				all[loc][fishKey] = store.FishActiveBoost{
					Loc: loc, FishKey: fishKey, Boost: boost, RarityClass: rarity,
				}
			}
			_ = paintRows.Close()
		}
		s.fishBoostCache = all
		s.fishBoostAt = time.Now()
	}
	if b, hit := s.fishBoostCache[loc][fishKey]; hit {
		return b.Boost, b.RarityClass, true
	}
	return 0, 0, false
}

func fishActiveBoostDefault(weight float64) (boost float64, rarityClass int64) {
	switch {
	case weight <= 5:
		return 3, 1
	case weight <= 12:
		return 6, 2
	default:
		return 12, 4
	}
}

// invalidateFishActiveBoosts 清倍率缓存，供后台单鱼编辑与 reload_tunables 后失效。
func (s *Server) invalidateFishActiveBoosts() {
	s.fishBoostMu.Lock()
	s.fishBoostCache = nil
	s.fishBoostAt = time.Time{}
	s.fishBoostMu.Unlock()
}

// fishActiveParams 读取本轮活跃区的运行参数（tunables 与 3 天周期）。
func (s *Server) fishActiveParams() (epoch int64, span int, boost float64, salt int64) {
	epoch = fishActiveEpoch(time.Now())
	span = int(s.tunableF("fish_active_zone_span", 128))
	if span < fishActiveZoneSide {
		span = 128
	}
	boost = s.tunableF("fish_active_zone_boost", 12)
	if boost <= 0 {
		boost = 12
	}
	salt = int64(s.tunableF("fish_active_zone_salt", 0))
	return
}

// buildFishActiveZones 按当前 epoch/salt、画笔和水域标记为一张图生成全量快照。
// 2026-11-30 口径：每条鱼由 zone_enabled 独立决定是否参与；区域鱼同组共用
// 涂色格并集与活跃块，全域鱼各自独立并读取通用绿色点位；所有鱼全局严格互斥，
// 排不下就空区，不再允许低权鱼重叠。
// 只读缓存中的画笔配置；不读活跃区缓存、不写库，由调用方决定是否替换落库。
func (s *Server) buildFishActiveZones(ctx context.Context, loc string, epoch int64, span int, boost float64, salt int64) ([]store.FishActiveZone, error) {
	// 同周期内手动编辑过的鱼原样保留；数据准备留原生，生成规则交给 mod。
	manualByKey := map[string]store.FishActiveZone{}
	if existing, e := s.DB.ListFishActiveZones(ctx); e == nil {
		for _, z := range existing {
			if z.Loc == loc && z.Manual && z.Epoch == epoch && len(z.Cells) > 0 {
				manualByKey[z.FishKey] = z
			}
		}
	}
	roster, err := s.DB.LocRoster(ctx, loc)
	if err != nil {
		return nil, err
	}
	in := paint.BuildInput{
		Loc: loc, Epoch: epoch, Span: span, Boost: boost, Salt: salt,
		Paints:      map[string]paint.FishPaint{},
		Overrides:   map[string]paint.WeightOverride{},
		Manual:      map[string]paint.FishActiveZone{},
		BoostByFish: make(map[string]float64, len(roster)),
	}
	for _, r := range roster {
		in.Roster = append(in.Roster, paint.RosterEntry{FishKey: r.FishKey, Catches: r.Catches})
		if b, _, ok := s.fishActiveBoostFor(ctx, loc, r.FishKey); ok && b > 0 {
			in.BoostByFish[r.FishKey] = b
		}
	}
	for k, p := range s.fishPaintFor(ctx, loc) {
		in.Paints[k] = p
	}
	if g, e := s.DB.GetGlobalZonePoints(ctx, loc); e == nil {
		in.GlobalZone = g
	} else {
		s.log.Warn("读取全域通用点位失败，全域鱼按全图随机", "loc", loc, "err", e)
		in.GlobalZone = paint.GlobalZonePoints{Loc: loc, ZoneMode: paint.ZoneModeRandom}
	}
	water, waterErr := s.DB.ListFishWaterCells(ctx, loc)
	if waterErr != nil {
		s.log.Warn("读取水域标记失败，活跃区暂用全图随机", "loc", loc, "err", waterErr)
	} else {
		in.Water = water
	}
	if overrides, e := s.DB.FishWeightOverrides(ctx, loc); e == nil {
		for k, ov := range overrides {
			in.Overrides[k] = paint.WeightOverride{Enabled: ov.Enabled, Weight: ov.Weight}
		}
	}
	for k, z := range manualByKey {
		in.Manual[k] = z
	}
	return paint.BuildZones(in), nil
}

// fishActiveZonesFor 取当前水域的活跃区；epoch 变化或缓存过期时从库里读，
// 库里没有 / 有过期行 / 鱼种数量变化时按当前 epoch 重掷并落库。
func (s *Server) fishActiveZonesFor(ctx context.Context, loc string) map[string]store.FishActiveZone {
	if s.DB == nil || loc == "" || s.tunableF("fish_active_zone_enabled", 0) != 1 {
		return nil
	}
	epoch, span, boost, salt := s.fishActiveParams()

	s.fishActiveMu.RLock()
	if s.fishActiveCache != nil && s.fishActiveCache[loc] != nil && s.fishActiveEpoch == epoch && time.Since(s.fishActiveAt) < fishActiveZoneCacheTTL {
		m := s.fishActiveCache[loc]
		s.fishActiveMu.RUnlock()
		return m
	}
	s.fishActiveMu.RUnlock()

	s.fishActiveMu.Lock()
	defer s.fishActiveMu.Unlock()
	if s.fishActiveCache != nil && s.fishActiveCache[loc] != nil && s.fishActiveEpoch == epoch && time.Since(s.fishActiveAt) < fishActiveZoneCacheTTL {
		return s.fishActiveCache[loc]
	}

	all, err := s.DB.ListFishActiveZones(ctx)
	if err != nil {
		s.log.Warn("读取临时活跃区失败", "err", err)
		all = nil
	}
	m := map[string]map[string]store.FishActiveZone{}
	for _, z := range all {
		if m[z.Loc] == nil {
			m[z.Loc] = make(map[string]store.FishActiveZone, len(all))
		}
		m[z.Loc][z.FishKey] = z
	}
	rows := m[loc]
	roster, rosterErr := s.DB.LocRoster(ctx, loc)
	if rosterErr != nil {
		s.log.Warn("临时活跃区重掷：读取名册失败", "loc", loc, "err", rosterErr)
	} else if len(roster) == 0 {
		s.log.Warn("临时活跃区重掷：名册为空", "loc", loc)
	}
	stale := len(rows) == 0 || rosterErr != nil || len(rows) != len(roster)
	if !stale {
		for _, z := range rows {
			if z.Epoch != epoch {
				stale = true
				break
			}
		}
	}
	if stale && rosterErr == nil && len(roster) > 0 {
		next, buildErr := s.buildFishActiveZones(ctx, loc, epoch, span, boost, salt)
		if buildErr != nil {
			s.log.Warn("生成临时活跃区失败", "loc", loc, "err", buildErr)
		} else if err := s.DB.ReplaceFishActiveZones(ctx, loc, next); err != nil {
			s.log.Warn("保存临时活跃区失败", "loc", loc, "err", err)
		} else {
			rows = make(map[string]store.FishActiveZone, len(next))
			for _, z := range next {
				rows[z.FishKey] = z
			}
			s.log.Info("临时活跃区重掷", "水域", loc, "鱼种", len(next), "epoch", epoch)
		}
	}
	m[loc] = rows
	s.fishActiveCache = m
	s.fishActiveEpoch = epoch
	s.fishActiveAt = time.Now()
	return rows
}

func (s *Server) invalidateFishActiveZones() {
	s.fishActiveMu.Lock()
	s.fishActiveCache = nil
	s.fishActiveAt = time.Time{}
	s.fishActiveMu.Unlock()
}

// RebuildFishActiveZonesForLoc 用当前水域标记/画笔强制重掷本图活跃区，
// 保留当前 epoch 与 salt，因此下次 3 天重掷时间不变。
// 关键：不依赖 fishActiveZonesFor 的缓存/懒生成——画笔批量保存时缓存里已有其它图的旧行，
// 先删库再懒生成会让被删的图误命中缓存，结果旧区没了新区也没生成。这里直接整图替换。
func (s *Server) RebuildFishActiveZonesForLoc(ctx context.Context, loc string) {
	if s.DB == nil || loc == "" {
		return
	}
	epoch, span, boost, salt := s.fishActiveParams()
	next, err := s.buildFishActiveZones(ctx, loc, epoch, span, boost, salt)
	if err != nil {
		s.log.Warn("重掷活跃区失败：读取名册出错", "loc", loc, "err", err)
		return
	}
	if err := s.DB.ReplaceFishActiveZones(ctx, loc, next); err != nil {
		s.log.Warn("重掷活跃区失败：保存快照出错", "loc", loc, "err", err)
		return
	}
	s.invalidateFishActiveZones()
	if len(next) == 0 {
		s.log.Warn("重掷活跃区失败：没有生成任何快照", "loc", loc)
		return
	}
	s.log.Info("临时活跃区重掷", "水域", loc, "鱼种", len(next), "epoch", epoch)
}

// RebuildFishActiveZonesForAllLocs 画笔批量保存后强制重掷所有水域。
// 每张图独立生成并整图替换，不共享缓存，避免漏图。
func (s *Server) RebuildFishActiveZonesForAllLocs(ctx context.Context) {
	if s.DB == nil {
		return
	}
	rows, err := s.DB.SQL.QueryContext(ctx, `SELECT DISTINCT loc FROM loc_wiki_fish`)
	if err != nil {
		s.log.Warn("临时活跃区重掷：读取水域失败", "err", err)
		return
	}
	locs := []string{}
	for rows.Next() {
		var loc string
		if rows.Scan(&loc) == nil && loc != "" {
			locs = append(locs, loc)
		}
	}
	rows.Close()
	s.log.Info("临时活跃区重掷开始", "水域数", len(locs))
	for _, loc := range locs {
		s.RebuildFishActiveZonesForLoc(ctx, loc)
	}
}

// FishActiveZonesForAdmin 给后台/诊断接口用：确保当前 epoch 的快照已生成后返回。
func (s *Server) FishActiveZonesForAdmin(ctx context.Context, loc string) ([]store.FishActiveZone, error) {
	m := s.fishActiveZonesFor(ctx, loc)
	out := make([]store.FishActiveZone, 0, len(m))
	for _, z := range m {
		out = append(out, z)
	}
	return out, nil
}

// activeZoneSuppressParams 汇总三个独立可配参数，全部非法值回默认、钳在 1~10
// （activation 是 0~1 的 diel 阈值，单独处理）。
type activeZoneSuppressParams struct {
	suppress   float64 // 区内非活跃鱼压缩，默认 2，1~10
	inhibit    float64 // 有活跃区的鱼在区外的自重抑制，默认 2，1~10
	activation float64 // 活跃区环境激活阈值，默认 0.35，0~1
}

func clampActiveZoneParam(v, def float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 1 {
		return def
	}
	if v > 10 {
		return 10
	}
	return v
}

func (s *Server) activeZoneParams() activeZoneSuppressParams {
	p := activeZoneSuppressParams{
		suppress:   clampActiveZoneParam(s.tunableF("fish_active_zone_suppress", 2), 2),
		inhibit:    clampActiveZoneParam(s.tunableF("fish_active_zone_inhibit", 2), 2),
		activation: s.tunableF("fish_active_zone_activation", 0.35),
	}
	if math.IsNaN(p.activation) || math.IsInf(p.activation, 0) || p.activation <= 0 {
		p.activation = 0.35
	}
	if p.activation > 1 {
		p.activation = 1
	}
	return p
}

// fishZoneActivated 判定一条鱼的活跃区此刻是否「环境激活」：
// 生态关闭时不休眠（保持旧行为）；开启后按当前世界时刻的昼夜权重，
// 低于阈值即视为休眠。休眠只影响「是否压制同点位其它鱼」，
// 不改变这条鱼自身在活跃区内的倍率，环境权重也照常参与计算。
func (s *Server) fishZoneActivated(ctx context.Context, key string, c fishRollContext, threshold float64) bool {
	if s.tunableF("fish_ecology_enabled", 0) != 1 {
		return true
	}
	_, hour := worldDayAndHour(c.now.Unix())
	p := s.cachedFishEcology(ctx, c, key)
	return fishDielWeight(p, hour) >= threshold
}

// applyFishActiveZone 把落点格的活跃区折算进本点位候选，输入 wts 必须已是
// 「点位权重 × 环境修正」的最终权重，这样活跃鱼的倍率作用在真实活跃度上，
// 而不是夜间最高静态权重。规则（2026-11-30 拍板，2026-12-01 补权重门槛）：
//  1. 命中本格活跃区的鱼：×自身倍率（无论休眠与否，倍率不变）；
//  2. 只有「环境激活」的活跃鱼才压制同点位其它鱼（÷suppress，最低 1），
//     且只压制基础权重低于自身活跃权重的鱼：基础权重等于/大于活跃权重的不压制；
//  3. 本格没有任何激活的活跃鱼 → 所有抑制解除，其它鱼维持环境最终权重；
//  4. 有活跃区但落点在自己区外的鱼：×1/inhibit 自重抑制（默认 2，最低 1）。
//
// 「基础权重」= 鱼进入活跃区折算前的环境最终权重（wts 入参快照）；
// 「活跃权重」= 激活活跃鱼的基础权重 × 自身活跃倍率。同格多条激活活跃鱼
// 取其中最大的活跃权重作门槛（任一激活鱼比对方强就压制），休眠鱼不参与门槛。
//
// 倍率按 (水域,鱼种) 的稀有度分档逐鱼取（fish_active_boost 真源），不再取命中鱼
// 最大 temp_weight 统一乘：极其罕见×3、罕见×6、普通×12（2026-12-02 重设）。
// 库里没有该鱼种时回退该条快照的 temp_weight（兼容旧库/测试），再回退全局 boost。
func (s *Server) applyFishActiveZone(ctx context.Context, statLoc string, keys []string, wts []float64, c fishRollContext) {
	if !c.hasPos || math.IsNaN(c.x) || math.IsNaN(c.z) {
		return
	}
	zones := s.fishActiveZonesFor(ctx, statLoc)
	if len(zones) == 0 {
		return
	}
	gx, gz := int(math.Floor(c.x/fishActiveZoneCellM)), int(math.Floor(c.z/fishActiveZoneCellM))
	ck := fishActiveCellKey(gx, gz)
	p := s.activeZoneParams()

	// 进入活跃区折算前的快照：这是比较用的「基础权重」。区外自重抑制会就地
	// 改 wts，不能让它影响门槛判断（否则同一条鱼被抑制两次后更容易再被压）。
	baseWts := append([]float64(nil), wts...)

	// 第一遍：区分「区内命中」「区外自重抑制」，记录本格激活活跃鱼的最大
	// 「活跃权重」。每条命中鱼记自己的倍率（fish_active_boost 优先），不取 max 统一乘。
	inZone := map[int]bool{}
	boostByIndex := map[int]float64{}
	anyActivated := false
	maxActiveWeight := 0.0
	for i, key := range keys {
		z, ok := zones[key]
		if !ok || len(z.Cells) == 0 {
			continue
		}
		if _, hit := fishActiveCellSet(z.Cells)[ck]; hit {
			boost, _, hasBoost := s.fishActiveBoostFor(ctx, statLoc, key)
			if !hasBoost || boost <= 0 || math.IsNaN(boost) || math.IsInf(boost, 0) {
				boost = z.TempWeight // 兼容旧库/测试：回退快照倍率
			}
			if boost <= 0 || math.IsNaN(boost) || math.IsInf(boost, 0) {
				continue
			}
			inZone[i] = true
			boostByIndex[i] = boost
			if s.fishZoneActivated(ctx, key, c, p.activation) {
				anyActivated = true
				if w := baseWts[i] * boost; w > maxActiveWeight {
					maxActiveWeight = w
				}
			}
			continue
		}
		// 有活跃区但落点不在自己区内：自重抑制，与抑制是否激活无关。
		w := wts[i]
		if w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0) {
			lowered := w / p.inhibit
			if lowered < 1 {
				lowered = 1
			}
			wts[i] = lowered
		}
	}

	// 第二遍：区内鱼乘自己的倍率；其它鱼只有在「本格存在激活活跃鱼」且
	// 自身基础权重严格低于该活跃鱼的活跃权重时才被 ÷suppress。
	for i := range keys {
		w := wts[i]
		if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
			continue
		}
		if inZone[i] {
			if mul := boostByIndex[i]; mul > 0 {
				wts[i] = w * mul
			}
			continue
		}
		if anyActivated && baseWts[i] < maxActiveWeight {
			lowered := w / p.suppress
			if lowered < 1 {
				lowered = 1
			}
			wts[i] = lowered
		}
	}
}
