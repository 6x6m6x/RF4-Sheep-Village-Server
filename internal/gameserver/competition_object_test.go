package gameserver

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 官服 6/4 创建请求实包形状：args(524)[obj1 idmlhhjaepi, str]。
// 该对象的 f1 是组织者数字 UID，f7 才是人数上限——旧实现用 deepInts()[0]
// 取人数，把 f1 的 UID 当成了 max_members（测试服出现 1000003）。
func TestCompetitionCreateParamsFromOfficialObject(t *testing.T) {
	obj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0:  proto.StrVal(""),
		1:  proto.U32(9607039), // 组织者 UID，绝不能当人数上限
		2:  proto.StrVal("比赛"),
		5:  proto.U32(1),
		6:  proto.U32(1),
		7:  proto.U32(4), // 真正的人数上限
		8:  proto.StrVal("level_019_american_pond"),
		21: proto.U32(11),
		26: proto.StrVal("GL"),
	})
	ctx := &Ctx{Tree: proto.Args(proto.S("524"), obj, proto.StrVal(""))}

	name, mapKey, maxMembers, winCond := competitionCreateParams(ctx, "新竞赛")
	if name != "比赛" || mapKey != "level_019_american_pond" || maxMembers != 4 || winCond != 11 {
		t.Fatalf("按官服对象取参错误: name=%q mapKey=%q maxMembers=%d winCond=%d",
			name, mapKey, maxMembers, winCond)
	}
}

// 退化的散装请求（无赛事对象）仍要工作，且人数被钳制在合理范围，
// 防止旧客户端把 UID 塞进来再次污染 max_members。
func TestCompetitionCreateParamsFallbackClampsMaxMembers(t *testing.T) {
	ctx := &Ctx{Tree: proto.Args(proto.S("524"), proto.StrVal("散装比赛"), proto.StrVal("level_002_kirzah_river"), proto.U32(1000003))}
	_, _, maxMembers, _ := competitionCreateParams(ctx, "新竞赛")
	if maxMembers != 100 {
		t.Fatalf("散装请求的异常人数应回退为 100，实得 %d", maxMembers)
	}
}

// 比赛对象必须按官服实包填充：f1=组织者 UID、f23=args(5) 参赛者数组。
// 这两项此前分别为随机 hex id 数值与 null，直接导致面板"组织者空/参赛者0/按钮不可用"。
func TestBuildCompetitionObjectOfficialShape(t *testing.T) {
	c := &store.Competition{
		ID:          "0123456789abcdef0123456789abcdef",
		Name:        "比赛",
		State:       store.CompetitionCreated,
		Owner:       1000003,
		MapKey:      "level_002_kirzah_river",
		MaxMembers:  4,
		CondJSON:    `{"win_cond":2}`,
		DurationSec: 3600,
		Members: []store.CompetitionMember{
			{UID: 1000003, Team: 0, Ready: false},
			{UID: 1000005, Team: 1, Ready: true},
		},
	}
	obj := buildCompetitionObject(c)
	if obj.Class != "idmlhhjaepi" || len(obj.Fields) < 24 {
		t.Fatalf("赛事对象类/字段数异常: class=%q fields=%d", obj.Class, len(obj.Fields))
	}
	if got := obj.Fields[1].Num; got == nil || *got != 1000003 {
		t.Fatalf("f1 应为组织者 UID 1000003，实得 %v", got)
	}
	if got := obj.Fields[7].Num; got == nil || *got != 4 {
		t.Fatalf("f7 应为人数上限 4，实得 %v", got)
	}
	if got := obj.Fields[5].Num; got == nil || *got != 1 {
		t.Fatalf("f5 应为赛事形式 1，实得 %v", got)
	}

	memberList := obj.Fields[23].Val
	if memberList == nil || memberList.Kind != proto.KindArgs ||
		memberList.Code == nil || *memberList.Code != "5" {
		t.Fatalf("f23 应为 args(5) 参赛者数组，实得 %+v", memberList)
	}
	if len(memberList.Items) != 2 {
		t.Fatalf("f23 应有 2 名参赛者，实得 %d", len(memberList.Items))
	}
	first := memberList.Items[0]
	if first.Class != "khkhngaihbk" || len(first.Fields) != 3 {
		t.Fatalf("参赛者元素形状错误: class=%q fields=%d", first.Class, len(first.Fields))
	}
	if got := first.Fields[0].Num; got == nil || *got != 1000003 {
		t.Fatalf("参赛者 f0 应为 UID 1000003，实得 %v", got)
	}
	// 官服实包中房主恒为已准备(f2=2)，未准备的普通参赛者才是 f2=1；
	// 房主 f2=1 会导致客户端始终灰掉"开始比赛"按钮。
	if got := first.Fields[2].Num; got == nil || *got != 2 {
		t.Fatalf("房主 f2 应恒为 2，实得 %v", got)
	}
	if got := memberList.Items[1].Fields[2].Num; got == nil || *got != 2 {
		t.Fatalf("已准备参赛者 f2 应为 2，实得 %v", got)
	}
}

// 官服 6/16.f3 是显示态而非库内 state：创建/未全员准备=1，全员准备=5，
// 开赛=2。2026-11-28 r2/r3 两轮抓包里，全员准备后的两条推送仅 f3 不同。
func TestBuildCompetitionObjectDisplayStateF3(t *testing.T) {
	const owner, player = 3506384, 1225255
	base := &store.Competition{
		ID: "x", State: store.CompetitionRegistration, Owner: owner,
		MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 1800,
	}
	cases := []struct {
		name    string
		state   int64
		members []store.CompetitionMember
		want    uint64
	}{
		{"仅房主已准备", store.CompetitionRegistration,
			[]store.CompetitionMember{{UID: owner, Team: 1, Ready: true}}, 1},
		{"玩家未准备", store.CompetitionRegistration,
			[]store.CompetitionMember{{UID: player, Team: 0, Ready: false}, {UID: owner, Team: 1, Ready: true}}, 1},
		{"全员准备", store.CompetitionRegistration,
			[]store.CompetitionMember{{UID: player, Team: 0, Ready: true}, {UID: owner, Team: 1, Ready: true}}, 5},
		{"已开赛", store.CompetitionRunning,
			[]store.CompetitionMember{{UID: player, Team: 0, Ready: true}, {UID: owner, Team: 1, Ready: true}}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := *base
			c.State = tc.state
			c.Members = tc.members
			got := buildCompetitionObject(&c).Fields[3].Num
			if got == nil || *got != tc.want {
				t.Fatalf("f3=%v want %d", got, tc.want)
			}
		})
	}
}

// 官服 6/16 全流程实包 seq925：房主 UID 3506384 大于玩家 1225255，
// 但成员数组按 UID 升序下发——玩家在前、房主在后；房主 f1=1、f2=2。
// 之前把房主强制排第一与官服相反，客户端按位次识别参赛者时开始按钮仍灰。
func TestBuildCompetitionObjectMembersSortedByUID(t *testing.T) {
	const owner, player = 3506384, 1225255
	c := &store.Competition{
		ID: "x", State: store.CompetitionRegistration, Owner: owner,
		MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 1800,
		Members: []store.CompetitionMember{
			{UID: player, Team: 0, Ready: true},
			{UID: owner, Team: 1, Ready: true},
		},
	}
	items := buildCompetitionObject(c).Fields[23].Val.Items
	if len(items) != 2 {
		t.Fatalf("应有 2 名成员，实得 %d", len(items))
	}
	if got := *items[0].Fields[0].Num; got != player {
		t.Fatalf("成员应按 UID 升序，首位应为玩家 %d，实得 %d", player, got)
	}
	if got := *items[1].Fields[0].Num; got != owner {
		t.Fatalf("次位应为房主 %d，实得 %d", owner, got)
	}
	// 房主恒为队长 f1=1、已准备 f2=2。
	if got := *items[1].Fields[1].Num; got != 1 {
		t.Fatalf("房主 f1 应为 1，实得 %d", got)
	}
	if got := *items[1].Fields[2].Num; got != 2 {
		t.Fatalf("房主 f2 应为 2，实得 %d", got)
	}
}

// 官服房主完整路径：创建后房主即队长(f1=1)且已准备(f2=2)，全员准备后
// 6/12 不带比赛 ID 发起，服务端从 owner 反查并切到进行态。
// 老赛事漏写成员行时也必须能开始，否则表现为"点了开始没反应"。
func TestCompetitionOwnerStartWithoutMemberRow(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, err := env.db.SQL.Exec(`DELETE FROM competition_member WHERE comp_id=?`, compID); err != nil {
		t.Fatal(err)
	}

	legacy := &store.Competition{
		ID: compID, Name: "杯赛", State: store.CompetitionRegistration,
		Owner: 1000003, MapKey: "level_a", MaxMembers: 4,
		CondJSON: `{"win_cond":2}`, DurationSec: 3600,
	}
	obj := buildCompetitionObject(legacy)
	rows := obj.Fields[23].Val.Items
	if len(rows) != 1 || rows[0].Fields[0].Num == nil || *rows[0].Fields[0].Num != 1000003 ||
		*rows[0].Fields[1].Num != 1 || *rows[0].Fields[2].Num != 2 {
		t.Fatalf("缺成员行时仍应把房主作为队长(f1=1,f2=2)下发，实得 %+v", rows)
	}

	env.invoke(t, 6, 12, proto.Args524())
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil || c == nil || c.State != store.CompetitionRunning {
		t.Fatalf("6/12 应把老赛事切到进行态，实得 %+v err=%v", c, err)
	}
}

// 官服 6/8 退出请求是空 args(524)，6/10 只带一个 bool，都不带比赛 ID。
// 旧实现用 firstCompetitionID 取 str[0] 得到空串，退出/准备静默失败，
// 客户端面板状态机收不到正确响应 → 按 N 无法返回 / ESC 黑屏。
func TestCompetitionCommandsWithoutIDUseCurrentMembership(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str

	// 6/10 官服形状：args(524)[bool]。不带 ID，必须按 uid 找到比赛并落库。
	env.invoke(t, 6, 10, proto.Args524(proto.Bool(true)))
	c, err := env.db.GetCompetition(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Members) != 1 || !c.Members[0].Ready {
		t.Fatalf("6/10 空ID准备未生效: members=%+v", c.Members)
	}

	// 6/8 官服形状：空 args(524)。不带 ID，必须真正退出。
	// 最后一个成员退出时整场赛事会被清理（见 LeaveCompetition），故应查不到。
	env.invoke(t, 6, 8, proto.Args524())
	c, err = env.db.GetCompetition(ctx, compID)
	if err == nil && c != nil {
		t.Fatalf("6/8 空ID退出未生效: 赛事仍存在 members=%+v", c.Members)
	}
	remaining, err := env.db.ListCompetitions(ctx, nil)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("6/8 退出后应无赛事，实得 %d err=%v", len(remaining), err)
	}
}

// 已在比赛中再次点"参加比赛"时，官服 6/7 回完整赛事对象而非 null。
// 本地早先走 JoinCompetition 幂等分支已能回对象；此测试锁定"绝不回 null"，
// 防止客户端把 null 当赛事消失而卡死面板。
func TestCompetitionJoinAlreadyMemberReturnsObject(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str

	again := env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	if again.Kind != proto.KindObj || again.Class != "idmlhhjaepi" {
		t.Fatalf("6/7 重复参加应回赛事对象，实得 kind=%s class=%q", again.Kind, again.Class)
	}
	if again.Fields[0].Str == nil || *again.Fields[0].Str != compID {
		t.Fatalf("6/7 重复参加回包 ID 错误: %v", again.Fields[0].Str)
	}
}

// 编辑参数若发对象形状（与 6/4 同），必须按 f0 取 ID、按字段位取参数；
// 对象 f0 为空时按 uid 反查自己所在赛事，不能误取赛事名称当 ID。
func TestCompetitionEditFromObject(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str

	// f0 带正确 ID，f2 改名称、f7 改人数、f21 改胜负判定。
	editObj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0:  proto.StrVal(compID),
		2:  proto.StrVal("新名称"),
		7:  proto.U32(8),
		8:  proto.StrVal("level_b"),
		21: proto.U32(5),
	})
	edited := env.invoke(t, 6, 5, proto.Args524(editObj))
	if edited.Kind != proto.KindObj || edited.Class != "idmlhhjaepi" {
		t.Fatalf("6/5 编辑应回赛事对象，实得 kind=%s class=%q", edited.Kind, edited.Class)
	}
	c, err := env.db.GetCompetition(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "新名称" || c.MaxMembers != 8 || c.MapKey != "level_b" {
		t.Fatalf("6/5 编辑未生效: name=%q max=%d map=%q", c.Name, c.MaxMembers, c.MapKey)
	}
	if c.CondJSON != `{"win_cond":5}` {
		t.Fatalf("6/5 胜负判定未生效: %s", c.CondJSON)
	}

	// f0 为空时按 uid 反查当前赛事（不发散装字符串），仍应编辑成功。
	editNoID := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		2: proto.StrVal("再改名"),
		7: proto.U32(6),
	})
	env.invoke(t, 6, 5, proto.Args524(editNoID))
	c, err = env.db.GetCompetition(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "再改名" || c.MaxMembers != 6 {
		t.Fatalf("6/5 无ID编辑未生效: name=%q max=%d", c.Name, c.MaxMembers)
	}
}

// 结果对象 kabpkpdlcbc 按官服 6/3/6/18 实包字段形状构造：
// 外层 f0=args(8) 条目数组、f1=BYTE 0、f2/f3=null；
// 条目 dfilcinmdha 的 f0 是「名次」、f1(OPT)=奖励标志、f2(U64)=奖励数额、
// f5=uid、f6=队伍、f7=2，f4=fnjglfejkeg{null,U32}。
// 依据 2026-11-27 有分数实包 win5 seq5661（4 条 1/1/5100 · 2/0/0 · 3/0/0 · 4/0/0），
// 用户口述 UID3506384=第二名互证 f0=名次。
func TestBuildCompetitionResultsObjectOfficialShape(t *testing.T) {
	standings := []competitionStanding{
		{UID: 1225255, Team: 0, Score: 16, BestWeight: 806, BestGrade: 3},
		{UID: 3506384, Team: 1, Score: 13, BestWeight: 872, BestGrade: 2},
	}
	obj := buildCompetitionResultsObject(7, store.CompetitionFinished, standings, 3506384, 5100)

	if obj.Class != "kabpkpdlcbc" || obj.TypeID != 4 || len(obj.Fields) != 4 {
		t.Fatalf("外层应为 kabpkpdlcbc/4/4字段, 实得 %s/%d/%d", obj.Class, obj.TypeID, len(obj.Fields))
	}
	entries := obj.Fields[0].Val
	if entries == nil || entries.Kind != proto.KindArgs ||
		entries.Code == nil || *entries.Code != "8" {
		t.Fatalf("f0 应为 args(8), 实得 %+v", entries)
	}
	if len(entries.Items) != 2 {
		t.Fatalf("f0 应有 2 条成绩, 实得 %d", len(entries.Items))
	}
	// f1 恒 BYTE 0, f2/f3 恒 null。
	if got := obj.Fields[1].Num; got == nil || *got != 0 {
		t.Fatalf("外层 f1 应为 0, 实得 %v", got)
	}
	if obj.Fields[2].Val == nil || obj.Fields[2].Val.Kind != proto.KindNull ||
		obj.Fields[3].Val == nil || obj.Fields[3].Val.Kind != proto.KindNull {
		t.Fatalf("外层 f2/f3 应为 null, 实得 %+v / %+v", obj.Fields[2].Val, obj.Fields[3].Val)
	}
	first := entries.Items[0]
	if first.Class != "dfilcinmdha" || first.TypeID != 6 || len(first.Fields) != 8 {
		t.Fatalf("条目应为 dfilcinmdha/6/8字段, 实得 %s/%d/%d", first.Class, first.TypeID, len(first.Fields))
	}
	// 有分数：f0=名次（1/2）；f1 仅第一名=1；f2 仅第一名=奖池。
	assertField := func(label string, f *proto.Field, want uint64) {
		if f == nil || f.Num == nil || *f.Num != want {
			t.Fatalf("%s 应为 %d, 实得 %+v", label, want, f)
		}
	}
	assertField("第一名 f0 名次", &first.Fields[0], 1)
	assertField("第一名 f1 奖励标志", &first.Fields[1], 1)
	assertField("第一名 f2 奖励数额", &first.Fields[2], 5100)
	assertField("第一名 f5 uid", &first.Fields[5], 1225255)
	assertField("第一名 f6 队伍", &first.Fields[6], 0)
	assertField("第一名 f7", &first.Fields[7], 2)
	second := entries.Items[1]
	assertField("第二名 f0 名次", &second.Fields[0], 2)
	assertField("第二名 f1 奖励标志", &second.Fields[1], 0)
	assertField("第二名 f2 奖励数额", &second.Fields[2], 0)
	assertField("第二名 f5 uid", &second.Fields[5], 3506384)
	reward := first.Fields[4].Val
	if reward == nil || reward.Class != "fnjglfejkeg" || len(reward.Fields) != 2 {
		t.Fatalf("f4 应为 fnjglfejkeg{null,U32}, 实得 %+v", reward)
	}
	if reward.Fields[0].Val == nil || reward.Fields[0].Val.Kind != proto.KindNull {
		t.Fatalf("fnjglfejkeg.f0 应为 null, 实得 %+v", reward.Fields[0].Val)
	}
	// win8 全程场实包证实 f4.f1 = 本场分数（不是 0、不是名次积分）。
	assertField("第一名 f4.f1 本场分数", &reward.Fields[1], 16)
	secondReward := second.Fields[4].Val
	if secondReward == nil || len(secondReward.Fields) != 2 {
		t.Fatalf("第二名 f4 应为 fnjglfejkeg, 实得 %+v", secondReward)
	}
	assertField("第二名 f4.f1 本场分数", &secondReward.Fields[1], 13)
}

// LM1 官服 6/18 实包（2026-11-28 lm1_result.jsonl seq938）：cond=10 限定
// stickleback_threesp，冠军 fnjglfejkeg.f0=args(9)[pdoehjijlah]、f1=0；
// 分数栏显示的是 f0 里那条最小单尾鱼的重量 20g，不是 f1。本地此前对
// 所有 cond 都填 f0=null/f1=Score，客户端读不到鱼重。此例逐字段对拍。
func TestBuildCompetitionResultsObjectLM1KeyFish(t *testing.T) {
	keyFish := &competitionCatch{
		FishKey: "stickleback_threesp", WeightG: 20, Grade: 1,
		TS: 1700000000, Loc: "level_006_ladoga",
	}
	standings := []competitionStanding{
		{UID: 3506384, Team: 1, Score: 20, KeyFish: keyFish},
		{UID: 1225255, Team: 0, Score: 0, KeyFish: nil}, // 无渔获，官服 f0=null/f1=0
	}
	obj := buildCompetitionResultsObject(10, store.CompetitionFinished, standings, 3506384, 170)
	entries := obj.Fields[0].Val.Items
	if len(entries) != 2 {
		t.Fatalf("应有 2 条成绩, 实得 %d", len(entries))
	}

	// 冠军：f0=1 名次、f1=1 奖励标志、f2=170 奖池。
	champ := entries[0]
	for f, want := range map[int]uint64{0: 1, 1: 1, 2: 170, 5: 3506384, 6: 1, 7: 2} {
		if got := champ.Fields[f].Num; got == nil || *got != want {
			t.Fatalf("冠军 f%d 应为 %d, 实得 %v", f, want, got)
		}
	}
	reward := champ.Fields[4].Val
	if reward == nil || reward.Class != "fnjglfejkeg" || len(reward.Fields) != 2 {
		t.Fatalf("冠军 f4 应为 fnjglfejkeg, 实得 %+v", reward)
	}
	// f1 恒 0 —— 分数栏读 f0 里的鱼重，不能把 Score 塞进 f1。
	if got := reward.Fields[1].Num; got == nil || *got != 0 {
		t.Fatalf("LM1 f4.f1 应为 0, 实得 %v", got)
	}
	arg := reward.Fields[0].Val
	if arg == nil || arg.Kind != proto.KindArgs || arg.Code == nil || *arg.Code != "9" || len(arg.Items) != 1 {
		t.Fatalf("LM1 f4.f0 应为 args(9)[pdoehjijlah], 实得 %+v", arg)
	}
	fish := arg.Items[0]
	if fish.Class != "pdoehjijlah" || len(fish.Fields) != 11 {
		t.Fatalf("鱼详情应为 pdoehjijlah/11字段, 实得 %s/%d", fish.Class, len(fish.Fields))
	}
	assertStr := func(f int, want string) {
		if got := fish.Fields[f].Str; got == nil || *got != want {
			t.Fatalf("鱼详情 f%d 应为 %q, 实得 %v", f, want, got)
		}
	}
	assertNum := func(f int, want uint64) {
		if got := fish.Fields[f].Num; got == nil || *got != want {
			t.Fatalf("鱼详情 f%d 应为 %d, 实得 %v", f, want, got)
		}
	}
	assertStr(0, "stickleback_threesp") // f0 鱼种 key
	assertNum(1, 3506384)               // f1 玩家 UID
	assertNum(2, 20)                    // f2 重量 g = 分数栏显示值
	assertNum(3, 1)                     // f3 尺寸档 Small
	assertNum(4, 1012202996)            // f4 线重：官服样本默认
	assertNum(5, 0)
	assertStr(6, "level_006_ladoga") // f6 钓点
	assertNum(7, 0)
	assertNum(8, 3)  // 钓组类别 Bottom：官服样本默认
	assertNum(9, 10) // 竿类 Feeder：官服样本默认
	assertNum(10, 12)

	// 无渔获成员：官服 f4={null, 0}，不能凭空造鱼详情。
	loserReward := entries[1].Fields[4].Val
	if loserReward == nil || len(loserReward.Fields) != 2 {
		t.Fatalf("无渔获成员 f4 应为 fnjglfejkeg, 实得 %+v", loserReward)
	}
	if loserReward.Fields[0].Val == nil || loserReward.Fields[0].Val.Kind != proto.KindNull {
		t.Fatalf("无渔获成员 f4.f0 应为 null, 实得 %+v", loserReward.Fields[0].Val)
	}
	if got := loserReward.Fields[1].Num; got == nil || *got != 0 {
		t.Fatalf("无渔获成员 f4.f1 应为 0, 实得 %v", got)
	}
}

// 单尾类四种 cond 都要把决定名次的那尾鱼放进 f0；聚合类维持 null/Score。
func TestCompetitionKeyFishSelection(t *testing.T) {
	catches := []competitionCatch{
		{FishKey: "bream", WeightG: 1200, Loc: "loc_a"},
		{FishKey: "perch", WeightG: 9000, Loc: "loc_b"},
		{FishKey: "bream", WeightG: 1600, Loc: "loc_c"},
		{FishKey: "bream", WeightG: 800, Loc: "loc_d"},
	}
	cases := []struct {
		name string
		cond int64
		keys []string
		want string // 期望鱼种:重量:钓点
	}{
		{"MM1=选定鱼种最重", 1, []string{"bream"}, "bream:1600:loc_c"},
		{"MM=全场最重", 2, nil, "perch:9000:loc_b"},
		{"LM1=尾数最多鱼种最轻", 10, nil, "bream:800:loc_d"},
		{"LM=全场最轻", 11, nil, "bream:800:loc_d"},
		{"MM1 无 fishKeys 退化全场最重", 1, nil, "perch:9000:loc_b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fish := competitionKeyFish(tc.cond, tc.keys, catches)
			if fish == nil {
				t.Fatalf("cond=%d 应选出关键鱼, 实得 nil", tc.cond)
			}
			got := fish.FishKey + ":" + fmt.Sprint(fish.WeightG) + ":" + fish.Loc
			if got != tc.want {
				t.Fatalf("cond=%d 关键鱼应为 %s, 实得 %s", tc.cond, tc.want, got)
			}
			// f0 里的重量必须与本地计分一致，否则名次与显示对不上。
			if score := competitionScore(tc.cond, tc.keys, catches); score != fish.WeightG {
				t.Fatalf("cond=%d 关键鱼重量 %d 与计分 %d 不一致", tc.cond, fish.WeightG, score)
			}
		})
	}
	// 聚合类没有关键鱼，仍走 null/Score。
	for _, cond := range []int64{3, 4, 5, 6, 7, 8} {
		if fish := competitionKeyFish(cond, nil, catches); fish != nil {
			t.Fatalf("聚合类 cond=%d 不应有关键鱼, 实得 %+v", cond, fish)
		}
	}
}

// 平局包（11-26 official_match）两人 0 分，官服 f0/f1/f2 全填 0，无名次无奖励。
func TestBuildCompetitionResultsObjectDrawAllZero(t *testing.T) {
	standings := []competitionStanding{
		{UID: 1225255, Team: 0, Score: 0},
		{UID: 3506384, Team: 1, Score: 0},
	}
	obj := buildCompetitionResultsObject(7, store.CompetitionFinished, standings, 3506384, 5100)
	entries := obj.Fields[0].Val
	for i, it := range entries.Items {
		for f, want := range map[int]uint64{0: 0, 1: 0, 2: 0} {
			v := it.Fields[f]
			if v.Num == nil || *v.Num != want {
				t.Fatalf("平局第%d条 f%d 应为 %d, 实得 %+v", i, f, want, v)
			}
		}
	}
}

// 门票 f10（U64 银币）与限定鱼种 f22（bytes 数组）从 CondJSON 回显到赛事对象。
// 官服银币门票实包 f10=100；鱼种数组元素 hex 即鱼种 key 的 ASCII（c_bleak）。
func TestBuildCompetitionObjectFeeAndFishKeys(t *testing.T) {
	c := &store.Competition{
		ID: "id", Name: "比赛", State: store.CompetitionCreated, Owner: 1,
		CondJSON: `{"win_cond":7,"entry_fee":100,"fish_keys":["635f626c65616b"]}`,
	}
	obj := buildCompetitionObject(c)
	if got := obj.Fields[10].Num; got == nil || *got != 100 {
		t.Fatalf("f10 门票应为 100, 实得 %v", got)
	}
	arr := obj.Fields[22].Val
	if arr == nil || arr.Kind != proto.KindArray || len(arr.Items) != 1 {
		t.Fatalf("f22 应为 array(bytes), 实得 %+v", arr)
	}
	if arr.Items[0].Hex != hex.EncodeToString([]byte("c_bleak")) {
		t.Fatalf("f22 鱼种 key 错误: %q", arr.Items[0].Hex)
	}
}

// 奖池公式（2026-11-27 win5 实包 + 用户口述互证）：
// 门票 f10=1500（协议单位，1 银币=100，即 15 银币/人）× 4 人 = 6000（60 银币），
// 扣 15% 手续费 900（9 银币）→ 冠军 f2 = 赛事对象 f24 = 5100（51 银币）。
func TestCompetitionPrizePoolFormula(t *testing.T) {
	fourMembers := []store.CompetitionMember{
		{UID: 8501841}, {UID: 9111303}, {UID: 3506384}, {UID: 6408962},
	}
	c := &store.Competition{CondJSON: `{"win_cond":7,"entry_fee":1500}`, Members: fourMembers}
	if got := competitionPrizePool(c); got != 5100 {
		t.Fatalf("15银币门票×4人扣15%%手续费应为 5100, 实得 %d", got)
	}
	// 赛事对象 f24 必须与冠军奖励同源，都显示 5100。
	obj := buildCompetitionObject(c)
	if got := obj.Fields[24].Num; got == nil || *got != 5100 {
		t.Fatalf("赛事对象 f24 奖池应为 5100, 实得 %v", got)
	}
	// 结果对象冠军 f2 取同一函数的结果。
	standings := []competitionStanding{
		{UID: 6408962, Score: 10, BestWeight: 1000},
		{UID: 3506384, Score: 8, BestWeight: 900},
	}
	res := buildCompetitionResultsObject(7, store.CompetitionFinished, standings, 3506384, competitionPrizePool(c))
	first := res.Fields[0].Val.Items[0]
	if got := first.Fields[2].Num; got == nil || *got != 5100 {
		t.Fatalf("冠军 f2 奖金额应为 5100, 实得 %v", got)
	}
	if got := first.Fields[0].Num; got == nil || *got != 1 {
		t.Fatalf("冠军 f0 名次应为 1, 实得 %v", got)
	}
	// 人数变化与零值分支：3 人 → 3825；无成员/免门票 → 0。
	c.Members = fourMembers[:3]
	if got := competitionPrizePool(c); got != 3825 {
		t.Fatalf("3人奖池应为 3825, 实得 %d", got)
	}
	c.Members = nil
	if got := competitionPrizePool(c); got != 0 {
		t.Fatalf("无成员奖池应为 0, 实得 %d", got)
	}
	free := &store.Competition{CondJSON: `{"win_cond":2}`, Members: fourMembers}
	if got := competitionPrizePool(free); got != 0 {
		t.Fatalf("免门票奖池应为 0, 实得 %d", got)
	}
	// CondJSON.prize_pool 手工覆盖优先。
	fixed := &store.Competition{CondJSON: `{"win_cond":2,"entry_fee":1500,"prize_pool":777}`, Members: fourMembers}
	if got := competitionPrizePool(fixed); got != 777 {
		t.Fatalf("手工奖池覆盖应为 777, 实得 %d", got)
	}
}

// 无门票/无限定鱼种时，f10 仍回显 U64(0)、f22 回 null（与官服默认实包一致）。
func TestBuildCompetitionObjectEmptyFeeAndFishKeys(t *testing.T) {
	obj := buildCompetitionObject(&store.Competition{ID: "id", CondJSON: `{"win_cond":2}`})
	if got := obj.Fields[10].Num; got == nil || *got != 0 {
		t.Fatalf("f10 空门票应为 0, 实得 %v", got)
	}
	if obj.Fields[22].Val == nil || obj.Fields[22].Val.Kind != proto.KindNull {
		t.Fatalf("f22 无限定应为 null, 实得 %+v", obj.Fields[22].Val)
	}
}

// 6/4 创建 + 6/7 加入按门票真实扣银币（协议路径端到端）。
// 门票与 profile.silver 同为协议单位：1500=15 银币，余额不足时创建回 null 且不扣钱。
func TestCompetitionHandlersDebitEntryFee(t *testing.T) {
	const ownerUID, joinerUID = 1000101, 1000102
	setSilver := func(db *store.DB, uid, silver int64) {
		_, err := db.SQL.ExecContext(context.Background(), `
			INSERT INTO profile(uid, name, silver, created_ts, updated_ts)
			VALUES(?, 'player', ?, 1, 1)
			ON CONFLICT(uid) DO UPDATE SET silver=excluded.silver`, uid, silver)
		if err != nil {
			t.Fatal(err)
		}
	}
	silverOf := func(db *store.DB, uid int64) int64 {
		var n int64
		if err := db.SQL.QueryRowContext(context.Background(), `SELECT silver FROM profile WHERE uid=?`, uid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	feeObj := func(name string) *proto.Value {
		return wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
			0: proto.StrVal(""), 2: proto.StrVal(name), 7: proto.U32(4),
			8: proto.StrVal("level_a"), 10: proto.U64(1500), 21: proto.U32(7),
		})
	}

	env := newDLineTestEnv(t, ownerUID)
	registerCompetitionHandlers(env.srv.dispatch)
	setSilver(env.db, ownerUID, 5000)

	created := env.invoke(t, 6, 4, proto.Args524(feeObj("收费赛"), proto.StrVal("")))
	if created == nil || created.Fields[0].Str == nil {
		t.Fatalf("创建收费赛失败: %+v", created)
	}
	compID := *created.Fields[0].Str
	if got := silverOf(env.db, ownerUID); got != 3500 {
		t.Fatalf("6/4 创建者应扣 1500 门票, 余额实得 %d", got)
	}

	// 切换会话到加入者，6/7 携带比赛 ID 报名。
	env.sess.Userid = joinerUID
	setSilver(env.db, joinerUID, 2000)
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	if got := silverOf(env.db, joinerUID); got != 500 {
		t.Fatalf("6/7 加入者应扣 1500 门票, 余额实得 %d", got)
	}

	// 余额不足：创建回 null，不扣钱、不生成比赛。
	env.sess.Userid = ownerUID
	setSilver(env.db, ownerUID, 100)
	poor := env.invoke(t, 6, 4, proto.Args524(feeObj("穷赛"), proto.StrVal("")))
	if poor == nil || poor.Kind != proto.KindNull {
		t.Fatalf("余额不足时创建应回 null, 实得 %+v", poor)
	}
	if got := silverOf(env.db, ownerUID); got != 100 {
		t.Fatalf("余额不足不应扣钱, 实得 %d", got)
	}
}

// 6/4 创建对象里的门票 f10 与鱼种 f22 必须存进 CondJSON，并被回显。
// 实包 call223（银币门票）f10=100；6/5 编辑实包 call186 f22=[c_bleak]。
func TestCompetitionCreateStoresFeeAndFishKeys(t *testing.T) {
	fishKey := hex.EncodeToString([]byte("c_bleak"))
	obj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0:  proto.StrVal(""),
		2:  proto.StrVal("银币赛"),
		7:  proto.U32(4),
		8:  proto.StrVal("level_a"),
		10: proto.U64(100),
		21: proto.U32(7),
		22: proto.ArrayOf([]string{fishKey}),
	})
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	created := env.invoke(t, 6, 4, proto.Args524(obj, proto.StrVal("")))
	compID := *created.Fields[0].Str
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil {
		t.Fatal(err)
	}
	cond := competitionCondOf(c)
	if cond.WinCond != 7 || cond.EntryFee != 100 || len(cond.FishKeys) != 1 || cond.FishKeys[0] != fishKey {
		t.Fatalf("CondJSON 存取错误: %+v", cond)
	}
	// 回显：门票与鱼种应出现在返回对象里。
	if got := created.Fields[10].Num; got == nil || *got != 100 {
		t.Fatalf("创建回包 f10 门票应为 100, 实得 %v", got)
	}
	arr := created.Fields[22].Val
	if arr == nil || arr.Kind != proto.KindArray || len(arr.Items) != 1 || arr.Items[0].Hex != fishKey {
		t.Fatalf("创建回包 f22 鱼种错误: %+v", arr)
	}
}

// 计分口径定版（用户 2026-11-27）：TM=全部总重、TM1=选定鱼种总重、
// MM=全场最大单尾、MM1=选定鱼种最大单尾。用混合鱼种样本把四者彻底区分。
func TestCompetitionScoreCondSemantics(t *testing.T) {
	catches := []competitionCatch{
		{FishKey: "bream", WeightG: 1200}, // 选定鱼种：总重 2800，最大单尾 1600
		{FishKey: "perch", WeightG: 9000}, // 非选定鱼种：全场最大单尾 9000
		{FishKey: "bream", WeightG: 1600},
		{FishKey: "roach", WeightG: 700},
	}
	fishKeys := []string{"bream"}
	// 全部总重 = 1200+9000+1600+700 = 12500；全场最大单尾 = 9000
	// 选定鱼种总重 = 2800；选定鱼种最大单尾 = 1600
	cases := []struct {
		name   string
		cond   int64
		keys   []string
		expect int64
	}{
		{"MM1=选定鱼种最大单尾", 1, fishKeys, 1600},
		{"MM=全场最大单尾", 2, fishKeys, 9000},
		{"TM1=选定鱼种总重", 7, fishKeys, 2800},
		{"TM=全部总重(不分鱼种)", 8, fishKeys, 12500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := competitionScore(tc.cond, tc.keys, catches)
			if got != tc.expect {
				t.Fatalf("cond=%d 期望 %d, 实得 %d", tc.cond, tc.expect, got)
			}
		})
	}
	// 历史赛事 CondJSON 未存 fishKeys 时退化：MM1→全场最大单尾、TM1→全部总重。
	if got := competitionScore(1, nil, catches); got != 9000 {
		t.Fatalf("cond=1 无 fishKeys 应退化为全场最大单尾 9000, 实得 %d", got)
	}
	if got := competitionScore(7, nil, catches); got != 12500 {
		t.Fatalf("cond=7 无 fishKeys 应退化为全部总重 12500, 实得 %d", got)
	}
}

// win8 全程场实包对拍（2026-11-27）：cond=7(TM1) 限定欧鳊 bream，
// f22=hex "627265616d"=ASCII bream、门票 100、奖池 680。全场 256 条 6/15 f0=3
// 渔获全是 bream（无其他鱼种），8 人中 7 人 f4.f1 精确等于各玩家 bream 总重；
// UID 3506384 实包 f4.f1=54302、抓包聚合 49810g，差 4492g 系抓包漏几帧，不纳入精确断言。
// 注意：本场全是 bream，只能证实"TM1=选定鱼种总重"，无法区分 TM1 与 TM（全算）；
// 两者的区分由 TestCompetitionScoreCondSemantics 的混合鱼种样本覆盖。
func TestCompetitionScoreWin8RealCapture(t *testing.T) {
	real := []struct {
		uid    int64
		breamG int64
		f4f1   int64
	}{
		{5593410, 67035, 67035},
		{9305330, 65532, 65532},
		{7216690, 60088, 60088},
		{9688425, 42170, 42170},
		{9612726, 27301, 27301},
		{7520652, 26353, 26353},
		{6177003, 22420, 22420},
	}
	for _, r := range real {
		catches := []competitionCatch{{FishKey: "bream", WeightG: r.breamG}}
		got := competitionScore(7, []string{"bream"}, catches)
		if got != r.f4f1 {
			t.Fatalf("UID %d: cond=7(TM1/欧鳊) 期望 f4.f1=%d, 实得 %d", r.uid, r.f4f1, got)
		}
	}
}

// 2026-11-30 官服 6/16 实包（logs/net_capture_20261130.jsonl，130 帧逐项编辑）：
// 四组规则限制落在 idmlhhjaepi 的 f15/f16(渔具种类)、f17/f18(鱼竿)、
// f19/f20(渔竿强力)、f29/f30(钓组)，每组 OPT 开关 + BYTE 值。
// 最终帧 f15=1/f16=5(浮子)、f17=1/f18=59(手竿)、f19=1/f20=16(超轻型)、
// f29=1/f30=10(固定浮标钓组)。此前本地这 8 位恒 0 → 客户端规则限制失效。
func TestCompetitionRestrictionsCreateEditRoundTrip(t *testing.T) {
	env := newDLineTestEnv(t, 3506384)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	// 6/4 创建：带四组限制的完整赛事对象。
	createObj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		2:  proto.StrVal("杯赛"),
		7:  proto.U32(4),
		8:  proto.StrVal("level_006_ladoga"),
		21: proto.U32(5),
		15: proto.U32(1), 16: proto.U32(1), // 渔具种类
		17: proto.U32(1), 18: proto.U32(1), // 鱼竿
		19: proto.U32(1), 20: proto.U32(3), // 渔竿强力
		29: proto.U32(1), 30: proto.U32(1), // 钓组
	})
	created := env.invoke(t, 6, 4, proto.Args524(createObj))
	compID := *created.Fields[0].Str

	// 创建回包 f15~f30 必须与请求一致（OPT/BYTE 由 ClassOps 转换）。
	assertRestrictions(t, created, []struct {
		idx  int
		want uint64
	}{
		{15, 1}, {16, 1}, {17, 1}, {18, 1}, {19, 1}, {20, 3}, {29, 1}, {30, 1},
	})

	// 6/5 编辑：逐项改成实包最终值。
	editObj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0:  proto.StrVal(compID),
		21: proto.U32(5),
		15: proto.U32(1), 16: proto.U32(5),
		17: proto.U32(1), 18: proto.U32(59),
		19: proto.U32(1), 20: proto.U32(16),
		29: proto.U32(1), 30: proto.U32(10),
	})
	edited := env.invoke(t, 6, 5, proto.Args524(editObj))
	assertRestrictions(t, edited, []struct {
		idx  int
		want uint64
	}{
		{15, 1}, {16, 5}, {17, 1}, {18, 59}, {19, 1}, {20, 16}, {29, 1}, {30, 10},
	})

	// 存储层也落库，重建对象仍正确（不是只在响应里临时回显）。
	c, err := env.db.GetCompetition(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	assertRestrictions(t, buildCompetitionObject(c), []struct {
		idx  int
		want uint64
	}{
		{15, 1}, {16, 5}, {17, 1}, {18, 59}, {19, 1}, {20, 16}, {29, 1}, {30, 10},
	})
}

// 历史赛事 CondJSON 未带限制字段时，8 位仍按实包默认回 0，不能 panic 或写坏。
func TestCompetitionRestrictionsLegacyCond(t *testing.T) {
	obj := buildCompetitionObject(&store.Competition{ID: "id", CondJSON: `{"win_cond":2}`})
	for _, idx := range []int{15, 16, 17, 18, 19, 20, 29, 30} {
		if got := obj.Fields[idx].Num; got == nil || *got != 0 {
			t.Fatalf("历史赛事 f%d 应为 0, 实得 %v", idx, got)
		}
	}
}

func assertRestrictions(t *testing.T, obj *proto.Value, want []struct {
	idx  int
	want uint64
}) {
	t.Helper()
	if obj == nil || obj.Kind != proto.KindObj || obj.Class != "idmlhhjaepi" {
		t.Fatalf("应回赛事对象, 实得 %+v", obj)
	}
	for _, w := range want {
		got := obj.Fields[w.idx].Num
		if got == nil || *got != w.want {
			t.Errorf("f%d=%v, want %d", w.idx, got, w.want)
		}
	}
}
