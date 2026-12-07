package gameserver

import (
	"context"
	"encoding/json"
	"testing"

	"rf4server/internal/proto"
)

// TestRecordsBoardGroupsByFishWithTypedScalars 校验 24/21 的响应形状：
//   - records[] 按鱼种分组，每组内按重量降序（与 BestCatchByWater 同口径）；
//   - date/exp/weight 必须是 JSON 数字（字符串会让客户端走 JObject 分支报错）；
//   - avatar/skin 不能为空（空串会让客户端 UnityWebRequest("") 抛 Invalid URI）。
func TestRecordsBoardGroupsByFishWithTypedScalars(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 10)
	ctx := context.Background()

	// uid 10：bream 1000/2000（浮钓，tackleCat=1）、perch 500（路亚，tackleCat=2）
	// uid 20：bream 1500（浮钓）
	insert := func(uid int64, fish string, weight, exp, cat int64) {
		t.Helper()
		if err := env.db.CatchLogInsertTackle(ctx, uid, "loc", 0, fish, fish, weight, 0.3,
			"keep", "worm_01", 1, exp, 10, "level_001_lake", cat); err != nil {
			t.Fatal(err)
		}
	}
	insert(10, "bream", 1000, 11, tackleCatFloat)
	insert(10, "bream", 2000, 22, tackleCatFloat)
	insert(10, "perch", 500, 33, tackleCatSpinning)
	insert(20, "bream", 1500, 44, tackleCatFloat)

	// 用 int64 字段反序列化：如果 date/exp/weight 是字符串，这里会直接失败。
	type user struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
		Skin   string `json:"skin"`
	}
	type ref struct {
		ID string `json:"id"`
	}
	type catch struct {
		Location ref   `json:"location"`
		BaitLure ref   `json:"bait_lure"`
		User     user  `json:"user"`
		Date     int64 `json:"date"`
		Exp      int64 `json:"exp"`
		Weight   int64 `json:"weight"`
	}
	type group struct {
		Fish struct {
			ID string `json:"id"`
		} `json:"fish"`
		Records []catch `json:"records"`
	}
	type board struct {
		Success bool    `json:"success"`
		ID      string  `json:"id"`
		Type    string  `json:"type"`
		Locale  string  `json:"locale"`
		Records []group `json:"records"`
	}

	get := func(kind string) board {
		t.Helper()
		v := env.invoke(t, 24, 21, proto.Args524(
			proto.StrVal("absolute"), proto.StrVal(kind), proto.StrVal("zh-CN")))
		raw := mustHex(t, v.Hex)
		var b board
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatalf("24/21 JSON 反序列化失败（字段类型不符？）: %v", err)
		}
		return b
	}

	b := get("DEF")
	if !b.Success || b.ID != "absolute" || b.Type != "DEF" || b.Locale != "zh-CN" {
		t.Fatalf("回显字段不对: %+v", b)
	}
	if len(b.Records) != 2 {
		t.Fatalf("应有两组（bream/perch），实得 %d", len(b.Records))
	}
	// 按 fish_key 升序：bream 在前
	if b.Records[0].Fish.ID != "bream" || b.Records[1].Fish.ID != "perch" {
		t.Fatalf("分组顺序不对: %s, %s", b.Records[0].Fish.ID, b.Records[1].Fish.ID)
	}
	bream := b.Records[0].Records
	if len(bream) != 3 {
		t.Fatalf("bream 应有 3 条（每鱼种上限 3），实得 %d", len(bream))
	}
	if bream[0].Weight != 2000 || bream[1].Weight != 1500 || bream[2].Weight != 1000 {
		t.Fatalf("bream 应按重量降序: %d %d %d",
			bream[0].Weight, bream[1].Weight, bream[2].Weight)
	}
	top := bream[0]
	if top.Location.ID != "level_001_lake" || top.BaitLure.ID != "worm_01" {
		t.Fatalf("水塘/饵 id 不对: %+v", top)
	}
	// 最重那条是 uid 10 的 2000g（exp 22）
	if top.User.ID != 10 || top.User.Avatar == "" || top.User.Skin == "" {
		t.Fatalf("玩家字段不对（avatar/skin 不能为空）: %+v", top.User)
	}
	if top.Exp != 22 || top.Date <= 0 {
		t.Fatalf("exp/date 不对: exp=%d date=%d", top.Exp, top.Date)
	}

	// 手竿记录（TL → tackleCatFloat=1）只应剩浮钓渔获：bream 3 条、没有 perch
	tl := get("TL")
	if len(tl.Records) != 1 || tl.Records[0].Fish.ID != "bream" {
		t.Fatalf("TL 只应有 bream 一组，实得 %+v", tl.Records)
	}

	// 海钓记录（SEA → tackleCatMarine=11）没有数据 → 空数组（不能是 null）
	sea := get("SEA")
	if len(sea.Records) != 0 {
		t.Fatalf("SEA 应为空，实得 %d 组", len(sea.Records))
	}
}
