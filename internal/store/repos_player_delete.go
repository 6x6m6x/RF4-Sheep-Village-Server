package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ErrPlayerNotFound 表示要删除的档案不存在。
var ErrPlayerNotFound = errors.New("玩家档案不存在")

// ErrPlayerDeleted 表示该 uid 已被删除、尚未重新登录建号；在途请求不得再为其建档案。
var ErrPlayerDeleted = errors.New("玩家档案已删除")

// PlayerDeletedKey 返回删除墓碑的 KV 键。用 `/` 分隔 uid，避免被删除事务的
// `%:<uid>` / `%:<uid>:%` 玩家键清理规则命中；重新登录时由 EnsureLoginProfile 清除。
func PlayerDeletedKey(uid int64) string {
	return "player-deleted/" + strconv.FormatInt(uid, 10)
}

// PlayerDeletionTombstoned 判断 uid 是否处于「已删除、尚未重登建号」状态。
// 调用方必须已经持有写事务，保证检查结果在后续建档案/写位置前不被删除事务改写。
func PlayerDeletionTombstoned(ctx context.Context, tx *sql.Tx, uid int64) (bool, error) {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM kv WHERE k=?`, PlayerDeletedKey(uid)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// clearPlayerDeletionTombstone 在重新登录建号前清墓碑。
func clearPlayerDeletionTombstone(ctx context.Context, tx *sql.Tx, uid int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE k=?`, PlayerDeletedKey(uid))
	return err
}

// playerDeleteDirectTables 是按 uid 列直接清理的玩家表。顺序有依赖：
// 物品、钓组、钓箱相关的间接表必须先删，profile 最后删。
var playerDeleteDirectTables = []string{
	"item", "lure_state", "container_slot", "owned_items", "rig", "rod_pod_setting",
	"txn", "mail", "skill", "skill_node", "player_counters", "player_achievements",
	"player_qualifications", "device", "catch_log", "catch_seen", "place_access",
	"fishing_state", "item_damage_log", "membership_order", "reel_performance",
	"cafe_order_completion", "player_condition", "campfire_state",
	"happy_hour_state", "drink_bonus_clock", "drink_bonus_effect", "trip_state",
	"trip_grant", "groundbait_deposit", "groundbait_clock", "fish_hunt_state",
	"craft_template", "competition_budget", "consumable_effect_buff",
}

// playerDeleteRetainedTables 是 PlayerTables 中不属于单个玩家、删除档案时必须保留的表。
// cafe_order 是当前批次的咖啡馆订单菜单，按 completion 表由各玩家分别领取。
var playerDeleteRetainedTables = []string{"cafe_order", "star_resident_catch"}

// playerDeleteIndirectTables 没有 uid 列，按父表 GUID 关联删除。
// query 里的 ? 数量由 args 指定，调用方统一填目标 uid。
var playerDeleteIndirectTables = []struct {
	table string
	query string
	args  int
}{
	{"rig_component", `DELETE FROM rig_component WHERE rig_guid IN (SELECT guid FROM rig WHERE uid=?)`, 1},
	{"groundbait_recipe", `DELETE FROM groundbait_recipe WHERE instance_guid IN (SELECT guid FROM item WHERE uid=?)`, 1},
	{"rod_setting", `DELETE FROM rod_setting WHERE guid IN (SELECT guid FROM item WHERE uid=?)`, 1},
	{"rod_pod_alarm", `DELETE FROM rod_pod_alarm WHERE guid IN (SELECT guid FROM rod_pod_setting WHERE uid=?)
		OR guid IN (SELECT guid FROM item WHERE uid=?)`, 2},
}

// DeletePlayerProfile 在一个事务里删除该玩家的全部可写档案数据，返回影响行数
// （包含清空 market_offer 买家、named_fish 去名这类 UPDATE）。
//
// 共享/世界级数据不整行删除：market_offer 中该玩家作为买家的成交记录只清空
// buyer_uid；named_fish 是全世界可见的命名鱼纪录，只在角色名唯一时清空 owner
// 名字并保留纪录。该玩家创建的竞赛连同成员/成绩一并删除，避免留下无主的运行中竞赛。
// audit_log 不属于玩家数据，保留以便追溯这次删除动作本身。
func (d *DB) DeletePlayerProfile(ctx context.Context, uid int64) (int64, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// 先取写锁：DEFERRED 事务不能在读完快照后再升级，否则另一个进程提交后
	// 会直接以 SQLITE_BUSY_SNAPSHOT(517) 失败；同时保证存在性检查与删除之间
	// 没有并发写入。更新 uid 自身是空操作，不触发会员到期兼容触发器。
	locked, err := tx.ExecContext(ctx, `UPDATE profile SET uid=uid WHERE uid=?`, uid)
	if err != nil {
		return 0, err
	}
	affected, err := locked.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		return 0, ErrPlayerNotFound
	}
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(name,'') FROM profile WHERE uid=?`, uid).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlayerNotFound
		}
		return 0, err
	}

	var deleted int64
	exec := func(label, query string, args ...any) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		n, _ := res.RowsAffected()
		deleted += n
		return nil
	}

	// 挂单必须先删：keepnet_items 上的触发器会拒绝删除仍处于 open 状态的鱼。
	if err := exec("market_offer.seller", `DELETE FROM market_offer WHERE seller_uid=?`, uid); err != nil {
		return 0, err
	}
	if err := exec("market_offer.buyer", `UPDATE market_offer SET buyer_uid=NULL WHERE buyer_uid=?`, uid); err != nil {
		return 0, err
	}

	// 该玩家创建的竞赛整场删除；其他竞赛中的成员/成绩行删除。
	for _, q := range []struct {
		label string
		query string
	}{
		{"competition_member.owned", `DELETE FROM competition_member WHERE comp_id IN (SELECT id FROM competition WHERE owner=?)`},
		{"competition_result.owned", `DELETE FROM competition_result WHERE comp_id IN (SELECT id FROM competition WHERE owner=?)`},
		{"competition", `DELETE FROM competition WHERE owner=?`},
		{"competition_member", `DELETE FROM competition_member WHERE uid=?`},
		{"competition_result", `DELETE FROM competition_result WHERE uid=?`},
	} {
		if err := exec(q.label, q.query, uid); err != nil {
			return 0, err
		}
	}

	// 世界纪录只去名，不丢鱼。star_resident 只存角色名不存 uid：
	// 同名角色存在时无法判断纪录归属，贸然按名字清空会误伤别人，因此跳过。
	// star_resident_catch 是公共钓获历史（history.id 存的是玩家 UID），按手册
	// 列为 retained 表，不随删号清理。
	if name != "" {
		var sameName int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM profile WHERE name=? AND uid<>?`, name, uid).Scan(&sameName); err != nil {
			return 0, err
		}
		if sameName == 0 {
			if err := exec("star_resident", `UPDATE star_resident SET owner='' WHERE owner=?`, name); err != nil {
				return 0, err
			}
		}
	}

	for _, spec := range playerDeleteIndirectTables {
		args := make([]any, spec.args)
		for i := range args {
			args[i] = uid
		}
		if err := exec(spec.table, spec.query, args...); err != nil {
			return 0, err
		}
	}

	if err := exec("keepnet_items", `DELETE FROM keepnet_items WHERE uid=?`, uid); err != nil {
		return 0, err
	}
	for _, table := range playerDeleteDirectTables {
		if err := exec(table, `DELETE FROM `+table+` WHERE uid=?`, uid); err != nil {
			return 0, err
		}
	}

	// 网关签发的 token / 重连快照按 info 里的 userid 清理，避免删除后还能用旧凭据接入。
	tokens, err := playerTokens(ctx, tx, uid)
	if err != nil {
		return 0, err
	}
	for _, token := range tokens {
		if err := exec("gw_token", `DELETE FROM gw_token WHERE token=?`, token); err != nil {
			return 0, err
		}
		if err := exec("gw_handoff", `DELETE FROM gw_handoff WHERE token=?`, token); err != nil {
			return 0, err
		}
		// 回执表按 token_hash 关联玩家；token 行删除后旧 token 已无法接入，
		// 但回执行仍会留在库里，这里按同一哈希一并清掉。
		sum := sha256.Sum256([]byte(token))
		if err := exec("request_receipts", `DELETE FROM request_receipts WHERE token_hash=?`,
			hex.EncodeToString(sum[:])); err != nil {
			return 0, err
		}
	}

	// 尚未执行的发物品/踢人等指令一并清掉，避免删除后又被队列写回玩家数据。
	queued, err := playerQueuedCommands(ctx, tx, uid)
	if err != nil {
		return 0, err
	}
	for _, id := range queued {
		if err := exec("admin_queue", `DELETE FROM admin_queue WHERE id=?`, id); err != nil {
			return 0, err
		}
	}

	// 玩家级 KV 按 `<前缀>:<uid>` / `<前缀>:<uid>:<后缀>` 两种 uid 形态清理；
	// 按物品 GUID 存的行（如 gameserver 的 `lure_hook_positions:<guid>`）不含 uid，
	// 随 item 行删除后不会再被读取，视为自然失效，不在这里按 GUID 反查。
	// 带分隔符匹配，避免误删 userid_seq 这类全局键。
	uidText := strconv.FormatInt(uid, 10)
	if err := exec("kv", `DELETE FROM kv WHERE k LIKE ? OR k LIKE ?`,
		"%:"+uidText, "%:"+uidText+":%"); err != nil {
		return 0, err
	}

	// 删除墓碑与档案同事务写入：在途请求若在提交后仍尝试补档案/落位置，
	// 会被墓碑拒绝；重新登录走 EnsureLoginProfile 时先清墓碑再建全新档案。
	if err := exec("player_deleted", `INSERT INTO kv(k,v) VALUES(?,?)
		ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		PlayerDeletedKey(uid), strconv.FormatInt(time.Now().Unix(), 10)); err != nil {
		return 0, err
	}

	if err := exec("profile", `DELETE FROM profile WHERE uid=?`, uid); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// playerTokens 返回 gw_token 中属于 uid 的 token。info_json 是 TokenInfo 的 JSON，
// 其中 userid 是唯一可靠的身份字段；token 本身不带 uid。
// 用 SQL 侧 json_extract 定向过滤，避免在写事务里全表扫描并逐行解析。
func playerTokens(ctx context.Context, tx *sql.Tx, uid int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT token FROM gw_token
		WHERE json_valid(info_json)
		  AND CAST(json_extract(info_json,'$.userid') AS INTEGER)=?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tokens, nil
}

// playerQueuedCommands 返回 admin_queue 中目标 uid 的指令 id。
// payload 里的 uid 字段是唯一可靠的目标标识，用 json_extract 定向过滤；
// 非法 JSON 用 json_valid 排除，避免一行坏数据让整笔删除回滚。
func playerQueuedCommands(ctx context.Context, tx *sql.Tx, uid int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM admin_queue
		WHERE json_valid(payload)
		  AND CAST(json_extract(payload,'$.uid') AS INTEGER)=?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}
