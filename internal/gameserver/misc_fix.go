package gameserver

// 补充基础注册之外的一组协议命令：物品状态位与格位、玩家档案、公聊和容器枚举。
//
// 这些处理器通过 init 和 RegisterExtra 注册。扩展注册先执行，内建注册随后覆盖
// 相同命令，因此这里只负责补齐缺失的处理。

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func init() {
	RegisterExtra(func(d *Dispatch) {
		d.Register(4, 9, hItemSetFlag)
		d.Register(4, 10, hItemSetSlot)
		d.Register(3, 20, hChangeName)
		d.Register(3, 21, hChangeRegion)
		d.Register(3, 23, hVerifyEmail)
		d.Register(24, 10, hSocialPublic)
		d.Register(24, 1, hSocialMove)
		d.Register(24, 2, hSocialCurrent)
		d.Register(24, 3, hSocialCurrent)
	})
}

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
				ctx.Log.Warn("4/9 读取物品失败", "guid", guidShort(g), "cmd", "4/9", "err", err)
			}
			continue
		}
		if row == nil || row.UID != ctx.Sess.Userid {
			continue
		}
		fields, ferr := FieldsFromJSON(row.FieldsJSON)
		if ferr != nil {
			ctx.Log.Warn("4/9 字段解析失败", "guid", guidShort(row.GUID), "err", ferr)
			continue
		}
		before, after, truncated, ok := setItemMarks(fields, row.WireClass, flag, op)
		if !ok {
			if after == itemMarkMask {
				ctx.Log.Warn("4/9 标记位结果为 u16 null 哨兵，拒绝写回", "guid", guidShort(row.GUID))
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
			ctx.Log.Warn("4/9 标记位序列化失败", "guid", guidShort(row.GUID), "err", jerr)
			continue
		}
		if uerr := srv.DB.UpdateItemFields(cctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); uerr != nil {
			ctx.Log.Warn("4/9 标记位落库失败", "guid", guidShort(row.GUID), "err", uerr)
			continue
		}
		if truncated {
			// 只有写库成功后才记录已截断，避免日志与库状态矛盾。
			ctx.Log.Warn("4/9 存量标记位超出 u16，已截断写回", "guid", guidShort(row.GUID))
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
			ctx.Log.Warn("4/9 推送重读物品失败", "guid", guidShort(g), "cmd", "4/9", "err", err)
			continue
		}
		if row == nil {
			ctx.Log.Warn("4/9 推送重读物品不存在", "guid", guidShort(g), "cmd", "4/9")
			continue
		}
		if row.UID != ctx.Sess.Userid {
			ctx.Log.Warn("4/9 推送重读物品归属不一致", "guid", guidShort(g), "cmd", "4/9",
				"uid", row.UID, "session_uid", ctx.Sess.Userid)
			continue
		}
		tree, terr := srv.ItemToTree(cctx, row)
		if terr != nil {
			ctx.Log.Warn("4/9 构建推送物品树失败", "guid", guidShort(row.GUID), "cmd", "4/22", "err", terr)
			continue
		}
		if tree == nil {
			ctx.Log.Warn("4/9 构建推送物品树为空", "guid", guidShort(row.GUID), "cmd", "4/22")
			continue
		}
		del := ctx.Sess.Push(4, 21, proto.Args524(proto.GuidArr([]string{row.GUID})))
		add := ctx.Sess.Push(4, 22, proto.Args(proto.S("61"), tree))
		if del == 0 {
			ctx.Log.Warn("4/9 推送 4/21 失败", "guid", guidShort(row.GUID), "cmd", "4/21")
		}
		if add == 0 {
			ctx.Log.Warn("4/9 推送 4/22 失败", "guid", guidShort(row.GUID), "cmd", "4/22")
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
		ctx.Log.Info("4/10 物品不存在，忽略", "guid", guidShort(guid))
		return nil, true
	}
	// 纸地图 + container=0 是缩放上报的实证形态：两份 pcap 的 4/10 均为
	// [0, guid, scale]，首参来自设置对象 +0x14（恒为 0）。据此分流，
	// 非 0 容器的纸地图 4/10 仍是放槽请求，保留原绑定语义。
	if row.WireClass == paperMapWireClass && container == 0 {
		// 缩放档位缺失时按约定忽略，不写库、不落到放槽逻辑（否则会
		// 把 container=0/slot=0 的无效绑定写进 container_slot）。
		if len(ints) < 2 {
			ctx.Log.Info("4/10 纸地图缩放上报参数不足，忽略", "guid", guidShort(guid))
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
	ctx.Log.Info("4/10 绑定", "guid", guidShort(guid), "container", container, "slot", slot)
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
	ctx.Log.Info("4/10 小地图缩放已持久化", "guid", guidShort(row.GUID), "scale", scale)
	return nil, true // fire-and-forget
}

func guidShort(g string) string {
	if len(g) > 8 {
		return g[:8]
	}
	return g
}

// ---------------------------------------------------------------------------
// 3/20 change_name / 3/21 change_region / 3/23 邮箱验证码
// ---------------------------------------------------------------------------

// hChangeName 处理 3/20 改名：读取首个非空字符串，写入 profile，
// 然后返回数据库中的完整档案 307。空名称交给兜底链。
func hChangeName(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	name := argFirstStr(ctx.Tree)
	if name == "" {
		return nil, false // 交给兜底链
	}
	cctx := ctx.Sess.pushCtx()
	if _, err := srv.DB.SQL.ExecContext(cctx,
		`UPDATE profile SET name=?, updated_ts=? WHERE uid=?`,
		name, float64(time.Now().Unix()), ctx.Sess.Userid); err != nil {
		ctx.Log.Warn("3/20 改名落库失败", "err", err)
		return nil, false
	}
	ctx.Log.Info("3/20 改名", "name", name)
	return replyProfile307(ctx)
}

// hChangeRegion 处理 3/21 换区：读取首个非空字符串或整数作为区域，
// 以字符串形式写入 profile，然后返回完整档案 307。无参数时仅返回当前档案。
func hChangeRegion(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	if region, has := argFirstStrOrInt(ctx.Tree); has {
		if _, err := srv.DB.SQL.ExecContext(ctx.Sess.pushCtx(),
			`UPDATE profile SET region=?, updated_ts=? WHERE uid=?`,
			region, float64(time.Now().Unix()), ctx.Sess.Userid); err != nil {
			ctx.Log.Warn("3/21 换区落库失败", "err", err)
		} else {
			ctx.Log.Info("3/21 换区", "region", region)
		}
	}
	return replyProfile307(ctx)
}

// hVerifyEmail 处理 3/23 邮箱验证。请求为 [token, code]。
//
// 当前没有验证码校验依据，因此接受任意提交。处理器把 3/22 保存在
// email_pending 中的邮箱写入 profile，清除挂起状态，设置 email_verified，
// 并返回数据库中的完整档案 307。
func hVerifyEmail(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	strs := argStringsTop(ctx.Tree)
	token, code := "", ""
	if len(strs) > 0 {
		token = strs[0]
	}
	if len(strs) > 1 {
		code = strs[1]
	}
	// 邮箱来自 3/22 写入的 email_pending，支持 map 和裸字符串两种形态。
	// 没有挂起邮箱时仍返回当前档案，保持重复请求幂等。
	email := ""
	if v, ok := ctx.Sess.GetState("email_pending"); ok && v != nil {
		switch t := v.(type) {
		case map[string]any:
			if s, isStr := t["email"].(string); isStr {
				email = s
			}
		case string:
			email = t
		}
	}
	cctx := ctx.Sess.pushCtx()
	if email != "" {
		if _, err := srv.DB.SQL.ExecContext(cctx,
			`UPDATE profile SET email=?, updated_ts=? WHERE uid=?`,
			email, float64(time.Now().Unix()), ctx.Sess.Userid); err != nil {
			ctx.Log.Warn("3/23 邮箱落库失败", "err", err)
		}
	}
	ctx.Sess.SetState("email_pending", nil) // 清除挂起邮箱
	ctx.Sess.SetState("email_verified", true)
	ctx.Log.Info("3/23 邮箱验证 -> 回档案", "token", token, "hasCode", code != "")
	return replyProfile307(ctx)
}

// replyProfile307 构造并返回数据库中的完整档案 307，供 3/20、3/21、3/23 共用。
func replyProfile307(ctx *Ctx) ([]byte, bool) {
	tree, err := ctx.Sess.Srv.BuildProfile307W(ctx.Sess.pushCtx(), ctx.Sess.Userid,
		ctx.Sess.Srv.profileClockBase(ctx.Sess.pushCtx(), ctx.Sess.Userid))
	if err != nil {
		ctx.Log.Warn("307 构造失败", "err", err)
		return nil, false
	}
	body, err := proto.EncodeValue(tree, ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}

// ---------------------------------------------------------------------------
// 24/10 social/public 公聊回显
// ---------------------------------------------------------------------------

// chatChannel 表示聊天频道。
type chatChannel struct {
	Name      string
	Display   string
	Region    string
	Users     int64
	Private   bool
	ChannelID uint32
}

// sessChannel 读取会话当前频道；没有记录时返回默认频道 nav1_03[CN]。
// 状态值支持 map 形态，便于后续切换频道功能复用。
func sessChannel(sess *Session) chatChannel {
	def := chatChannel{
		Name:      defaultChatChannelName,
		Display:   mainChannelDisplay(defaultChatChannelName, defaultChatChannelRegion),
		Region:    defaultChatChannelRegion,
		Users:     1,
		ChannelID: defaultChatChannelID,
	}
	if v, ok := sess.GetState("channel"); ok {
		if m, isMap := v.(map[string]any); isMap {
			ch := def
			if s, isStr := m["name"].(string); isStr && s != "" {
				ch.Name = s
			}
			if s, isStr := m["display"].(string); isStr && s != "" {
				ch.Display = s
			}
			if s, isStr := m["region"].(string); isStr && s != "" {
				ch.Region = s
			}
			if n, isNum := m["users"].(int64); isNum && n > 0 {
				ch.Users = n
			}
			if b, isBool := m["private"].(bool); isBool {
				ch.Private = b
			}
			if n, isNum := m["channelID"].(uint32); isNum {
				ch.ChannelID = n
			}
			// 主频道 id 归一化：客户端列表用快照 nav19_01[CN]，历史默认是
			// nav1_03；同一逻辑频道必须落到同一个 key，否则公聊会互相收不到。
			ch.Name = normalizeChatChannelName(ch.Name)
			return ch
		}
	}
	def.Name = normalizeChatChannelName(def.Name)
	return def
}

// buildChatEchoPush 构造 24/27 公聊回显推送，合同形状为 [obj:401, str, u32]：
//
//	args[0] = 401 lfbdbaffeai{f0 消息类型(0=玩家发言 CHAT_KIND_SAY), f1 文本,
//	          f2 发送者 uid, f3 FILETIME, f4 KV 参数(null)}
//	args[1] = locationId (empty for compatibility; recipients are scoped server-side)
//	args[2] = 频道在线人数
func buildChatEchoPush(loc, msg string, uid uint64, users uint32) *proto.Value {
	return buildChatEchoPushKind(0, loc, msg, uid, users)
}

// formatAdminSystemChat 系统消息末尾附加全角空格+5星（管理员样式）。
func formatAdminSystemChat(msg string) string {
	return msg + "　*****"
}

// buildChatEchoPushKind 与 buildChatEchoPush 相同，但可指定 401.f0 消息类型。
// ★ 玩家发言只能用 0/1/2：其它 kind 是官方钓获播报模板（如 25=超级稀有鱼{0},{1}、
//
//	26=稀有鱼{0},{1}），会把玩家发言渲染成固定模板文本，故禁用。
//	0=普通、1=id带中括号、2=管理员同款黄（id被客户端掩码成 *****）。
func buildChatEchoPushKind(kind int, loc, msg string, uid uint64, users uint32) *proto.Value {
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(uint32(kind)),
		1: proto.StrVal(msg),
		2: proto.U32(uint32(uid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Null(),
	})
	return proto.Args524(msgObj, proto.StrVal(loc), proto.U32(users))
}

// pushSystemChat 经聊天推送通道发送一条系统提示。
// 默认走已验证的公聊回显（24/27，kind=0）；管理面板可调 tunables 探测
// 客户端的其他聊天通道与消息类型（约 30s 热生效）：
//
//	fish_tv_channel  27..31（24/27..31 是客户端接受的聊天推送族）
//	fish_tv_kind     401.f0 消息类型（0=玩家发言，其余待探测，可能有颜色）
func (s *Session) pushSystemChat(text string) {
	if s == nil || s.closed.Load() {
		return
	}
	channel := int(s.Srv.tunableF("fish_tv_channel", 27))
	kind := int(s.Srv.tunableF("fish_tv_kind", 0))
	s.pushChatProbe(channel, kind, text, nil)
}

// pushChatProbe 经指定聊天推送通道/消息类型发送文本。
// 28..31 的载荷形状官服未抓样（合同通配），按 [消息, 频道名] / [消息]
// 试探；无效组合客户端直接忽略。kv 非空时作为 401.f4 模板参数（kind=3
// 的钓获播报模板：键1=鱼种key 键2=重量 键6=榜单类型）。
func (s *Session) pushChatProbe(channel, kind int, text string, kv *proto.Value) {
	s.pushChatProbeAs(channel, kind, 0, text, kv)
}

// pushChatProbeAs 与 pushChatProbe 相同，但可指定这条消息在客户端显示的
// 发送者 uid（0 表示会话本人）。跨会话播报必须显式指定发送者，否则别人的
// 客户端会把播报显示成“自己发的”。
func (s *Session) pushChatProbeAs(channel, kind int, fromUID uint32, text string, kv *proto.Value) {
	if s == nil || s.closed.Load() {
		return
	}
	f2 := fromUID
	if f2 == 0 {
		f2 = uint32(s.Userid)
	}
	// 探测专用外层覆盖：str 槽默认频道名、u32 槽默认人数。
	outerStr := ""
	outerU32 := uint32(0)
	haveOuter := false
	outerEmpty := false
	switch kind {
	case -26: // 探测专用：重量裸值放 f2
		kind = 26
		f2 = 7777
	case -27: // 探测专用：重量按 f32 位模式放 f2
		kind = 26
		f2 = proto.F32Bits(7777)
	case -28: // 探测专用：等级按 f32 位模式放 f2（k00"达到X级别"）
		kind = 0
		f2 = proto.F32Bits(34)
	case -29: // 外层=鱼名(中文)+重量f32位
		kind, outerStr, outerU32, haveOuter = 26, "丁鱵", proto.F32Bits(7777), true
	case -30: // 外层=鱼名(key)+重量f32位
		kind, outerStr, outerU32, haveOuter = 26, "g_tench", proto.F32Bits(7777), true
	case -31: // k03 普通钓获：外层=鱼名(中文)+重量f32位
		kind, outerStr, outerU32, haveOuter = 3, "丁鱵", proto.F32Bits(7777), true
	case -32: // 外层=频道名+重量f32位（str 保持合法频道名）
		kind, outerU32, haveOuter = 26, proto.F32Bits(7777), true
	case -33: // 外层=频道名+重量裸值
		kind, outerU32, haveOuter = 26, 7777, true
	case -34: // f1=重量数字文本，k26 奖杯模板
		kind = 26
	case -35: // f1=重量数字文本，k25 稀有奖杯（蓝冠）模板
		kind = 25
	case -36: // f1=重量数字文本，k03 普通钓获模板
		kind = 3
	case -37: // 探测专用：外层 locationId 传空串。客户端 ibopligjjbo.peilhchjenn
		// 对 locationId 与当前频道名做严格相等校验，仅空串无条件放行
		// （反编译 Assembly-CSharp/ibopligjjbo.cs 2026-11-04 核对）。
		kind = 0
		outerStr, outerU32, haveOuter, outerEmpty = "", 0, true, true
	}
	ch := sessChannel(s)
	users := ch.Users
	if users < 1 {
		users = 1
	}
	f4 := proto.Null()
	if kv != nil {
		f4 = kv
	}
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(uint32(kind)),
		1: proto.StrVal(text),
		2: proto.U32(f2),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: f4,
	})
	switch channel {
	case 28, 29:
		// 形状未抓样（合同为通配）：按 [消息, 频道名] 试探。
		s.Push(24, uint8(channel), proto.Args524(msgObj, proto.StrVal(ch.Name)))
	case 30, 31:
		s.Push(24, uint8(channel), proto.Args524(msgObj))
	default: // 27 及一切未知值回退到公聊回显形状
		// 外层 locationId 必须与客户端当前频道的名字严格相等才会被接受
		// （Assembly-CSharp ibopligjjbo.peilhchjenn 实证，2026-11-04 面板
		// 通道测试 D2/E2 对照确认）；我们无法保证 sessChannel 与客户端
		// 当前标签页一致，统一发空串——客户端对空串无条件放行，消息
		// 落进玩家当前打开的频道。
		str2 := proto.StrVal("")
		u3 := proto.U32(uint32(users))
		if haveOuter {
			if outerStr != "" || outerEmpty {
				str2 = proto.StrVal(outerStr)
			}
			u3 = proto.U32(outerU32)
		}
		s.Push(24, 27, proto.Args524(msgObj, str2, u3))
	}
}

// pushLevelUpChat announces the final attained level to the player's current zone.
// A normal chat message uses the actor UID for the client's author prefix.
func (s *Session) pushLevelUpChat(level int64) {
	if s == nil || s.Srv == nil || s.closed.Load() || level < 2 {
		return
	}
	// The native SAY renderer adds the author's name from f2.
	text := fmt.Sprintf(s.Srv.chatText(msgPlayerLevelUp), level)
	levelKey := s.Srv.currentLevel(s.Userid)
	channel := sessChannel(s).Name
	peers := s.Srv.locationPeers(levelKey, channel)
	if len(peers) == 0 && !s.Closed() {
		peers = append(peers, s)
	}
	body := buildChatEchoPush("", text, uint64(s.Userid), locationPlayerCount(peers))
	for _, peer := range peers {
		peer.queueLocationPush(levelKey, channel, 27, body)
	}
}

// pushChatRaw 绕过推送形状守卫的探测通道：参数可能在外层 args 里
// （24/27 合同只登记了 [401, 频道名, 人数]，官方钓获播报可能带第 4 项）。
// variant: 101=24/27+[401,loc,users,KV×3]  102=24/28+[401,KV×3]
//
//	103=24/30+[401,KV×3]            104=24/27+[401,loc,users,DICT]
//	105=24/29+[401,KV×3]            106=24/31+[401,KV×3]
func (s *Session) pushChatRaw(variant, kind int, text string) {
	if s == nil || s.closed.Load() {
		return
	}
	ch := sessChannel(s)
	users := ch.Users
	if users < 1 {
		users = 1
	}
	k1, k2, k6 := "1", "2", "6"
	v1, v2, v6 := "g_tench", "7777", "0"
	kvs := []*proto.Value{
		proto.KV(&k1, &v1), proto.KV(&k2, &v2), proto.KV(&k6, &v6),
	}
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(uint32(kind)),
		1: proto.StrVal(text),
		2: proto.U32(uint32(s.Userid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Null(),
	})
	kvArr := &proto.Value{Kind: proto.KindArray, Items: kvs}
	kvDict := proto.DictOf("",
		proto.Pair{K: &k1, V: proto.StrVal(v1)},
		proto.Pair{K: &k2, V: proto.StrVal(v2)},
		proto.Pair{K: &k6, V: proto.StrVal(v6)},
	)
	var body *proto.Value
	switch variant {
	case 101:
		body = proto.Args524(msgObj, proto.StrVal(ch.Name), proto.U32(uint32(users)), kvArr)
	case 104:
		body = proto.Args524(msgObj, proto.StrVal(ch.Name), proto.U32(uint32(users)), kvDict)
	case 102, 105, 103, 106:
		body = proto.Args524(msgObj, kvArr)
	default:
		return
	}
	bodyBytes, err := proto.EncodeValue(body, s.Srv.Table())
	if err != nil {
		return
	}
	sub := uint8(27)
	switch variant {
	case 102:
		sub = 28
	case 103:
		sub = 30
	case 105:
		sub = 29
	case 106:
		sub = 31
	}
	s.PushRaw(24, sub, bodyBytes)
}

// fishTVKv 构造 401.f4 的鱼名和重量参数。
// 容器为 [0x03][1B len "135"][u16 count][元素...]，类型名是 wiregen typeid
// 400 的十进制字符串 "135"；元素带 typed 对象头 [0x01][u32le 400]。
// 键1 = 展示文本（0x14 短字符串，中文鱼名）、键2 = 重量（0x0D u32，
// 客户端按克/公斤显示）。客户端 4.0.25034 实机验证可渲染且连接稳定。
func fishTVKv(text string, weightG int64) *proto.Value {
	if text == "" {
		text = "g_tench"
	}
	if weightG < 0 {
		weightG = 0
	}
	head := append([]byte{}, fishKVElem(1, 0, true)[:5]...) // [0x01][u32le 400] typed 头
	k1 := append(head, 0x01, 0x14, byte(len(text)))
	k1 = append(k1, text...)
	k2 := fishKVElem(2, uint32(weightG), true)
	return fishKVRaw(fishKVArr("135", 2, k1, k2))
}

// fishTVKvShape 按 shape 编号构造 401.f4 钓获模板 KV 参数（键1=鱼种key
// 键2=重量 键6=榜单类型），用于探测客户端的模板渲染形状。
func fishTVKvShape(shape int64, fishKey string, weightG int64) *proto.Value {
	k1, k2, k6 := "1", "2", "6"
	v1 := fishKey
	if v1 == "" {
		v1 = "g_tench"
	}
	v2 := fmt.Sprintf("%d", weightG)
	if weightG <= 0 {
		v2 = "3280"
	}
	v6 := "0"
	kvs := []*proto.Value{
		proto.KV(&k1, &v1),
		proto.KV(&k2, &v2),
		proto.KV(&k6, &v6),
	}
	switch shape {
	case 1:
		return &proto.Value{Kind: proto.KindArray, Items: kvs}
	case 2:
		return proto.Args524(kvs...)
	case 3:
		fk, wk, bk := "fish", "weight", "board"
		return &proto.Value{Kind: proto.KindArray, Items: []*proto.Value{
			proto.KV(&fk, &v1), proto.KV(&wk, &v2), proto.KV(&bk, &v6),
		}}
	case 4:
		// DICT，字符串值。
		return proto.DictOf("",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.StrVal(v2)},
			proto.Pair{K: &k6, V: proto.StrVal(v6)},
		)
	case 5:
		// DICT，键2/键6 用数值。
		w, _ := strconv.ParseInt(v2, 10, 64)
		b, _ := strconv.ParseInt(v6, 10, 64)
		return proto.DictOf("",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.U32(uint32(w))},
			proto.Pair{K: &k6, V: proto.U32(uint32(b))},
		)
	case 6:
		// 无码 ARGLIST 包 KV。
		return proto.Args(nil, kvs...)
	case 7:
		// 扁平字符串对：[k1,v1,k2,v2,...] 的 ARGLIST。
		return proto.Args(nil,
			proto.StrVal(k1), proto.StrVal(v1),
			proto.StrVal(k2), proto.StrVal(v2),
			proto.StrVal(k6), proto.StrVal(v6),
		)
	case 8:
		// 带 DTO 类型名的 DICT。
		return proto.DictOf("epbgnjmmiem",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.StrVal(v2)},
			proto.Pair{K: &k6, V: proto.StrVal(v6)},
		)
	case 9:
		// 单个 KV，不套容器。
		return proto.KV(&k2, &v2)
	case 10:
		// STR3：[鱼种, 重量, 空]。
		empty := ""
		return proto.Str3(&v1, &v2, &empty)
	case 11:
		// args("61") 装 KV。
		code := "61"
		return proto.Args(&code, kvs...)
	case 12:
		// 裸数值：f4 直接是重量 U32。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.U32(uint32(w))
	case 20:
		// f4 = 判鱼 27 对象（fgogccpglhb：f1=鱼种key f2=档位 f4=重量）。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return wiregen.MustMakeObj("fgogccpglhb", map[int]*proto.Value{
			1: proto.StrVal(v1),
			2: proto.U32(3),
			4: proto.U32(uint32(w)),
		})
	case 30:
		// 官方 KV 数组：直接返回生产 fishTVKv（typed 数组 "135" + 对象头
		// 元素），保证面板探测的推送字节与生产一致。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return fishTVKv(v1, w)
	case 40:
		return &proto.Value{Kind: proto.KindKVList}
	case 41:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.KVList(proto.KVEntry{Key: 2, Val: proto.U32(uint32(w))})
	case 42:
		return proto.KVList(proto.KVEntry{Key: 1, Val: proto.StrVal(v1)})
	case 43:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return &proto.Value{Kind: proto.KindKVArr, Items: []*proto.Value{
			{Kind: proto.KindKVEntry, Marker: 1, Items: []*proto.Value{proto.StrVal(v1)}},
			{Kind: proto.KindKVEntry, Marker: 2, Items: []*proto.Value{proto.U32(uint32(w))}},
		}}
	case 44:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: "System.String"}
	case 45:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: "dejdolfnooh, Assembly-CSharp"}
	case 50:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: v1}
	case 51:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.KVListCustom(v1,
			proto.KVEntry{Key: 1, Val: proto.StrVal(v1)},
			proto.KVEntry{Key: 2, Val: proto.U32(uint32(w))})
	}
	return nil
}

// fishKVRaw 把原始字节包成直通值（KindRaw：Hex 原样上线）。
func fishKVRaw(b []byte) *proto.Value {
	return &proto.Value{Kind: proto.KindRaw, Hex: hex.EncodeToString(b)}
}

// fishKVArr 构造 0x03 对象数组容器：[0x03][1B len 类型名][u16 count][元素...]。
// 类型名必须是数字字符串（wiregen typeid 的十进制形式），如 "400"→"135"。
func fishKVArr(typeName string, count int, elems ...[]byte) []byte {
	b := []byte{0x03, byte(len(typeName))}
	b = append(b, typeName...)
	b = append(b, proto.PackU16(uint32(count))...)
	for _, e := range elems {
		b = append(b, e...)
	}
	return b
}

// fishKVElem 构造单个 KV 元素字节：
//
//	typed=false：[键][int marker 0x0D][u32le 重量]（裸元素）
//	typed=true ：[0x01][u32le 400][键][0x0D][u32le 重量]（typed 对象头元素）
func fishKVElem(key byte, weight uint32, typed bool) []byte {
	var b []byte
	if typed {
		b = append(b, 0x01)
		b = append(b, proto.PackU32(400)...)
	}
	b = append(b, key, 0x0D)
	b = append(b, proto.PackU32(weight)...)
	return b
}

// hSocialCurrent 处理 24/3 social/current / 24/2 social/auto：
// 返回当前公共聊天频道。客户端没有频道时聊天输入框不会发送 24/10。
func hSocialCurrent(ctx *Ctx) ([]byte, bool) {
	ch := sessChannel(ctx.Sess)
	srv := ctx.Sess.Srv
	info := chatChannelFromSession(ch)
	srv.mu.Lock()
	if registered := srv.chatChannels.get(ch.Name); registered != nil {
		info = registered
	}
	srv.mu.Unlock()
	// 402 的 f3 是**该频道的在线人数**（不是全服在线数）；f4 是频道可见性
	// （0=Public; 1=Private）。详见 specs/changes/chat-channel-fix/spec.md。
	// PR702：同一玩家多连接只算一人，且未上报区域的会话不计入。
	users := int64(locationPlayerCount(srv.locationPeers(srv.currentLevel(ctx.Sess.Userid), ch.Name)))
	if users < 1 {
		users = 1
	}
	body, err := proto.EncodeValue(buildChannelObject(info, users), ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}

// hSocialMove 处理 24/1 social/move：客户端在上船、跨水域时上报目标频道名。
//
// 响应回该频道的 402 频道对象（形状表 social/move → ancileefnje）。此前回
// null，客户端拿不到频道对象就不更新界面标签 —— 用户表现为"切了频道但界面
// 不动"、"进了个人频道退不回主频道"。
//
// 此前"回 402 会导致客户端以约 16ms 间隔持续重发并断开"的根因是**内容与请求
// 不匹配**（f1 硬编码"公共频道"、f4 恒 Public、f7 恒 1），而不是"回 402"本身。
// 现在各字段按请求对齐，内容一致后客户端应能正常收敛。
// PR702：同时按 location 频道迁移成员（24/28/24/31 delta），让位置聊天随频道切换。
func hSocialMove(ctx *Ctx) ([]byte, bool) {
	strs, _ := chatRequestArgs(ctx)
	name := chatRequestChannelID(strs)
	// PR702：空白/超长上报无效，不安装位置频道（避免把默认频道当成玩家上报的区域）。
	// 有字符串参数却解析不出 id = 空白上报；完全没有字符串参数才回退当前频道。
	if (len(strs) > 0 && name == "") || len(name) > 128 {
		return hSocialCurrent(ctx)
	}
	srv := ctx.Sess.Srv
	srv.locationMu.Lock()
	defer srv.locationMu.Unlock()
	if ctx.Sess.Closed() {
		return nil, true
	}
	known := locationKnown(ctx.Sess)
	ch := sessChannel(ctx.Sess)
	level := srv.currentLevel(ctx.Sess.Userid)
	if name == "" {
		name = ch.Name
	}
	srv.mu.Lock()
	info := srv.chatChannels.get(name)
	if info == nil {
		info = srv.chatChannels.ensureMainChannel(name, ch.Region)
	}
	if info.Members == nil {
		info.Members = map[int64]bool{}
	}
	info.Members[ctx.Sess.Userid] = true
	display := chatRequestDisplay(strs)
	if display != "" && info.Display == "" {
		info.Display = display
	}
	srv.mu.Unlock()
	// 402.f3 与 24/3 同口径：按 UID 去重的位置频道人数。
	users := locationPlayerCount(srv.locationPeers(level, name))
	if users < 1 {
		users = 1
	}

	ctx.Sess.SetState("channel", map[string]any{
		"name":      info.ID,
		"display":   info.Display,
		"region":    info.Region,
		"users":     int64(users),
		"private":   info.Kind == chatChannelPrivate,
		"channelID": info.ChannelID,
	})
	// 位置聊天成员迁移：先发旧区域离开，再进新区域。
	if !known || locationChannelKey(ch.Name) != locationChannelKey(name) {
		ctx.Log.Debug("location_chat_move", "level", level, "old_channel", ch.Name, "channel", name)
		if known {
			srv.notifyLocationMember(ctx.Sess.Userid, level, ch.Name, false)
		}
		srv.joinLocationChannel(ctx.Sess, level, name)
	}
	srv.sweepEmptyPrivateChannels()
	body, err := proto.EncodeValue(buildChannelObject(info, int64(users)), ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}

// hSocialPublic 处理 24/10 公聊，命令本身不返回响应。
//
// 普通发言通过 24/27 回显，客户端只接受 27..31 的聊天推送，不能直接推送 24/10。
// 推送由 buildChatEpochPush 构造并经过形状合同校验。空消息不广播；
// GM 指令不回显原文也不广播。
func hSocialPublic(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.allowPublicChat(time.Now()) {
		return nil, true
	}
	msg := argFirstStr(ctx.Tree)
	if msg == "" {
		return nil, true // 空消息不返回响应也不广播
	}
	if strings.HasPrefix(msg, "/") {
		ctx.Log.Info("24/10 GM 指令（Go 未实现，不回显）", "text", msg)
		return nil, true
	}
	// 外层 locationId 发空串：客户端 peilhchjenn 对频道名做严格相等校验，
	// 带 [CN] 或 sessChannel 默认名都不匹配当前标签页而被静默丢弃；空串
	// 无条件放行（与 pushChatProbe 同一结论，2026-11-04 反编译+对照实证）。
	loc := ""
	// 公聊广播范围：公共频道之间互通（中国频道/国际频道/其他地图频道都能互相看到），
	// 只隔离玩家自建私人频道（含常驻"羊村"）。按频道名精确隔离会让同服玩家在
	// 公共频道里也互相收不到，这是聊天失败的根因。
	srv := ctx.Sess.Srv
	peers := srv.chatPeers(ctx.Sess)
	users := uint32(len(peers))
	if users < 1 {
		users = 1
	}
	for _, sess := range peers {
		sess.Push(24, 27, buildChatEchoPush(loc, msg, uint64(ctx.Sess.Userid), users))
	}
	return nil, true // fire-and-forget，不返回响应
}

// ---------------------------------------------------------------------------
// 容器枚举全表
// ---------------------------------------------------------------------------

// containerEnumName 将容器枚举转换为 item.container 使用的存储名。
//
//	0 背包    1/6 帐篷    2/7 汽车    3/8 船
//	4/9 摩托车   5 鱼护    10/11 房屋
//
// 未知枚举回退到背包。4/1、4/4、4/5 只对背包、鱼护、房屋和卡册等拥有
// 实际物品列表的容器返回数据；其他容器必须返回空，避免同一 GUID 被
// 客户端登记到多个容器后发生索引冲突。
func containerEnumName(v uint64) string {
	switch v {
	case 0:
		return "backpack"
	case 1, 6:
		return "tent"
	case 2, 7:
		return "car"
	case 3, 8:
		return "boat"
	case 4, 9:
		return "scooter"
	case 5:
		return "keepnet"
	case 10, 11:
		return "house"
	default:
		return "backpack"
	}
}

// ---------------------------------------------------------------------------
// 顶层参数读取辅助
// ---------------------------------------------------------------------------

// argFirstStr 返回顶层首个非空字符串，同时接受裸字符串树。
func argFirstStr(v *proto.Value) string {
	for _, s := range argStringsTop(v) {
		if s != "" {
			return s
		}
	}
	return ""
}

// argStringsTop 返回顶层字符串参数，只扫描 args 或裸节点，不递归子对象。
func argStringsTop(v *proto.Value) []string {
	var out []string
	if v == nil {
		return out
	}
	if v.Kind == proto.KindStr {
		if v.Str != nil {
			out = append(out, *v.Str)
		}
		return out
	}
	if v.Kind == proto.KindArgs || v.Kind == proto.KindValList {
		for _, it := range v.Items {
			if it != nil && it.Kind == proto.KindStr && it.Str != nil {
				out = append(out, *it.Str)
			}
		}
	}
	return out
}

// argFirstStrOrInt 按顺序返回首个非空字符串或整数，整数包括 0。
// 返回值和是否命中的标志。
func argFirstStrOrInt(v *proto.Value) (string, bool) {
	if v == nil {
		return "", false
	}
	if v.Kind != proto.KindArgs && v.Kind != proto.KindValList {
		return "", false
	}
	for _, it := range v.Items {
		if it == nil {
			continue
		}
		switch it.Kind {
		case proto.KindStr:
			if it.Str != nil && *it.Str != "" {
				return *it.Str, true
			}
		case proto.KindU32, proto.KindU64:
			return strconv.FormatUint(it.Num, 10), true
		}
	}
	return "", false
}
