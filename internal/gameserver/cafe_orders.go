package gameserver

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// cafeScene 将咖啡厅场景绑定到自己的水域，不能回退到玩家当前水域。
func (s *Server) cafeScene(ctx context.Context, uid int64, tree *proto.Value) (scene, level string) {
	if tree != nil {
		if a := tree.ArgItem(0); a != nil && a.Str != nil {
			scene = strings.TrimSpace(*a.Str)
		}
	}
	if scene == "" {
		level = s.currentLevel(uid)
		if level == "" {
			level = spawnLevelKey
		}
		scene = level
	}
	if strings.HasPrefix(scene, "fmarket_") || strings.HasPrefix(scene, "fishmarket_") || strings.HasPrefix(scene, "level_") {
		parts := strings.Split(scene, "_")
		if len(parts) > 1 {
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 && n < 1000 {
				level = s.DB.ResolveLevelKey(ctx, fmt.Sprintf("loc%d_01", n))
				if level == "" {
					defs, _ := loadMapDefs()
					for key := range defs {
						if strings.HasPrefix(key, fmt.Sprintf("level_%03d_", n)) {
							level = key
							break
						}
					}
				}
			} else {
				// fishmarket_volhov / fishmarket_sura：少数水域的咖啡厅场景名
				// 带河名后缀而非编号（2026-11-29 实机 20/3 抓包），数字解析
				// 失败时按地图键中的河名片段兜底；否则 level 留空、订单静默
				// 为空且无任何日志。
				level = cafeLevelByNameFragment(parts[1])
			}
		}
	} else {
		level = s.DB.ResolveLevelKey(ctx, scene)
	}
	if level == "" {
		return "", ""
	}
	// 同一水域不同入口共享订单，避免换入口重复领取。
	return level, level
}

func cafeRandom(key string) *rand.Rand {
	h := sha256.Sum256([]byte(key))
	return rand.New(rand.NewSource(int64(binary.LittleEndian.Uint64(h[:8]))))
}

// cafeLevelByNameFragment 按场景名尾段在地图键里找河名匹配："volhov" →
// level_005_volhov、"sura" → level_008_sura_river。段级匹配（"_frag_" 或
// 尾部 "_frag"）避免短片段误命中；排序保证多命中时结果确定。
func cafeLevelByNameFragment(frag string) string {
	frag = strings.ToLower(strings.TrimSpace(frag))
	if frag == "" {
		return ""
	}
	defs, _ := loadMapDefs()
	keys := make([]string, 0, len(defs))
	for key := range defs {
		lk := strings.ToLower(key)
		if strings.Contains(lk, "_"+frag+"_") || strings.HasSuffix(lk, "_"+frag) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return keys[0]
}

// cafeTemplates 优先从预生成候选池产出订单（我方金币梯度定价 + 按水域黑名单过滤）；
// 池未生成时才回退旧逻辑，保证迁移期可用。
// 注意：calibratedCafeTemplates 是上游价格逻辑（无黑名单、另一套定价），
// 我方定稿要求候选池优先，禁止直接改回只调它，否则黑名单失效、价格异常。
func (s *Server) cafeTemplates(ctx context.Context, level string, now int64) ([]store.CafeOrderTemplate, error) {
	tpls, err := s.cafeTemplatesFromPool(ctx, level, now)
	if err != nil {
		return nil, err
	}
	if len(tpls) > 0 {
		return tpls, nil
	}
	return s.calibratedCafeTemplates(ctx, level, now)
}

func hCafeLots(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	cctx := ctx.Sess.pushCtx()
	scene, level := srv.cafeScene(cctx, ctx.Sess.Userid, ctx.Tree)
	out := proto.Args(proto.S("110"))
	if scene != "" {
		now := time.Now().Unix()
		templates, err := srv.cafeTemplates(cctx, level, now)
		if err != nil {
			ctx.Log.Warn("咖啡厅生成订单失败", "err", err)
			return nil, false
		}
		if len(templates) == 0 {
			body, err := proto.EncodeValue(out, ctx.Sess.Table())
			return body, err == nil
		}
		orders, err := srv.DB.GetCafeOrders(cctx, ctx.Sess.Userid, scene, level, now, 3600, templates)
		if err != nil {
			ctx.Log.Warn("咖啡厅读取订单失败", "err", err)
			return nil, false
		}
		for _, o := range orders {
			completed := uint32(0)
			if o.Completed {
				completed = 1
			}
			out.Items = append(out.Items, wiregen.MustMakeObj("jbfajcjlfek", map[int]*proto.Value{
				0: proto.Guid(o.ID), 1: proto.StrVal(o.Level), 2: proto.U64(uint64(o.ExpiresAt+11644473600) * 10000000),
				3: proto.U32(completed), 4: proto.StrVal(o.Species), 5: proto.U32(uint32(o.OfferSize)),
				6: proto.U32(proto.F32Bits(float32(o.MinWeightG) / 1000)), 7: proto.U32(uint32(o.Quantity)), 8: proto.U64(uint64(o.RewardCents)),
			}))
		}
	}
	body, err := proto.EncodeValue(out, ctx.Sess.Table())
	return body, err == nil
}

// pushCafeLots 重推 20/3 订单列表：面板上的「已完成/数量」读的是这份列表
// 的 jbfajcjlfek.f3，交单后只推 2/1（银币）和 4/21（移除鱼）时客户端仍持
// 交单前的旧快照，玩家看到的已完成数量不会变化（上游 PR703）。
func pushCafeLots(ctx *Ctx) {
	if body, ok := hCafeLots(ctx); ok {
		ctx.Sess.PushRaw(20, 3, body)
	}
}

func hCafeSubmit(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	cctx := ctx.Sess.pushCtx()
	scene, _ := srv.cafeScene(cctx, ctx.Sess.Userid, ctx.Tree)
	if scene == "" || ctx.Tree == nil || ctx.Tree.ArgItem(1) == nil || ctx.Tree.ArgItem(2) == nil || ctx.Tree.ArgItem(2).Kind != proto.KindGuidArr {
		return encodeMarketSellOfferResult(ctx, 0, 1)
	}
	// 保留重复GUID交给事务校验，不能去重后冒充有效交付。
	guids := deepGUIDs(ctx.Tree.ArgItem(2))
	res, err := srv.DB.SubmitCafeOrder(cctx, ctx.Sess.Userid, scene, ctx.Tree.ArgItem(1).GuidHex(), guids, time.Now().Unix())
	if err != nil {
		ctx.Log.Warn("咖啡厅交鱼失败", "err", err)
		return encodeMarketSellOfferResult(ctx, 0, 1)
	}
	if !res.Replayed {
		st := srv.stateFor(ctx.Sess.Userid)
		st.mu.Lock()
		kept := st.Keepnet[:0]
		for _, k := range st.Keepnet {
			if !containsGUID(res.RemovedGUIDs, k.FishGUID) {
				kept = append(kept, k)
			}
		}
		st.Keepnet = kept
		st.mu.Unlock()
		ctx.Sess.Push2_1()
		ctx.Sess.Push4_21(res.RemovedGUIDs)
	}
	// 交单成功后（含回执重放）重推订单列表，刷新面板上的已完成数量。
	pushCafeLots(ctx)
	return encodeMarketSellOfferResult(ctx, res.RewardCents, 0)
}
