package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"rf4server/internal/store"
)

// tackleAidItem 备用渔具里的一件物品。
type tackleAidItem struct {
	ItemID string `json:"item_id"`
	Qty    int64  `json:"qty"`
}

// tackleAidDef 一张地图的备用渔具配置；Place 为空表示所有地图的默认值。
type tackleAidDef struct {
	Place string          `json:"place"`
	Kind  string          `json:"kind"` // float / spin
	Items []tackleAidItem `json:"items"`
}

// tackleAidCooldown 两次领取之间的冷却：客户端世界时钟按 24 倍速推进，
// 1 游戏日 = 60 分钟现实时间。
const tackleAidCooldown = 60 * time.Minute

// tackleAidKVKey 保存备用渔具配置的 kv 键；改这个 JSON 即可更新，不必重启进程。
const tackleAidKVKey = "tackle_aid_defs"

// defaultTackleAidDefs 管理机构的备用装备。每件发一份，线长和铅坠数量取物品定义。
var defaultTackleAidDefs = []tackleAidDef{
	{
		Kind: "float",
		Items: []tackleAidItem{
			{ItemID: "surv_rod"},     // 竹竿子
			{ItemID: "surv_f_line"},  // 旧的钓鱼线
			{ItemID: "surv_bob"},     // 羽毛浮标
			{ItemID: "surv_hook"},    // 生锈的钓钩
			{ItemID: "surv_sinkers"}, // 一套铅坠
		},
	},
	{
		Kind: "spin",
		Items: []tackleAidItem{
			{ItemID: "old_spinrod"},     // 旧纺车竿
			{ItemID: "old_spinreel"},    // Vyatka-2
			{ItemID: "surv_f_line"},     // 旧的钓鱼线
			{ItemID: "old_spinnerlure"}, // 旧旋转亮片，自带 old_triplehook
		},
	},
}

// tackleAidDefs 读当前生效的备用渔具表：优先 kv.tackle_aid_defs，缺失或解析失败用内置兜底。
func (s *Server) tackleAidDefs(ctx context.Context) []tackleAidDef {
	if s.DB != nil {
		var raw string
		if err := s.DB.SQL.QueryRowContext(ctx,
			`SELECT v FROM kv WHERE k=?`, tackleAidKVKey).Scan(&raw); err == nil && raw != "" {
			var defs []tackleAidDef
			if json.Unmarshal([]byte(raw), &defs) == nil && len(defs) > 0 {
				return defs
			}
		}
	}
	return defaultTackleAidDefs
}

// tackleAidItemsFor 取某地图某类型的备用渔具：先精确匹配地图，再退回 Place 为空的默认项。
func (s *Server) tackleAidItemsFor(ctx context.Context, place, kind string) ([]tackleAidItem, bool) {
	var fallback []tackleAidItem
	for _, def := range s.tackleAidDefs(ctx) {
		if def.Kind != kind {
			continue
		}
		if def.Place == place {
			return def.Items, true
		}
		if def.Place == "" && fallback == nil {
			fallback = def.Items
		}
	}
	return fallback, fallback != nil
}

// tackleAidCoolingDownTx 在事务内读冷却戳；不存在视为可领取。
func tackleAidCoolingDownTx(ctx context.Context, tx *sql.Tx, key string) (bool, error) {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	last, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return false, err
	}
	return last > 0 && time.Since(time.Unix(last, 0)) < tackleAidCooldown, nil
}

// grantTackleAid 原子发放一套备用渔具：先备好实例，再在一个事务里取写锁、
// 复查冷却、整批落库并推进冷却戳。只返回已提交实例；冷却内返回空列表。
// 这样并发的两次领取只有一次能拿到写锁并成功，避免重复发放或半套装备。
func (s *Server) grantTackleAid(ctx context.Context, uid int64, key string, items []tackleAidItem) ([]*store.Item, error) {
	// 物化竿/拟饵会查静态定义，须在占用单连接前完成。
	prepared := make([]*store.Item, 0, len(items))
	for _, it := range items {
		row, err := s.prepareNewItem(ctx, uid, it.ItemID, "backpack", max(1, it.Qty), "")
		if err != nil {
			return nil, fmt.Errorf("构造 %s: %w", it.ItemID, err)
		}
		prepared = append(prepared, row)
	}

	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 写锁：不同 call_id 可同时通过预检查，取锁后再决定是否发放。
	if _, err := tx.ExecContext(ctx, `UPDATE kv SET v=v WHERE k=?`, key); err != nil {
		return nil, err
	}
	if cooling, err := tackleAidCoolingDownTx(ctx, tx, key); err != nil || cooling {
		return nil, err
	}
	slot, err := nextFreeSlotTx(ctx, tx, uid, "backpack")
	if err != nil {
		return nil, err
	}
	for i, row := range prepared {
		row.Slot = slot + int64(i)
		if err := insertItemTx(ctx, tx, row); err != nil {
			return nil, fmt.Errorf("写入 %s 槽位 %d: %w", row.ItemID, row.Slot, err)
		}
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		key, stamp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return prepared, nil
}

// hTackleAid 处理 3/14（备用浮子渔具）与 3/15（备用纺车竿渔具）。
//
// 客户端在管理机构按 G/J 时发出，弹窗由客户端本地给出；服务端此前只回 null，
// 导致"提示领取成功但背包里没有东西"。这里按（地图 + 类型）查配置发放，
// 配置存 kv.tackle_aid_defs，各图可以给不同的装备。
func hTackleAid(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if srv == nil || srv.DB == nil {
		return []byte{0x00}, true
	}
	kind := "float"
	name := "浮子渔具"
	if ctx.Sub == 15 {
		kind = "spin"
		name = "纺车竿渔具"
	}
	cctx := ctx.Sess.pushCtx()
	place := srv.currentLevel(ctx.Sess.Userid)
	items, ok := srv.tackleAidItemsFor(cctx, place, kind)
	if !ok || len(items) == 0 {
		ctx.Log.Info("备用渔具未配置", "place", place, "kind", kind)
		return []byte{0x00}, true
	}
	// 游戏内每天只能领一次（浮子/纺车各一次）。冷却判定与发放在同一事务内完成，
	// 按真实时间记录，重登不会刷新（否则重登就能再领一次）。
	dayKey := fmt.Sprintf("tackle_aid_last:%d:%s", ctx.Sess.Userid, kind)
	rows, err := srv.grantTackleAid(cctx, ctx.Sess.Userid, dayKey, items)
	if err != nil {
		ctx.Log.Warn("备用渔具发放失败", "place", place, "kind", kind, "err", err)
		return []byte{0x0F}, true
	}
	if len(rows) == 0 {
		ctx.Log.Info("备用渔具本游戏日已领取", "place", place, "kind", kind)
		return []byte{0x0F}, true
	}
	for _, row := range rows {
		srv.pushItemUpdate(ctx.Sess.Userid, row)
	}
	ctx.Log.Info("备用渔具已发放", "place", place, "kind", name, "granted", len(rows),
		"total", len(items))
	return []byte{0x00}, true
}
