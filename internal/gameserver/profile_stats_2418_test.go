package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/proto"
)

// TestSocialUserProfileCarriesStatsForOtherPlayer 固定 24/18（玩家简介）的统计页数据：
//   - f1 必须是档案状态块 322（hmdkpndnibj），f0/1440 = 该玩家的累计在线小时；
//   - f2 必须是鱼统计 321（ilhlknehckb），带鱼列表容器 args("129")。
//
// 两档发 null 时客户端解析「玩家简介 → 统计」抛 NullReferenceException，
// 界面显示「发生内部错误。如果问题仍然存在，请联系客服。」
func TestSocialUserProfileCarriesStatsForOtherPlayer(t *testing.T) {
	t.Parallel()
	env := newDLineTestEnv(t, 100) // 会话玩家 100；被查看的玩家 200
	ctx := context.Background()

	if _, err := env.db.EnsureProfile(ctx, 200); err != nil {
		t.Fatal(err)
	}
	// 被查看玩家在线 2 小时 → 统计页「游戏中的天」= 2。
	if err := env.db.AddPlaySecondsKV(ctx, 200, 2*3600); err != nil {
		t.Fatal(err)
	}
	for _, order := range []string{"profile-order-1", "profile-order-2"} {
		if _, err := env.db.SQL.ExecContext(ctx,
			`INSERT INTO cafe_order_completion(uid,order_id,reward_cents,fish_guids_json,completed_at) VALUES(?,?,?,?,?)`,
			200, order, 100, "[]", 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.db.CatchLogInsert(ctx, 200, "loc", 0, "bream", "bream", 1000,
		0.3, "keep", "worm_01", 1, 10, 20, "level_001_lake"); err != nil {
		t.Fatal(err)
	}

	v := env.invoke(t, 24, 18, proto.Args524(proto.U32(uint32(200))))
	// 24/18 是 bytes 包装的 2003 对象：客户端 dispatcher 先把响应体当字节序列
	// 取出再交给消息 reader；直接发对象或 args 列表都会 InvalidCastException。
	inner := decodeWrappedBytes(t, v)
	if inner.Class != "feaidppnpch" {
		t.Fatalf("列表元素应为 feaidppnpch，实得 %s", inner.Class)
	}
	if inner.Fields[0].Num == nil || *inner.Fields[0].Num != 200 {
		t.Fatalf("f0 应回显 uid 200: %+v", inner.Fields[0])
	}

	// f1 = 322：f0 / 1440 = 在线小时数。
	f1 := inner.Fields[1].Val
	if f1 == nil || f1.Class != "kkmhfbeldpg" {
		t.Fatalf("f1 应为 322 kkmhfbeldpg: %+v", f1)
	}
	if days := int64(u64Of(f1.Fields[0].Num)) / 1440; days != 2 {
		t.Fatalf("f1.f0/1440 应为在线小时 2，实得 %d（f0=%d）", days, int64(u64Of(f1.Fields[0].Num)))
	}
	if got := f1.Fields[5].U32(); got != 2 {
		t.Fatalf("f1.f5 应为被查看玩家的咖啡订单数 2，实得 %d", got)
	}
	// 生涯计数卡（f2/f3/f6/f7）必须取**被查看玩家**的计数器，不能是会话玩家
	// 或固定 0。这里给被查看玩家 200 与会话玩家 100 写入不同值，两者互斥。
	for _, c := range []struct {
		who int64
		key string
		val int64
	}{
		{200, "rod_breaks", 3},
		{200, "reel_breaks", 4},
		{200, careerCounterCompetitions, 5},
		{200, careerCounterWins, 6},
		{100, "rod_breaks", 9},
		{100, careerCounterCompetitions, 9},
		{100, careerCounterWins, 9},
	} {
		if _, err := env.db.SQL.ExecContext(ctx,
			`INSERT OR REPLACE INTO player_counters(uid,key,value) VALUES(?,?,?)`,
			c.who, c.key, c.val); err != nil {
			t.Fatal(err)
		}
	}
	v = env.invoke(t, 24, 18, proto.Args524(proto.U32(uint32(200))))
	inner = decodeWrappedBytes(t, v)
	f1 = inner.Fields[1].Val
	for _, c := range []struct {
		idx  int
		name string
		want uint32
	}{
		{2, "损坏的钓竿", 3},
		{3, "损坏的渔轮", 4},
		{6, "已参加赛事", 5},
		{7, "已赢赛事", 6},
	} {
		if got := f1.Fields[c.idx].U32(); got != c.want {
			t.Fatalf("f1.f%d %s 应为被查看玩家的 %d，实得 %d（不能取会话玩家或固定 0）",
				c.idx, c.name, c.want, got)
		}
	}

	// f2 = 321：鱼统计主体，鱼列表容器必须是 args("129") 而不是 null。
	f2 := inner.Fields[2].Val
	if f2 == nil || f2.Class != "jahbacemfof" {
		t.Fatalf("f2 应为 321 jahbacemfof: %+v", f2)
	}
	if got := f2.Fields[0].U32(); got != 1 {
		t.Fatalf("f2.f0 应为总钓获 1，实得 %d", got)
	}
	fishList := f2.Fields[6].Val
	if fishList == nil || fishList.Kind != proto.KindArgs || fishList.Code == nil || *fishList.Code != "129" {
		t.Fatalf("f2.f6 鱼列表应为 args(\"129\"): %+v", fishList)
	}
	if len(fishList.Items) != 1 {
		t.Fatalf("f2.f6 应有一张鱼卡，实得 %d", len(fishList.Items))
	}

	// f3/f5/f6/f7：页签数据数组必须非 null（客户端建模时直接解引用，null 会让
	// 「玩家简介」整窗报“发生内部错误”，八个页签全挂）。
	wantCodes := map[int]string{3: "186", 5: "185", 6: "132", 7: "207"}
	for idx, code := range wantCodes {
		f := inner.Fields[idx].Val
		if f == nil || f.Kind != proto.KindArgs || f.Code == nil || *f.Code != code {
			t.Fatalf("f%d 应为空容器 args(%q): %+v", idx, code, f)
		}
	}
	// f4 是成就徽章墙：我方定稿用 typed_u32arr(311)，数据源 achievement_def +
	// player_achievements（与「统计」3/3 同源），不是资格任务进度。上游改成裸
	// u32 数组的写法会让成就只显示零星几条且名称/图标错乱，不采用。
	if f4 := inner.Fields[4].Val; f4 == nil || f4.Kind != proto.KindTypedU32Arr {
		t.Fatalf("f4 应为 typed_u32arr(311) 成就墙: %+v", inner.Fields[4])
	}
	// f8 是档案唯一的字符串槽 = 房屋场景键（客户端「房子」页签直接拿它加载场景，
	// 填非法值会让 GameLevelLoader 空引用并弹「连接服务器失败」）。
	if f8 := inner.Fields[8].Str; f8 == nil {
		t.Fatalf("f8 应为字符串: %+v", inner.Fields[8])
	}

	// 拥有房屋时 f8 = place_access 里存的房屋 item_id（3/33 写入时就带 _house 后缀，
	// 不能再次拼后缀，否则客户端拿到 xxx_house_house 加载场景失败）。
	if err := env.db.PlaceAccessInsert(ctx, 200, "level_001_lake_house", "house"); err != nil {
		t.Fatal(err)
	}
	v = env.invoke(t, 24, 18, proto.Args524(proto.U32(uint32(200))))
	inner = decodeWrappedBytes(t, v)
	if f8 := inner.Fields[8].Str; f8 == nil || *f8 != "level_001_lake_house" {
		t.Fatalf("f8 应为 owned house 场景键 level_001_lake_house，实得 %+v", f8)
	}

	// 资格（f7）：我方定稿是 C 口径 —— 每阶段 3 条任务全完成才算通过，
	// 连续累计断档即停；只下发「至少通过第一阶段」的分支（f0=分支ID 1..20
	// 查 qlfctn_n_<分支> 名称图标，f1=实际等级，f2=完成时间 FILETIME）。
	// 上游 #697 下发 1..8 全分支（等级 0 占位）的语义与定稿冲突，不采用。
	// 先只完成 4001/4002（阶段 40 缺 4003）→ 没有任何分支通过第一阶段 → f7 空。
	for _, row := range []struct {
		rule int64
		ts   float64
	}{{4001, 100}, {4002, 200}} {
		if _, err := env.db.SQL.ExecContext(ctx,
			`INSERT INTO player_qualifications(uid, rule_id, counted_json, completed_ts) VALUES(?,?, '[]', ?)`,
			200, row.rule, row.ts); err != nil {
			t.Fatal(err)
		}
	}
	v = env.invoke(t, 24, 18, proto.Args524(proto.U32(uint32(200))))
	inner = decodeWrappedBytes(t, v)
	f7 := inner.Fields[7].Val
	if f7 == nil || f7.Kind != proto.KindArgs || f7.Code == nil || *f7.Code != "207" || len(f7.Items) != 0 {
		t.Fatalf("阶段未满时 f7 应为空 args(207)：%+v", f7)
	}

	// 补齐阶段 40 的 4003 → 分支 4 第一阶段集齐，等级 1。
	if _, err := env.db.SQL.ExecContext(ctx,
		`INSERT INTO player_qualifications(uid, rule_id, counted_json, completed_ts) VALUES(?,?, '[]', ?)`,
		200, 4003, 300); err != nil {
		t.Fatal(err)
	}
	v = env.invoke(t, 24, 18, proto.Args524(proto.U32(uint32(200))))
	inner = decodeWrappedBytes(t, v)
	f7 = inner.Fields[7].Val
	if len(f7.Items) != 1 || f7.Items[0].Fields[0].U32() != 4 || f7.Items[0].Fields[1].U32() != 1 {
		t.Fatalf("阶段通关后应只有分支 4 一条且等级 1：%+v", f7)
	}
	// f2 是卡片日期（FILETIME）：阶段 40 三次完成里最晚是 ts=300。
	if got := f7.Items[0].Fields[2].U64(); got != unixToFiletime100ns(300) {
		t.Fatalf("分支 4 日期应为 ts=300 的 FILETIME，实得 %d", got)
	}
}
