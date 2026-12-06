package gameserver

import (
	"strings"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// TestCompetitionCatchPushedByFishingSettle 是回归测试：
// 14/4 钓到鱼结算后必须把 f0=3 的渔获事件推到比赛频道（6/15），
// 且这条渔获要计入比赛成绩（按体重）。补丁合入时 pushCompetitionCatch
// 从未被生产代码调用，导致比赛频道既不显示鱼、也不更新体重分数。
func TestCompetitionCatchPushedByFishingSettle(t *testing.T) {
	s, db := newRigTestServer(t)
	registerCompetitionHandlers(s.dispatch)
	const owner = int64(1000003)
	const player = int64(1000005)

	// 建一场 MM（全场最重）比赛：房主创建 + 玩家加入 + 房主开始。
	env := &dlineTestEnv{srv: s, db: db, sess: &Session{ID: 1, Userid: owner, Srv: s, log: logging.Discard()}}
	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := db.JoinCompetition(t.Context(), compID, player, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartCompetition(t.Context(), compID, owner); err != nil {
		t.Fatal(err)
	}
	c, err := db.GetCompetition(t.Context(), compID)
	if err != nil || c == nil || c.State != store.CompetitionRunning {
		t.Fatalf("赛事未开赛: c=%+v err=%v", c, err)
	}

	// 房主作为接收方挂在线会话；玩家在比赛中钓到 806g 的鱼并结算。
	_, gc := newCompetitionPushProbe(t, s, owner)
	if _, err := db.EnsureProfile(t.Context(), player); err != nil {
		t.Fatal(err)
	}
	sess := &Session{ID: 2, Userid: player, Srv: s, log: logging.Discard()}
	s.sessions[sess.ID] = sess
	t.Cleanup(func() { delete(s.sessions, sess.ID) })
	// LocLevel 与比赛 MapKey 对齐：严格过滤（手册 §4.2）按水域精确匹配渔获。
	fish := &RolledFish{FishGUID: strings.Repeat("c", 32), Species: "sea_kambala", Grade: 2, WeightG: 806, LocLevel: "level_a"}
	st := s.stateFor(player)
	st.mu.Lock()
	st.Pending = fish
	st.Hooked = true
	st.mu.Unlock()

	ctx := &Ctx{Sess: sess, CallID: 1, Main: 14, Sub: 4,
		ExpectResponse: true, Log: logging.Discard()}
	if body, handled := s.fishingEndSettle(ctx); !handled || len(body) == 0 {
		t.Fatal("14/4 结算未正常返回")
	}
	for _, cb := range ctx.afterResponse {
		cb()
	}

	// 断言比赛频道收到 6/15 上鱼事件，鱼种与体重正确。
	// 14/4 先同步推 24/27 公聊鱼获播报，再由 AfterResponse 推 6/15，
	// 所以先跳过非比赛推送，找到 6/15 再断言。
	var pe *proto.Envelope
	for i := 0; i < 4; i++ {
		candidate := compPushEnvelope(t, gc)
		if candidate.Main == 6 && candidate.Sub == 15 {
			pe = candidate
			break
		}
	}
	if pe == nil {
		t.Fatal("结算后比赛频道未收到 6/15 上鱼事件")
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, sess.Table())
	if err != nil || v.Kind != proto.KindArgs || len(v.Items) != 1 {
		t.Fatalf("6/15 body 异常: %v", err)
	}
	msg := v.Items[0]
	if got := msg.Fields[0].Num; got == nil || *got != 3 {
		t.Fatalf("f0 应为 3（上鱼）, 实得 %v", got)
	}
	if got := msg.Fields[2].Num; got == nil || *got != uint64(player) {
		t.Fatalf("f2 应为上鱼玩家 uid %d, 实得 %v", player, got)
	}
	data := msg.Fields[4].Val
	if data == nil || data.Kind != proto.KindArgs || len(data.Items) != 2 {
		t.Fatalf("f4 应为 args(135)[2项], 实得 %+v", data)
	}
	if got := data.Items[0].Fields[1].Val; got == nil || got.StrOr() != "sea_kambala" {
		t.Fatalf("鱼种应为 sea_kambala, 实得 %+v", got)
	}
	if got := data.Items[1].Fields[1].Val; got == nil || got.Num != 806 {
		t.Fatalf("体重应为 806g, 实得 %+v", got)
	}

	// 断言这条鱼计入比赛成绩：MM（cond=2）取全场最重 = 806g。
	resCtx := &Ctx{Sess: &Session{ID: 3, Userid: player, Srv: s, log: logging.Discard()},
		Main: 6, Sub: 3, DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}
	body, _ := hCompetitionResults(resCtx)
	rv, _, err := proto.DecodeValue(body, 0, sess.Table())
	if err != nil || rv.Class != "kabpkpdlcbc" {
		t.Fatalf("6/3 结果对象异常: %v", err)
	}
	found := false
	for _, row := range rv.Fields[0].Val.Items {
		if uid := row.Fields[5].Num; uid == nil || *uid != uint64(player) {
			continue
		}
		found = true
		// MM（cond=2）是单尾类：官服口径 f1 恒 0，体重在 f0=args(9)[鱼详情].f2。
		reward := row.Fields[4].Val
		arg := reward.Fields[0].Val
		if arg == nil || arg.Kind != proto.KindArgs || len(arg.Items) != 1 {
			t.Fatalf("单尾类结果 f0 应为 args(9)[鱼详情], 实得 %+v", arg)
		}
		fishObj := arg.Items[0]
		if fishObj.Class != "pdoehjijlah" {
			t.Fatalf("鱼详情应为 pdoehjijlah, 实得 %s", fishObj.Class)
		}
		if got := fishObj.Fields[2].Num; got == nil || *got != 806 {
			t.Fatalf("比赛成绩应按体重计入 806g, 实得 %+v", got)
		}
	}
	if !found {
		t.Fatal("结果里没有上鱼玩家的条目")
	}
}
