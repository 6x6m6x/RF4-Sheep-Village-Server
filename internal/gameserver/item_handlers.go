package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// ---------------------------------------------------------------------------
// 4/9 items/suflag
// ---------------------------------------------------------------------------

// hItemSetFlag 处理 4/9 items/suflag，对一批物品置位或清位标记。
//
// 实机抓包的形态是 [组号, flag, op]：收藏一件背包物品 = 顶层整数 [0, 1, 1]
// + 该物品 GUID。旧实现固定按两参 [flag, op] 取数，三参时把组号 0 当成了
// flag、把真正的 flag 1 当成 op，实际没有置位任何位，客户端表现为「点了收藏
// 没反应」。兼容旧形态：两个整数按 [flag, op]，一个整数按「置位」。
//
// flag 只接受 u16 范围内的已知实义位（bit1 收藏、bit16 禁删/售、bit256 钓鱼游），
// 越界位或未知位的置位请求直接拒绝并记日志。未知 GUID 或没有标记位字段的物品跳过。
// 响应为容器快照 800（rigSnapshot800）。
//
// 标记写 dbgaheblmei（pfapfdlnfbj，位1=收藏 Favorite），不能写 hgaijieklek：
// 后者是服务端状态位（复古/限量/手工/损坏），客户端的收藏星标读的是前者，
// 写进状态位就会「点了收藏但星标不亮」（字段语义见 wiregen/tables.go）。
//
// 刷新通道：写库后逐件推 4/21（删旧）+ 4/22（新树）。实测该客户端只有在物品
// 对象被重新创建时才重读收藏位：4/22 单推、4/20、800 响应的更新段、以及回 null
// 都不会刷新界面（详见下方推送处注释）。4/21 命中当前打开的物品时，客户端会
// 把详情面板当成「物件消失」收起；这个副作用已被用户明确接受（方案 2）。
func hItemSetFlag(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	guids := deepGUIDs(ctx.Tree)
	rawCount := len(guids)
	if len(guids) > 1 {
		// 同一 GUID 重复出现时只处理一次，避免 4/21+4/22 多推一轮。
		seen := make(map[string]bool, len(guids))
		uniq := guids[:0]
		for _, g := range guids {
			if !seen[g] {
				seen[g] = true
				uniq = append(uniq, g)
			}
		}
		guids = uniq
	}
	ints := treeIntsTop(ctx.Tree)
	if len(ints) > 3 {
		// 当前只观测到一组 [组号, flag, op]；多组形态没有样本，按最后一组处理
		// 并告警，避免静默把末组参数套用到全部 GUID。
		ctx.Log.Warn("4/9 参数多于一组，按最后一组处理", "ints", len(ints))
	}
	flag, op, hasFlag := itemFlagArgs(ints)
	if !hasFlag {
		return srv.rigSnapshot800(ctx), true
	}
	if !validItemMarkRequest(flag, op) {
		// 拒绝时仍回 800 快照（客户端视角成功），只保证不写库并留 Warn。
		ctx.Log.Warn("4/9 拒绝未知标记位", "flag", fmt.Sprintf("0x%x", flag), "op", op,
			"guids", len(guids))
		return srv.rigSnapshot800(ctx), true
	}
	cctx := ctx.Sess.pushCtx()
	changed := 0
	resync := 0
	pushGuids := make([]string, 0, len(guids))
	for _, g := range guids {
		row, err := srv.DB.GetItemByGUID(cctx, g)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				ctx.Log.Warn("4/9 读取物品失败", "guid", shortGUID(g), "cmd", "4/9", "err", err)
			}
			continue
		}
		if row == nil || row.UID != ctx.Sess.Userid {
			continue
		}
		fields, ferr := FieldsFromJSON(row.FieldsJSON)
		if ferr != nil {
			ctx.Log.Warn("4/9 字段解析失败", "guid", shortGUID(row.GUID), "err", ferr)
			continue
		}
		before, after, truncated, ok := setItemMarks(fields, row.WireClass, flag, op)
		if !ok {
			if after == itemMarkMask {
				ctx.Log.Warn("4/9 标记位结果为 u16 null 哨兵，拒绝写回", "guid", shortGUID(row.GUID))
			}
			continue // 该类没有标记位字段，或结果无法在线协议中表示
		}
		// 截断会改变持久化值，即使低 16 位不变也必须走写库，不能只重推。
		if before == after && !truncated {
			// 位本来就是这个值：不写库，但仍补发一轮 4/21+4/22。客户端丢帧导致
			// 界面与库失步时，再点一次即可自愈（4/9 本身幂等）。
			resync++
			pushGuids = append(pushGuids, row.GUID)
			continue
		}
		fj, jerr := FieldsToJSON(fields)
		if jerr != nil {
			ctx.Log.Warn("4/9 标记位序列化失败", "guid", shortGUID(row.GUID), "err", jerr)
			continue
		}
		if uerr := srv.DB.UpdateItemFields(cctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); uerr != nil {
			ctx.Log.Warn("4/9 标记位落库失败", "guid", shortGUID(row.GUID), "err", uerr)
			continue
		}
		if truncated {
			// 只有写库成功后才记录已截断，避免日志与库状态矛盾。
			ctx.Log.Warn("4/9 存量标记位超出 u16，已截断写回", "guid", shortGUID(row.GUID))
		}
		changed++
		pushGuids = append(pushGuids, row.GUID)
	}
	// 写库成功后逐件推「4/21 删旧 + 4/22 推新树」：这是当前唯一能让客户端
	// 重读该位的通道（依据分级见 spec Further Notes）。代价是 4/21 会让当前
	// 打开的物品面板被当成「物件消失」收起，属已知且被接受的取舍。
	pushed := 0
	for _, g := range pushGuids {
		row, err := srv.DB.GetItemByGUID(cctx, g)
		if err != nil {
			ctx.Log.Warn("4/9 推送重读物品失败", "guid", shortGUID(g), "cmd", "4/9", "err", err)
			continue
		}
		if row == nil {
			ctx.Log.Warn("4/9 推送重读物品不存在", "guid", shortGUID(g), "cmd", "4/9")
			continue
		}
		if row.UID != ctx.Sess.Userid {
			ctx.Log.Warn("4/9 推送重读物品归属不一致", "guid", shortGUID(g), "cmd", "4/9",
				"uid", row.UID, "session_uid", ctx.Sess.Userid)
			continue
		}
		tree, terr := srv.ItemToTree(cctx, row)
		if terr != nil {
			ctx.Log.Warn("4/9 构建推送物品树失败", "guid", shortGUID(row.GUID), "cmd", "4/22", "err", terr)
			continue
		}
		if tree == nil {
			ctx.Log.Warn("4/9 构建推送物品树为空", "guid", shortGUID(row.GUID), "cmd", "4/22")
			continue
		}
		del := ctx.Sess.Push(4, 21, proto.Args524(proto.GuidArr([]string{row.GUID})))
		add := ctx.Sess.Push(4, 22, proto.Args(proto.S("61"), tree))
		if del == 0 {
			ctx.Log.Warn("4/9 推送 4/21 失败", "guid", shortGUID(row.GUID), "cmd", "4/21")
		}
		if add == 0 {
			ctx.Log.Warn("4/9 推送 4/22 失败", "guid", shortGUID(row.GUID), "cmd", "4/22")
		}
		if del != 0 && add != 0 {
			pushed++
		}
	}
	ctx.Log.Info("4/9 标记", "count", rawCount, "unique", len(guids), "changed", changed, "resync", resync,
		"pushed", pushed, "flag", fmt.Sprintf("0x%x", flag), "op", op)
	return srv.rigSnapshot800(ctx), true
}

// 物品标记位（dbgaheblmei / pfapfdlnfbj）是 u16 枚举，已知实义位：
// bit1 收藏星标、bit16 禁用删除/出售（解锁钥匙）、bit256 钓鱼游临时物品。
const (
	itemMarkFavorite = uint64(1)
	itemMarkNoDelete = uint64(1 << 4)
	itemMarkTrip     = uint64(1 << 8)
	itemMarkMask     = uint64(0xFFFF)
	itemMarkAllowed  = itemMarkFavorite | itemMarkNoDelete | itemMarkTrip
)

// validItemMarkRequest 校验 4/9 的 flag/op：置位只允许已知实义位；
// 清位仍须处于 u16 范围，但不受已知位白名单限制（清位不会引入新状态）。
func validItemMarkRequest(flag, op uint64) bool {
	if flag&^itemMarkMask != 0 {
		return false
	}
	return op == 0 || flag&^itemMarkAllowed == 0
}

// itemFlagArgs 从 4/9 顶层整数取 [组号, flag, op]。多组整数按末组处理
// （调用方已记告警）。只收集顶层整数：物品树里的 obj 字段号不能参与定位。
func itemFlagArgs(ints []uint64) (flag, op uint64, ok bool) {
	switch {
	case len(ints) >= 3:
		return ints[len(ints)-2], ints[len(ints)-1], true
	case len(ints) == 2:
		return ints[0], ints[1], true
	case len(ints) == 1:
		return ints[0], 1, true
	}
	return 0, 0, false
}

// treeIntsTop 只收集 args 顶层的整数，不深入 obj / 数组。
func treeIntsTop(v *proto.Value) []uint64 {
	if v == nil || (v.Kind != proto.KindArgs && v.Kind != proto.KindValList) {
		return nil
	}
	out := make([]uint64, 0, len(v.Items))
	for _, it := range v.Items {
		if it != nil && (it.Kind == proto.KindU32 || it.Kind == proto.KindU64) {
			out = append(out, it.Num)
		}
	}
	return out
}

// setItemMarks 在 fields 上按 flag/op 置位或清位物品标记位（dbgaheblmei）。
// 返回改动前后的位值；该类没有标记位字段、flag 不合法或结果为 0xFFFF
// null 哨兵时 ok=false，且不修改 fields。
// 存量值里的越界脏位（≥0x10000）写回时按 u16 截断，truncated 为 true。
func setItemMarks(fields []proto.Field, class string, flag, op uint64) (before, after uint64, truncated, ok bool) {
	idx := fieldIdxByCS(class, csItemMarks)
	if idx < 0 || idx >= len(fields) {
		return 0, 0, false, false
	}
	if !validItemMarkRequest(flag, op) {
		return 0, 0, false, false
	}
	raw := u64Of(fields[idx].Num)
	before = raw & itemMarkMask
	truncated = raw&^itemMarkMask != 0
	if op != 0 {
		after = (before | flag) & itemMarkMask
	} else {
		after = before &^ flag
	}
	if after == itemMarkMask {
		return before, after, truncated, false
	}
	fields[idx].Num = ptrU64(after)
	return before, after, truncated, true
}

// ---------------------------------------------------------------------------
// 4/10 items/set_slot
// ---------------------------------------------------------------------------

// paperMapWireClass 是纸地图类的 wire_class（category 40 / type_id 143）。
// 逆向证实（dbojlbebaca_plphdfehkjl @ 0x1807B60A0）其 field0
// hpekgbnedon 承载小地图缩放档位：客户端冷启动从该字段恢复到 +0x78。
// 全部纸地图（papermap_* 19 种）共用此类，故按 wire_class 动态识别，
// 不写死任何单一地图的 GUID。
const paperMapWireClass = "dbojlbebaca"

// 缩放档位边界与客户端一致（ldofdbjkfjg: clamp [50,500]，步长 10）。
const (
	minimapZoomMin = 50
	minimapZoomMax = 500
)

// hItemSetSlot 处理 4/10 items/set_slot，将物品绑定到指定容器格位。
// 请求参数顺序为 [容器号, 物品 GUID, 槽位]。
//
// 同一槽位的原占用物品会被解绑回背包未指派格。目标物品同时更新
// item.container、item.slot 和 container_slot 绑定。该命令不返回响应。
//
// 例外：纸地图（dbojlbebaca）在 container=0 时，第三个参数是小地图
// 缩放档位而非槽位，改写 wire field0；其它容器下仍按放槽绑定处理。
func hItemSetSlot(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	ints := treeIntsDeep(ctx.Tree)
	guids := deepGUIDs(ctx.Tree)
	container, slot := int64(0), int64(0)
	if len(ints) > 0 {
		container = int64(ints[0])
	}
	if len(ints) > 1 {
		slot = int64(ints[1])
	}
	if len(guids) == 0 {
		return nil, true // GUID 为空时直接忽略
	}
	guid := guids[0]
	cctx := ctx.Sess.pushCtx()
	row, err := srv.DB.GetItemByGUID(cctx, guid)
	if err != nil || row == nil || row.UID != ctx.Sess.Userid {
		ctx.Log.Info("4/10 物品不存在，忽略", "guid", shortGUID(guid))
		return nil, true
	}
	// 纸地图 + container=0 是缩放上报的实证形态：两份 pcap 的 4/10 均为
	// [0, guid, scale]，首参来自设置对象 +0x14（恒为 0）。据此分流，
	// 非 0 容器的纸地图 4/10 仍是放槽请求，保留原绑定语义。
	if row.WireClass == paperMapWireClass && container == 0 {
		// 缩放档位缺失时按约定忽略，不写库、不落到放槽逻辑（否则会
		// 把 container=0/slot=0 的无效绑定写进 container_slot）。
		if len(ints) < 2 {
			ctx.Log.Info("4/10 纸地图缩放上报参数不足，忽略", "guid", shortGUID(guid))
			return nil, true
		}
		// 客户端冷启动从 wire field0 读回缩放，故写 field0 而非 slot 列。
		return srv.setPaperMapZoom(ctx, cctx, row, int64(ints[1]))
	}
	cname := containerEnumName(uint64(container))
	// 格位绑定、原占用者解绑和物品位置必须同事务。container_slot.guid
	// 有 UNIQUE 约束，因此先删除目标物品的旧绑定再插入新绑定。
	tx, err := srv.DB.SQL.BeginTx(cctx, nil)
	if err != nil {
		ctx.Log.Warn("4/10 开启事务失败", "err", err)
		return nil, true
	}
	defer func() { _ = tx.Rollback() }()
	var prev string
	if err := tx.QueryRowContext(cctx,
		`SELECT COALESCE(guid,'') FROM container_slot WHERE uid=? AND container=? AND slot=?`,
		ctx.Sess.Userid, container, slot).Scan(&prev); err == nil && prev != "" && prev != guid {
		if _, err := tx.ExecContext(cctx,
			`UPDATE item SET container='backpack', slot=0 WHERE uid=? AND guid=?`,
			ctx.Sess.Userid, prev); err != nil {
			ctx.Log.Warn("4/10 解绑旧占用者失败", "err", err)
			return nil, true
		}
	}
	if _, err := tx.ExecContext(cctx,
		`DELETE FROM container_slot WHERE uid=? AND guid=?`, ctx.Sess.Userid, guid); err != nil {
		ctx.Log.Warn("4/10 清理物品旧格位失败", "err", err)
		return nil, true
	}
	if _, err := tx.ExecContext(cctx, `
		INSERT INTO container_slot(uid, container, slot, guid) VALUES(?,?,?,?)
		ON CONFLICT (uid, container, slot) DO UPDATE SET guid=?`,
		ctx.Sess.Userid, container, slot, guid, guid); err != nil {
		ctx.Log.Warn("4/10 绑定落库失败", "err", err)
		return nil, true
	}
	if _, err := tx.ExecContext(cctx,
		`UPDATE item SET container=?, slot=? WHERE uid=? AND guid=?`, cname, slot, ctx.Sess.Userid, guid); err != nil {
		ctx.Log.Warn("4/10 更新物品位置失败", "err", err)
		return nil, true
	}
	if err := tx.Commit(); err != nil {
		ctx.Log.Warn("4/10 提交事务失败", "err", err)
		return nil, true
	}
	ctx.Log.Info("4/10 绑定", "guid", shortGUID(guid), "container", container, "slot", slot)
	return nil, true // fire-and-forget，不返回响应
}

// setPaperMapZoom 把客户端上报的小地图缩放档位写入纸地图的 wire field0
// （hpekgbnedon）。客户端冷启动从该字段读回并 clamp 到 ldofdbjkfjg+0x78，
// 从而实现跨会话持久化。流程照抄 quivertip 的改字段落库模式。
// 该命令 fire-and-forget，不返回响应。
func (s *Server) setPaperMapZoom(ctx *Ctx, cctx context.Context, row *store.Item, raw int64) ([]byte, bool) {
	scale := raw
	if scale < minimapZoomMin {
		scale = minimapZoomMin
	} else if scale > minimapZoomMax {
		scale = minimapZoomMax
	}
	// 客户端档位为 10 的倍数，对齐到最近档，避免落库非整档值。
	scale = ((scale + 5) / 10) * 10
	if scale < minimapZoomMin {
		scale = minimapZoomMin
	} else if scale > minimapZoomMax {
		scale = minimapZoomMax
	}

	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		ctx.Log.Warn("4/10 缩放：字段快照解析失败", "err", err)
		return nil, true
	}
	if len(fields) < len(wiregen.ClassOps[row.WireClass]) {
		fields = alignFieldsToOps(row, fields)
	}
	idx := fieldIdxByCS(row.WireClass, "hpekgbnedon")
	if idx < 0 || idx >= len(fields) {
		ctx.Log.Warn("4/10 缩放：纸地图无 field0(hpekgbnedon)", "class", row.WireClass, "idx", idx)
		return nil, true
	}
	fields[idx].Op = "u32"
	fields[idx].Num = ptrU64(uint64(scale))
	bumpCreatedTicks(fields, row.WireClass)
	fj, err := FieldsToJSON(fields)
	if err != nil {
		ctx.Log.Warn("4/10 缩放：字段快照序列化失败", "err", err)
		return nil, true
	}
	if err := s.DB.UpdateItemFields(cctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
		ctx.Log.Warn("4/10 缩放：落库失败", "err", err)
		return nil, true
	}
	ctx.Log.Info("4/10 小地图缩放已持久化", "guid", shortGUID(row.GUID), "scale", scale)
	return nil, true // fire-and-forget
}
