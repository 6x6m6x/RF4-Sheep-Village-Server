package gameserver

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/tunnel"
	"rf4server/internal/wiregen"
)

var errParseEnvelope = errors.New("信封解析失败")

// newCompetitionPushProbe 建一个带隧道的会话并注册进 srv.sessions，
// 返回 (会话, 客户端侧 conn)。用于捕获服务端主动推送的命令信封。
func newCompetitionPushProbe(t *testing.T, srv *Server, uid int64) (*Session, *tunnel.Conn) {
	t.Helper()
	sess := newProbeSess(srv)
	sess.ID = uint64(uid)
	sess.Userid = uid

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	type hsRes struct {
		c   *tunnel.Conn
		err error
	}
	scCh := make(chan hsRes, 1)
	go func() {
		nc, aerr := ln.Accept()
		if aerr != nil {
			scCh <- hsRes{err: aerr}
			return
		}
		c, herr := tunnel.HandshakeServer(nc, "misc")
		scCh <- hsRes{c: c, err: herr}
	}()
	nc, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	gc, err := tunnel.HandshakeClient(nc, "misc")
	if err != nil {
		t.Fatal(err)
	}
	sr := <-scCh
	if sr.err != nil {
		t.Fatal(sr.err)
	}
	sess.tunnel = sr.c
	srv.sessions[sess.ID] = sess
	t.Cleanup(func() {
		_ = gc.Close()
		_ = sr.c.Close()
		delete(srv.sessions, sess.ID)
	})
	return sess, gc
}

func compPushEnvelope(t *testing.T, gc *tunnel.Conn) *proto.Envelope {
	t.Helper()
	type result struct {
		env *proto.Envelope
		err error
	}
	ch := make(chan result, 1)
	go func() {
		_, _, payload, err := gc.ReadRecord()
		if err != nil {
			ch <- result{err: err}
			return
		}
		env, ok := proto.ParseEnvelope(payload)
		if !ok {
			ch <- result{err: errParseEnvelope}
			return
		}
		ch <- result{env: env}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("读取推送失败: %v", r.err)
		}
		return r.env
	case <-time.After(3 * time.Second):
		t.Fatal("3 秒内没等到赛事推送")
	}
	return nil
}

// compPushF3 读取 6/16 推送里赛事对象 f3（显示态）。
func compPushF3(t *testing.T, gc *tunnel.Conn) uint64 {
	t.Helper()
	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 16 {
		t.Fatalf("推送命令应为 6/16，实得 %d/%d", pe.Main, pe.Sub)
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
	if err != nil || v.Kind != proto.KindArgs || len(v.Items) != 1 {
		t.Fatalf("6/16 body 异常: %v kind=%s n=%d", err, v.Kind, len(v.Items))
	}
	obj := v.Items[0]
	if obj.Kind != proto.KindObj || obj.Class != "idmlhhjaepi" || len(obj.Fields) < 4 || obj.Fields[3].Num == nil {
		t.Fatalf("6/16 赛事对象 f3 缺失: %+v", obj)
	}
	return *obj.Fields[3].Num
}

// 官服 6/10 全员准备后会连推两条 6/16：先 f3=1 更新成员状态，再 f3=5
// 点亮房主"开始比赛"按钮。r2/r3 两轮抓包与 11-26 seq925 均是该时序。
func TestCompetitionReadyPushesRegistrationThenAllReadyState(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	const player = int64(1225255)
	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	ctxDB := context.Background()
	if _, _, err := env.db.JoinCompetition(ctxDB, compID, player, 0); err != nil {
		t.Fatal(err)
	}

	// 以参与玩家身份发 6/10；fire-and-forget 必须当场推，不能挂 AfterResponse。
	ctx := env.ctx(6, 10, proto.Args524(proto.Bool(false)))
	ctx.ExpectResponse = false
	ctx.Sess.Userid = player
	if _, handled := env.srv.dispatch.lookup(6, 10)(ctx); !handled {
		t.Fatal("6/10 未被处理")
	}
	c, err := env.db.GetCompetition(ctxDB, compID)
	if err != nil || !competitionAllReady(c) {
		t.Fatalf("6/10 后应全员准备，实得 c=%+v err=%v", c, err)
	}
	got := []uint64{compPushF3(t, gc), compPushF3(t, gc)}
	if got[0] != 1 || got[1] != 5 {
		t.Fatalf("准备后推送 f3 序列=%v，want [1 5]", got)
	}
}

// 6/16 推送形状必须是 args(524)[obj1 idmlhhjaepi]，与 command_contract 的 ["obj:1"] 一致；
// 6/4 创建后官服连推 2 条，本地 pushCompetitionUpdate(ctx, c, 2) 应对齐。
func TestCompetitionUpdatePushShape(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	// newDLineTestEnv 的 sess 不注册进 srv.sessions，推送只会命中这里的 probe 会话。
	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := env.ctx(6, 4, nil)
	pushCompetitionUpdate(ctx, c, 2)

	for i := 0; i < 2; i++ {
		pe := compPushEnvelope(t, gc)
		if pe.Main != 6 || pe.Sub != 16 {
			t.Fatalf("第 %d 条推送命令错误: %d/%d, want 6/16", i+1, pe.Main, pe.Sub)
		}
		v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
		if err != nil {
			t.Fatalf("6/16 body 解码失败: %v", err)
		}
		if v.Kind != proto.KindArgs || len(v.Items) != 1 {
			t.Fatalf("6/16 应为 args(524)[1项], 实得 kind=%s n=%d", v.Kind, len(v.Items))
		}
		obj := v.Items[0]
		if obj.Kind != proto.KindObj || obj.Class != "idmlhhjaepi" {
			t.Fatalf("6/16 参数应为 obj1 idmlhhjaepi, 实得 %s %s", obj.Kind, obj.Class)
		}
	}
}

// 6/17 推送是空 args(524)，合同已改 []；退出时该推送通知客户端赛事已移除。
func TestCompetitionRemovedPushShape(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil {
		t.Fatal(err)
	}
	pushCompetitionRemoved(env.ctx(6, 8, nil), c)

	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 17 {
		t.Fatalf("推送命令错误: %d/%d, want 6/17", pe.Main, pe.Sub)
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("6/17 body 解码失败: %v", err)
	}
	if v.Kind != proto.KindArgs || len(v.Items) != 0 {
		t.Fatalf("6/17 应为空 args(524), 实得 kind=%s n=%d", v.Kind, len(v.Items))
	}
}

// 参与玩家 6/8 离开时，比赛仍有主人留下，必须推 6/16 更新而不是 6/17 移除。
// 官服参与玩家实包 6/8 回 null 后没有 6/17；本地此前无条件推 6/17，
// 导致主人客户端把整场赛事移除、连带退出。
func TestCompetitionLeaveWithRemainingMembersPushesUpdate(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	// 参与玩家加入（直接落库，避免带出加入时的 6/16 推送干扰断言）。
	if _, _, err := env.db.JoinCompetition(context.Background(), compID, 1000005, 0); err != nil {
		t.Fatal(err)
	}

	// 主人用 probe 会话在线接收推送。
	ownerSess, ownerGC := newCompetitionPushProbe(t, env.srv, 1000003)
	_ = ownerSess

	// 直接以参与玩家身份调用 6/8 handler，并手动触发 afterResponse 回调。
	guestCtx := &Ctx{
		Sess: &Session{ID: 2, Userid: 1000005, Srv: env.srv},
		Main: 6, Sub: 8, Tree: proto.Args524(), DecodeOK: true,
		ExpectResponse: true, Log: logging.Discard(),
	}
	hCompetitionLeave(guestCtx)
	for _, cb := range guestCtx.afterResponse {
		cb()
	}

	pe := compPushEnvelope(t, ownerGC)
	if pe.Main != 6 || pe.Sub != 16 {
		t.Fatalf("参与玩家离开后主人应收到 6/16，实得 %d/%d", pe.Main, pe.Sub)
	}
	if c, err := env.db.GetCompetition(context.Background(), compID); err != nil || c == nil {
		t.Fatalf("参与玩家离开后赛事不应被移除: err=%v", err)
	}
}

// 比赛聊天 6/11 请求 args(524)[str]，官服尾字节 0x01 = fire-and-forget：
// 服务端不回包，且必须在 handler 内直接推 6/15（ExpectResponse=false 时
// AfterResponse 回调不会执行，挂在那里会导致聊天消息永远发不出去）。
// 推送体为 args(524)[obj401 lfbdbaffeai{f0=0,f1=文本,f2=uid,f3=FILETIME,f4=null}]。
func TestCompetitionMessagePushShape(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := env.db.JoinCompetition(context.Background(), compID, 1000005, 0); err != nil {
		t.Fatal(err)
	}

	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)

	ctx := &Ctx{
		Sess: &Session{ID: 1, Userid: 1000003, Srv: env.srv},
		Main: 6, Sub: 11, Tree: proto.Args524(proto.StrVal("这是比赛的")),
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard(),
	}
	body, ok := hCompetitionMessage(ctx)
	if !ok {
		t.Fatal("6/11 handler 未处理")
	}
	if body != nil {
		t.Fatalf("6/11 是 fire-and-forget 命令，不应回包，实得 %d 字节", len(body))
	}
	if len(ctx.afterResponse) != 0 {
		t.Fatal("6/11 推送不能挂在 AfterResponse：ExpectResponse=false 时回调不会执行")
	}

	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 15 {
		t.Fatalf("聊天推送命令应为 6/15, 实得 %d/%d", pe.Main, pe.Sub)
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("6/15 body 解码失败: %v", err)
	}
	if v.Kind != proto.KindArgs || len(v.Items) != 1 {
		t.Fatalf("6/15 应为 args(524)[1项], 实得 kind=%s n=%d", v.Kind, len(v.Items))
	}
	msg := v.Items[0]
	if msg.Class != "lfbdbaffeai" || msg.TypeID != 401 {
		t.Fatalf("6/15 参数应为 obj401 lfbdbaffeai, 实得 %s/%d", msg.Class, msg.TypeID)
	}
	if got := msg.Fields[1].StrOr(); got != "这是比赛的" {
		t.Fatalf("6/15 文本字段错误: %q", got)
	}
	if got := msg.Fields[2].Num; got == nil || *got != 1000003 {
		t.Fatalf("6/15 发送者 uid 错误: %v", got)
	}
	if reason := checkPushArgsStrict(6, 15, proto.Args524(msg)); reason != "" {
		t.Fatalf("6/15 推送被守卫拒绝: %s", reason)
	}
}

// 校验推送守卫放行：6/16 的 obj:1 与 6/17 的空 args 都不应被 checkPushArgsStrict 拒绝。
func TestCompetitionPushPassesGuard(t *testing.T) {
	obj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0: proto.StrVal("x"), 1: proto.U32(1),
	})
	if reason := checkPushArgsStrict(6, 16, proto.Args524(obj)); reason != "" {
		t.Fatalf("6/16 推送被守卫拒绝: %s", reason)
	}
	if reason := checkPushArgsStrict(6, 17, proto.Args524()); reason != "" {
		t.Fatalf("6/17 推送被守卫拒绝: %s", reason)
	}
}

// 6/18 结果广播：比赛到期结算时服务端主动推 args(524)[赛事对象, 结果对象]，
// 早于客户端用 6/3 拉取。实包 official_match seq905 为 273B。
func TestCompetitionResultBroadcastPushShape(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := env.db.JoinCompetition(context.Background(), compID, 1000005, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.StartCompetition(context.Background(), compID, 1000003); err != nil {
		t.Fatal(err)
	}
	// 把开赛时间挪到很久以前，使比赛立即到期。
	if _, err := env.db.SQL.ExecContext(context.Background(),
		`UPDATE competition SET started_ts=? WHERE id=?`, float64(time.Now().Unix()-100000), compID); err != nil {
		t.Fatal(err)
	}

	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)
	ctx := env.ctx(6, 3, nil)
	finished, changed := env.srv.finishCompetitionAndPush(ctx, mustGetCompetition(t, env, compID))
	if !changed {
		t.Fatal("到期的比赛应被结算")
	}
	if finished.State != 3 { // competition_result_finished 的数值见 store 常量
		t.Fatalf("结算后状态应为 finished(3), 实得 %d", finished.State)
	}
	for _, cb := range ctx.afterResponse {
		cb()
	}

	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 18 {
		t.Fatalf("结果推送命令应为 6/18, 实得 %d/%d", pe.Main, pe.Sub)
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("6/18 body 解码失败: %v", err)
	}
	if v.Kind != proto.KindArgs || len(v.Items) != 2 {
		t.Fatalf("6/18 应为 args(524)[赛事对象,结果对象], kind=%s n=%d", v.Kind, len(v.Items))
	}
	if v.Items[0].Class != "idmlhhjaepi" {
		t.Fatalf("6/18 f0 应为赛事对象, 实得 %s", v.Items[0].Class)
	}
	if v.Items[1].Class != "kabpkpdlcbc" {
		t.Fatalf("6/18 f1 应为结果对象, 实得 %s", v.Items[1].Class)
	}
	if reason := checkPushArgsStrict(6, 18, proto.Args524(v.Items[0], v.Items[1])); reason != "" {
		t.Fatalf("6/18 推送被守卫拒绝: %s", reason)
	}
}

func mustGetCompetition(t *testing.T, env *dlineTestEnv, compID string) *store.Competition {
	t.Helper()
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// 6/15 渔获事件：比赛进行中钓到鱼时推 f0=3 的 obj401，f4=args(135)[
// obj400{f0=1,f1=鱼key}, obj400{f0=2,f1=重量g}]。官服实包 official_score seq1464。
func TestCompetitionCatchBroadcastPushShape(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := env.db.JoinCompetition(context.Background(), compID, 1000005, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.StartCompetition(context.Background(), compID, 1000003); err != nil {
		t.Fatal(err)
	}
	// 让 1000005 在比赛中（用其会话反查）。probe 供 1000003 接收推送。
	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)
	ctx := &Ctx{
		Sess: &Session{ID: 1000005, Userid: 1000005, Srv: env.srv, log: logging.Discard()},
		Main: 14, Sub: 4, DecodeOK: true, ExpectResponse: true, Log: logging.Discard(),
	}
	pushCompetitionCatch(ctx, 1000005, "sea_kambala", 806)
	for _, cb := range ctx.afterResponse {
		cb()
	}

	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 15 {
		t.Fatalf("渔获推送命令应为 6/15, 实得 %d/%d", pe.Main, pe.Sub)
	}
	v, _, err := proto.DecodeValue(pe.Body, 0, wiregen.Table())
	if err != nil {
		t.Fatalf("6/15 body 解码失败: %v", err)
	}
	msg := v.Items[0]
	if msg.Class != "lfbdbaffeai" {
		t.Fatalf("6/15 参数应为 obj401, 实得 %s", msg.Class)
	}
	if got := msg.Fields[0].Num; got == nil || *got != 3 {
		t.Fatalf("f0 应为 3（上鱼）, 实得 %v", got)
	}
	if got := msg.Fields[2].Num; got == nil || *got != 1000005 {
		t.Fatalf("f2 应为上鱼 uid, 实得 %v", got)
	}
	data := msg.Fields[4].Val
	if data == nil || data.Kind != proto.KindArgs || len(data.Items) != 2 {
		t.Fatalf("f4 应为 args(135)[2项], 实得 %+v", data)
	}
	fish := data.Items[0]
	fishVal := fish.Fields[1].Val
	if fish.Class != "plbmkhnmeim" || fishVal == nil || fishVal.StrOr() != "sea_kambala" {
		t.Fatalf("f4[0] 应为鱼 key obj400, 实得 class=%s val=%+v", fish.Class, fishVal)
	}
	weight := data.Items[1]
	weightVal := weight.Fields[1].Val
	if weight.Class != "plbmkhnmeim" || weightVal == nil || weightVal.Num != 806 {
		t.Fatalf("f4[1] 应为重量 806 obj400, 实得 class=%s val=%+v", weight.Class, weightVal)
	}
	if reason := checkPushArgsStrict(6, 15, proto.Args524(msg)); reason != "" {
		t.Fatalf("6/15 推送被守卫拒绝: %s", reason)
	}
}

// 6/12 开始比赛的尾字节尚未抓样：若为 fire-and-forget（tail=0x01），
// dispatch 不会执行 AfterResponse，仍必须把 6/16 更新推给在线成员，
// 否则房主点了开始却看不到任何状态变化。
func TestCompetitionStartPushesUpdateWhenFireAndForget(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	_, gc := newCompetitionPushProbe(t, env.srv, 1000003)

	ctx := &Ctx{
		Sess: &Session{ID: 9, Userid: 1000003, Srv: env.srv},
		Main: 6, Sub: 12, Tree: proto.Args524(), DecodeOK: true,
		ExpectResponse: false, Log: logging.Discard(),
	}
	hCompetitionStart(ctx)
	if len(ctx.afterResponse) != 0 {
		t.Fatal("fire-and-forget 的 6/12 不能依赖 AfterResponse 推送")
	}
	pe := compPushEnvelope(t, gc)
	if pe.Main != 6 || pe.Sub != 16 {
		t.Fatalf("开始后应推 6/16，实得 %d/%d", pe.Main, pe.Sub)
	}
	c, err := env.db.GetCompetition(context.Background(), compID)
	if err != nil || c == nil || c.State != store.CompetitionRunning {
		t.Fatalf("6/12 应把赛事切到进行中，实得 %+v err=%v", c, err)
	}
}

// TestFinishedCompetitionNotRePrompted 回归：官服行为是确认框只在比赛结束
// 那一刻弹一次，且结束后赛事从列表销毁。若库里残留已结束赛事：
//   - 6/2 load 必须返回 null（不再反复弹确认结果）
//   - 6/1 列表不得包含它
//   - 6/3 主动查成绩仍能拿到结果（成绩记录不丢）
func TestFinishedCompetitionNotRePrompted(t *testing.T) {
	env := newDLineTestEnv(t, 1000003)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := env.db.JoinCompetition(ctx, compID, 1000005, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.StartCompetition(ctx, compID, 1000003); err != nil {
		t.Fatal(err)
	}
	// 写一条渔获供计分，然后把赛事置为已结束（模拟结算后残留）。
	if err := env.db.CatchLogInsert(ctx, 1000005, "level_a", 1, "perch", "鲈鱼",
		900, 0.3, "keep", "worm", 3, 10, 5, "level_a"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.SQL.ExecContext(ctx,
		`UPDATE competition SET state=3, finished_ts=? WHERE id=?`, float64(time.Now().Unix()), compID); err != nil {
		t.Fatal(err)
	}

	// 1) 6/2 load：已结束赛事残留时，当前赛事必须为空（不再弹确认框）。
	loaded := env.invoke(t, 6, 2, nil)
	if loaded.Kind != proto.KindNull {
		t.Fatalf("6/2 load 不应返回已结束赛事, 实得 %s", loaded.Kind)
	}

	// 2) 6/1 列表：不得包含已结束赛事（Args 形状：f0=code "3", 其后为赛事项）。
	list := env.invoke(t, 6, 1, nil)
	if list.Kind != proto.KindArgs || len(list.Items) != 0 {
		t.Fatalf("6/1 列表应为空（0 个赛事项）, 实得 kind=%s items=%d", list.Kind, len(list.Items))
	}
	if list.Code == nil || *list.Code != "3" {
		t.Fatalf("6/1 code 应为 3, 实得 %v", list.Code)
	}

	// 3) 6/3 结果：主动查成绩仍能拿到（玩家能看到刚比完的结果）。
	res := env.invoke(t, 6, 3, nil)
	if res.Class != "kabpkpdlcbc" || res.Fields[0].Val == nil || len(res.Fields[0].Val.Items) == 0 {
		t.Fatalf("6/3 应返回成绩条目, 实得 %+v", res)
	}
	found := false
	for _, row := range res.Fields[0].Val.Items {
		if uid := row.Fields[5].Num; uid != nil && *uid == 1000005 {
			found = true
		}
	}
	if !found {
		t.Fatalf("6/3 成绩应含上鱼玩家 1000005, 实得 %+v", res.Fields[0].Val.Items)
	}
}
