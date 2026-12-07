package gameserver

import (
	"context"
	"encoding/json"
	"testing"

	"rf4server/internal/proto"
)

// TestRecordsBoardMostExpRanksPlayers 校验 24/20「排行榜（最有经验的）」：
//   - 响应必须有 users 数组（实机：缺失会让客户端抛 "Value cannot be null."）
//   - 按经验降序、封禁玩家不进榜
//   - avatar/skin 必须非空（空串会让客户端 UnityWebRequest("") 抛 Invalid URI）
func TestRecordsBoardMostExpRanksPlayers(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 1)
	ctx := context.Background()

	seed := func(uid int64, name string, level, xp int64, banned int64) {
		t.Helper()
		if _, err := env.db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
		if _, err := env.db.SQL.ExecContext(ctx,
			`UPDATE profile SET name=?, level=?, xp=?, banned=? WHERE uid=?`,
			name, level, xp, banned, uid); err != nil {
			t.Fatal(err)
		}
	}
	seed(10, "alpha", 30, 9000, 0)
	seed(20, "bravo", 45, 30000, 0)
	seed(30, "banned-guy", 99, 99999, 1) // 封禁：不应出现
	seed(40, "charlie", 12, 500, 0)
	// 「游戏中的天」= 累计在线小时数（1 游戏日 = 1 真实小时），与统计页同口径。
	// alpha 没有记录 → 0 天；bravo 5 小时 → 5；charlie 90 分钟 → 1。
	if err := env.db.AddPlaySecondsKV(ctx, 20, 5*3600); err != nil {
		t.Fatal(err)
	}
	if err := env.db.AddPlaySecondsKV(ctx, 40, 90*60); err != nil {
		t.Fatal(err)
	}

	type user struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
		Skin   string `json:"skin"`
		Level  int64  `json:"level"`
		Exp    int64  `json:"exp"`
		XP     int64  `json:"xp"`
		Days   *int64 `json:"days"`
		// 「游戏中的天」列：客户端原样显示 users[].game_time（实机 2026-12-06 判定）
		GameTime *int64 `json:"game_time"`
	}
	type board struct {
		Success bool   `json:"success"`
		ID      string `json:"id"`
		Users   []user `json:"users"`
	}

	v := env.invoke(t, 24, 20, proto.Args524(proto.StrVal("most_exp")))
	var b board
	if err := json.Unmarshal(mustHex(t, v.Hex), &b); err != nil {
		t.Fatalf("24/20 JSON 反序列化失败: %v", err)
	}
	if !b.Success || b.ID != "most_exp" {
		t.Fatalf("回显字段不对: %+v", b)
	}
	if len(b.Users) != 3 {
		t.Fatalf("应只列出 3 名未封禁玩家，实得 %d", len(b.Users))
	}
	if b.Users[0].Name != "bravo" || b.Users[1].Name != "alpha" || b.Users[2].Name != "charlie" {
		t.Fatalf("应按经验降序: %s %s %s",
			b.Users[0].Name, b.Users[1].Name, b.Users[2].Name)
	}
	top := b.Users[0]
	if top.Level != 45 || top.Exp != 30000 || top.XP != 30000 {
		t.Fatalf("等级/经验不对: %+v", top)
	}
	if top.Avatar == "" || top.Skin == "" {
		t.Fatalf("avatar/skin 不能为空: %+v", top)
	}
	if top.Days == nil {
		t.Fatal("缺少 days 字段（「游戏中的天」）")
	}
	if top.GameTime == nil {
		t.Fatal("缺少 game_time 字段（「游戏中的天」列真正读取的键）")
	}
	if *top.GameTime != 5 {
		t.Fatalf("bravo 在线 5 小时应显示 5 天，实得 %d", *top.GameTime)
	}
	if *top.Days != 5 {
		t.Fatalf("days 应与 game_time 同值，实得 %d", *top.Days)
	}
	// 没有 play_seconds 记录的玩家必须显示 0，而不是世界日历天数（99,484）。
	if got := b.Users[1].Name; got != "alpha" {
		t.Fatalf("第 2 名应为 alpha，实得 %s", got)
	}
	if *b.Users[1].GameTime != 0 {
		t.Fatalf("无在线记录的玩家应显示 0 天，实得 %d", *b.Users[1].GameTime)
	}
	if *b.Users[2].GameTime != 1 {
		t.Fatalf("charlie 在线 90 分钟应显示 1 天，实得 %d", *b.Users[2].GameTime)
	}
}
