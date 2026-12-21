package gameserver

import (
	"context"
	"strconv"
	"strings"
)

// 集合型成就的持久化判定数据，全部落在已有的 player_counters(uid,key,value) 上，
// 不新增表、不改迁移：这批成就原先「永远亮不了」就是因为一直没有地方记
// 「用过哪些钓组 / 做过哪些菜 / 连续做过几次同一道菜」。
//
// key 形态：
//   ach_rig_used:<rigType>       value=1   上鱼时本杆实际钓组类型
//   ach_cook_made:<recipeID>     value=次数 制作成功的配方
//   ach_cook_same:<recipeID>     value=连续次数 连续做同一道菜（换菜即清零，旧键删除）
//   ach_cook_last                 value=配方序号 仅用于换菜时清掉上一条 same 键
//
// 规则仍保持「纯布尔、只在事件成功路径上判定一次」：这些累计值由装配点读出来
// 塞进 achievementEvent，Check 本身不查库。

const (
	achRigUsedPrefix  = "ach_rig_used:"
	achCookMadePrefix = "ach_cook_made:"
	achCookSamePrefix = "ach_cook_same:"
	achCookLastKey    = "ach_cook_last"
)

func achCookMadeKey(recipeID string) string { return achCookMadePrefix + recipeID }
func achCookSameKey(recipeID string) string { return achCookSamePrefix + recipeID }
func achUsedRigKey(rigType int64) string {
	return achRigUsedPrefix + strconv.FormatInt(rigType, 10)
}

// bumpAchCounter 对计数器 +1（不存在则建 1）。
func (s *Server) bumpAchCounter(ctx context.Context, uid int64, key string) error {
	_, err := s.DB.SQL.ExecContext(ctx, `
		INSERT INTO player_counters(uid,key,value) VALUES(?,?,1)
		ON CONFLICT(uid,key) DO UPDATE SET value=value+1`, uid, key)
	return err
}

// setAchCounter 直接写计数器值（含清零）。
func (s *Server) setAchCounter(ctx context.Context, uid int64, key string, value int64) error {
	_, err := s.DB.SQL.ExecContext(ctx, `
		INSERT INTO player_counters(uid,key,value) VALUES(?,?,?)
		ON CONFLICT(uid,key) DO UPDATE SET value=excluded.value`, uid, key, value)
	return err
}

// achCounter 读单个计数器，不存在当 0。
func (s *Server) achCounter(ctx context.Context, uid int64, key string) int64 {
	var n int64
	_ = s.DB.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(value,0) FROM player_counters WHERE uid=? AND key=?`, uid, key).Scan(&n)
	return n
}

// achCounterPrefix 读一批计数器，键去掉前缀后作为结果键。
func (s *Server) achCounterPrefix(ctx context.Context, uid int64, prefix string) map[string]int64 {
	out := map[string]int64{}
	rows, err := s.DB.SQL.QueryContext(ctx,
		`SELECT key,value FROM player_counters WHERE uid=? AND key LIKE ?`,
		uid, prefix+"%")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var v int64
		if rows.Scan(&k, &v) != nil {
			continue
		}
		out[strings.TrimPrefix(k, prefix)] = v
	}
	return out
}

// recordRigUsed 在 14/4 上鱼结算成功路径记录本杆钓组类型；0/未知不记。
func (s *Server) recordRigUsed(ctx context.Context, uid, rigType int64) {
	if rigType <= 0 || s.DB == nil {
		return
	}
	if err := s.setAchCounter(ctx, uid, achUsedRigKey(rigType), 1); err != nil {
		s.log.Warn("记录钓组使用失败", "uid", uid, "rig", rigType, "err", err)
	}
}

// usedRigTypes 读已用钓组类型集合，供 901/902/903 装配。
func (s *Server) usedRigTypes(ctx context.Context, uid int64) map[int64]bool {
	out := map[int64]bool{}
	for k := range s.achCounterPrefix(ctx, uid, achRigUsedPrefix) {
		if n, err := strconv.ParseInt(k, 10, 64); err == nil {
			out[n] = true
		}
	}
	return out
}

// recordCookMade 在 9/1 制作成功路径记录配方：
// 累计次数 +1；同一道菜连续次数 +1，换菜则把上一条连续键清零并从 1 重来。
// 返回值是本次「连续做同一道菜」的次数（供 409 直接装配）。
func (s *Server) recordCookMade(ctx context.Context, uid int64, recipeID string) int64 {
	if !strings.HasPrefix(recipeID, "craft_cook_") || s.DB == nil {
		return 0
	}
	if err := s.bumpAchCounter(ctx, uid, achCookMadeKey(recipeID)); err != nil {
		s.log.Warn("记录制作配方失败", "uid", uid, "recipe", recipeID, "err", err)
		return 0
	}
	last := s.achCounter(ctx, uid, achCookLastKey)
	cur := achRecipeSeq(recipeID)
	same := int64(1)
	if last == cur {
		same = s.achCounter(ctx, uid, achCookSameKey(recipeID)) + 1
	} else if last != 0 {
		// 换菜：清掉上一条配方的连续计数，避免残留键让旧成就误判。
		if prev := achRecipeIDFromSeq(last); prev != "" {
			_ = s.setAchCounter(ctx, uid, achCookSameKey(prev), 0)
		}
	}
	if err := s.setAchCounter(ctx, uid, achCookSameKey(recipeID), same); err != nil {
		s.log.Warn("记录连续制作失败", "uid", uid, "recipe", recipeID, "err", err)
	}
	if err := s.setAchCounter(ctx, uid, achCookLastKey, cur); err != nil {
		s.log.Warn("记录最近配方失败", "uid", uid, "recipe", recipeID, "err", err)
	}
	return same
}

// achRecipeSeq / achRecipeIDFromSeq 在「配方序号 ↔ 配方 ID」之间互转。
// 用 player_counters 的 value(INTEGER) 存最近配方，避免引入新表；
// 序号就是已知烹饪配方列表里的下标，未列出的配方回退到字符串哈希。
var achKnownCookRecipes = []string{
	"craft_cook_thermos_tea", "craft_cook_thermos_coffee", "craft_cook_thermos_cocoa",
	"craft_cook_thermos_gwein", "craft_cook_home_wine",
	"craft_cook_samogon_potato", "craft_cook_samogon_pennik", "craft_cook_sidr",
	"craft_cook_kotleti_pike", "craft_cook_blini", "craft_cook_boiled_egg",
	"craft_cook_baked_apple", "craft_cook_baked_potato", "craft_cook_baked_potato_w_fish",
	"craft_cook_fried_bichki", "craft_cook_fried_carp", "craft_cook_fried_karas",
	"craft_cook_fried_nalim", "craft_cook_fried_potato", "craft_cook_fried_sosiska",
	"craft_cook_fried_sudak", "craft_cook_fried_zefir",
	"craft_cook_dry_chehon", "craft_cook_dry_plotva", "craft_cook_dry_taran", "craft_cook_dry_vobla",
	"craft_cook_smoked_lesh", "craft_cook_smoked_salmon", "craft_cook_smoked_som", "craft_cook_smoked_sudak",
	"craft_cook_caviar_black", "craft_cook_caviar_pike", "craft_cook_caviar_red",
	"craft_cook_uha_nalim", "craft_cook_uha_red", "craft_cook_uha_troynaya",
	"craft_cook_grecha_nalim", "craft_cook_makaron_flot", "craft_cook_pelmeni",
	"craft_cook_raki", "craft_cook_salmon_steak", "craft_cook_shashlik",
	"craft_cook_mal_cucumbers",
}

func achRecipeSeq(id string) int64 {
	for i, r := range achKnownCookRecipes {
		if r == id {
			return int64(i + 1)
		}
	}
	// 表外配方用 FNV-1a 32 位，保证正数且稳定。
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return int64(h & 0x7fffffff)
}

func achRecipeIDFromSeq(seq int64) string {
	if seq > 0 && seq <= int64(len(achKnownCookRecipes)) {
		return achKnownCookRecipes[seq-1]
	}
	return ""
}

// cookedRecipes 读已做过的配方集合（供 411-416 装配）。
func (s *Server) cookedRecipes(ctx context.Context, uid int64) map[string]bool {
	out := map[string]bool{}
	for id := range s.achCounterPrefix(ctx, uid, achCookMadePrefix) {
		out[id] = true
	}
	return out
}

// cookStreakFor 读某道菜当前连续次数。
func (s *Server) cookStreakFor(ctx context.Context, uid int64, recipeID string) int64 {
	return s.achCounter(ctx, uid, achCookSameKey(recipeID))
}

// achRecipeSet 把配方列表转成集合，供规则工厂复用。
func achRecipeSet(ids ...string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
