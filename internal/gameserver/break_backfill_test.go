package gameserver

// 服务端补判过载断件的验收矩阵（specs/changes/server-break-backfill/spec.md）。
//
// 算术层用手算期望值：材料基准、磨损系数、积分帧数都不调用生产函数反推结果。
// 行为层用真实 SQLite 与真实 14/8 入口，只断言"过阈值断、不过阈值不断"。

import (
	"context"
	"math"
	"testing"
	"time"
)

// backfillTestTunables 直接把补判参数写进缓存，绕过 kv 表与 30 秒刷新。
func backfillTestTunables(srv *Server, extra map[string]float64) {
	if srv.tunCache == nil {
		srv.tunCache = map[string]float64{}
	}
	for k, v := range extra {
		srv.tunCache[k] = v
	}
	if srv.tunText == nil {
		srv.tunText = map[string]string{}
	}
	srv.tunAt = time.Now()
}

// TestLoadOverloadRatio 锁定超载倍率的口径：不过载为 0，过载按比例，
// 超过 200% 截顶，坏帧不猜。
func TestLoadOverloadRatio(t *testing.T) {
	t.Parallel()
	// 最弱环 10kg、标定拉力 20kg：体力 1.0 时正好 100% 超载。
	cases := []struct {
		name    string
		stamina float32
		limit   float32
		pull    float64
		want    float64
	}{
		{"未超载", 0.4, 10, 20, 0},
		{"刚好到上限", 0.5, 10, 20, 0},
		{"100% 超载", 1.0, 10, 20, 1.0},
		{"150% 超载", 1.0, 10, 25, 1.5},
		{"超过 200% 截顶", 1.0, 10, 40, backfillOverCap},
		{"最弱环缺失", 1.0, 0, 20, 0},
		{"体力坏值", 2.0, 10, 20, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := loadFrameBytes(c.stamina, c.limit)
			if got := loadOverloadRatio(body, c.pull, backfillOverCap); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("over=%v，期望 %v", got, c.want)
			}
		})
	}
}

// TestBackfillBaseSecondsFollowsLineMaterial 锁定材质枚举到基准秒数的映射：
// 编织 0.7 / 碳线 1.0 / 尼龙 1.2；前导与硬件各自兜底。
func TestBackfillBaseSecondsFollowsLineMaterial(t *testing.T) {
	t.Parallel()
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	create := func(itemID string) string {
		t.Helper()
		row, err := srv.CreateItem(ctx, uid, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("创建 %s: %v", itemID, err)
		}
		return row.GUID
	}
	braid := create("braid_40898")   // 材质 3
	fluoro := create("fluoro_15324") // 材质 2
	nylon := create("mono_15249")    // 材质 1
	unknown := create("braid_40907") // 仍是编织，用来验证枚举优先于默认
	cases := []struct {
		name string
		dec  gearBreakDecision
		want float64
	}{
		{"编织主线", gearBreakDecision{Part: "line", GUID: braid}, backfillBaseBraid},
		{"碳线主线", gearBreakDecision{Part: "line", GUID: fluoro}, backfillBaseFluoro},
		{"尼龙主线", gearBreakDecision{Part: "line", GUID: nylon}, backfillBaseNylon},
		{"编织主线（枚举优先）", gearBreakDecision{Part: "line", GUID: unknown}, backfillBaseBraid},
		{"主线缺失兜底尼龙", gearBreakDecision{Part: "line"}, backfillBaseNylon},
		{"前导兜底", gearBreakDecision{Part: "leader", GUID: braid}, backfillBaseLeader},
		{"铅芯兜底", gearBreakDecision{Part: "leadcore"}, backfillBaseLeader},
		{"竿", gearBreakDecision{Part: "rod", GUID: braid}, backfillBaseHard},
		{"轮", gearBreakDecision{Part: "reel"}, backfillBaseHard},
		{"钩", gearBreakDecision{Part: "hook"}, backfillBaseHard},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dec := c.dec
			if got := srv.backfillBaseSeconds(ctx, &dec); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("基准=%v，期望 %v", got, c.want)
			}
		})
	}
}

// TestBackfillThresholdShrinksWithWear 锁定磨损只做 -10% 的时间微调：
// 耐久 1.0 / 0.5 / 0.0 对应 1.00 / 0.95 / 0.90 倍基准。
func TestBackfillThresholdShrinksWithWear(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	row, err := srv.CreateItem(ctx, uid, "mono_15249", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	dec := &gearBreakDecision{Part: "line", GUID: row.GUID}
	cases := []struct {
		durability float64
		want       float64
	}{
		{1.0, backfillBaseNylon},
		{0.5, backfillBaseNylon * 0.95},
		{0.0, backfillBaseNylon * 0.90},
	}
	for _, c := range cases {
		if err := db.UpdateItemFields(ctx, row.GUID, row.FieldsJSON, row.Qty, c.durability, row.Workmanship, row.RigGUID); err != nil {
			t.Fatal(err)
		}
		if got := srv.backfillThreshold(ctx, dec); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("耐久 %.1f 阈值=%v，期望 %v", c.durability, got, c.want)
		}
	}
}

// TestBackfillFramesToBreak 是三材料 × 三档超载深度的手算矩阵。
// 期望帧数按"积分 = 超载倍率 × 秒"独立算好写死，不用生产函数反推。
func TestBackfillFramesToBreak(t *testing.T) {
	t.Parallel()
	// 每帧折算 0.5 秒：这个节拍只为把三档材料的差异拉开，实机是 1.8~2.0 秒。
	const tick = 0.5
	cases := []struct {
		material string
		base     float64
		over     float64
		want     int
	}{
		{"编织", backfillBaseBraid, 1.0, 2},  // 0.7 / 0.5 = 1.4 → 第 2 帧
		{"编织", backfillBaseBraid, 1.5, 1},  // 0.7 / 0.75 = 0.93 → 第 1 帧
		{"编织", backfillBaseBraid, 2.0, 1},  // 0.7 / 1.0 = 0.7 → 第 1 帧
		{"碳线", backfillBaseFluoro, 1.0, 2}, // 1.0 / 0.5 = 2 → 第 2 帧
		{"碳线", backfillBaseFluoro, 1.5, 2}, // 1.0 / 0.75 = 1.33 → 第 2 帧
		{"碳线", backfillBaseFluoro, 2.0, 1}, // 1.0 / 1.0 = 1 → 第 1 帧
		{"尼龙", backfillBaseNylon, 1.0, 3},  // 1.2 / 0.5 = 2.4 → 第 3 帧
		{"尼龙", backfillBaseNylon, 1.5, 2},  // 1.2 / 0.75 = 1.6 → 第 2 帧
		{"尼龙", backfillBaseNylon, 2.0, 2},  // 1.2 / 1.0 = 1.2 → 第 2 帧
	}
	for _, c := range cases {
		damage, frames := 0.0, -1
		for i := 1; i <= 100; i++ {
			damage += c.over * tick
			if damage >= c.base {
				frames = i
				break
			}
		}
		if frames != c.want {
			t.Fatalf("%s 超载 %.1f：断裂帧=%d，期望 %d", c.material, c.over, frames, c.want)
		}
	}
}

// ---- 行为层 ----

type backfillFixture struct {
	srv    *Server
	sess   *Session
	st     *FishState
	uid    int64
	rod    string
	line   string
	leader string
	fish   *RolledFish
	limit  float64
	part   string
	thresh float64
	// lineLenBefore 是断前主线剩余长度，用来断言"最弱件是主线"时真的掉了线。
	lineLenBefore int64
}

// backfillGear 是一套可替换的钓组定义，空字段表示不装配。
type backfillGear struct {
	rod, reel, line, leader, lure string
}

// defaultBackfillGear 是默认夹具：强竿 + 纺车轮 + 编织主线 + 碳线前导。
// 这套的最弱环由真实 spec 决定（实测落在前导上）。
var defaultBackfillGear = backfillGear{
	rod: "spin_10158_M100HH", reel: "spin_5691", line: "braid_40898",
	leader: "fc_leader_40048", lure: "plug_w_2370",
}

// newBackfillFixture 起一套真实钓组并算好最弱环与补判阈值。
// 装备沿用咬断夹具（竿 + 纺车轮 + 编织主线 + 碳线前导 + 拟饵），
// 最弱件由真实 spec 决定，测试不断言具体是哪一件，只断言"该断的那一件"。
func newBackfillFixture(t *testing.T) *backfillFixture {
	return newBackfillFixtureWith(t, defaultBackfillGear)
}

func newBackfillFixtureWith(t *testing.T, g backfillGear) *backfillFixture {
	t.Helper()
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	sess := newProbeSess(srv)

	create := func(itemID string) string {
		t.Helper()
		if itemID == "" {
			return ""
		}
		row, err := srv.CreateItem(ctx, uid, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("创建 %s: %v", itemID, err)
		}
		return row.GUID
	}
	rod := create(g.rod)
	reel := create(g.reel)
	line := create(g.line)
	leader := create(g.leader)
	lure := create(g.lure)
	for _, id := range []string{reel, line, lure, leader} {
		if id != "" {
			mountGearForTest(t, srv, sess, rod, id)
		}
	}

	ids := srv.rigGearIDs(ctx, uid, rod)
	spec := srv.loadGearSpecForRig(ctx, ids, rod)
	if limit := gearBreakLimitKg(spec); limit <= 0 {
		t.Fatalf("测试钓组读不到最弱环: %+v", spec)
	}
	dec, err := srv.resolveGearBreak(ctx, uid, rod, "")
	if err != nil || dec.GUID == "" {
		t.Fatalf("测试钓组裁决失败: %+v err=%v", dec, err)
	}
	thresh := srv.backfillThreshold(ctx, &dec)

	st := srv.selectFishingRod(uid, rod)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	st.mu.Lock()
	st.Pending = fish
	st.CastActive = true
	st.Hooked = true
	st.Resolved = false
	st.CastM = 12
	st.mu.Unlock()
	backfillTestTunables(srv, map[string]float64{"server_break_backfill": 1})

	lineLen := int64(0)
	if line != "" {
		if row, lerr := srv.DB.GetItemByGUID(ctx, line); lerr == nil && row != nil {
			lineLen = srv.itemLength(ctx, row)
		}
	}

	return &backfillFixture{
		srv: srv, sess: sess, st: st, uid: uid,
		rod: rod, line: line, leader: leader, fish: fish,
		limit: gearBreakLimitKg(spec), part: dec.Part, thresh: thresh,
		lineLenBefore: lineLen,
	}
}

// frame 合成一条 14/8：stamina 很小，保证本帧自身不贡献新的超载积分。
func (f *backfillFixture) frame() *Ctx {
	c := miscCtx(f.sess, 14, 8, nil)
	c.Body = loadFrameBytes(0.01, float32(f.limit))
	return c
}

// prime 先送一帧完成承力缓存初始化（首帧才会建账）。
func (f *backfillFixture) prime() {
	f.srv.recordFightReelLoad(f.frame())
}

// forceDamage 把本尾鱼的积分设到指定值，再送一帧触发判定。
func (f *backfillFixture) forceDamage(damage float64) {
	f.st.mu.Lock()
	f.st.reelWear.overloadDamage = damage
	f.st.reelWear.overloadFish = f.fish.FishGUID
	f.st.reelWear.lastLoadAt = time.Now().Add(-2 * time.Second)
	f.st.mu.Unlock()
	f.srv.recordFightReelLoad(f.frame())
}

func (f *backfillFixture) pendingCleared() bool {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	return f.st.Pending == nil && f.st.Resolved
}

// assertWeakestBroken 断言"断的确实是最弱那一件"，而不是随便清个状态。
func (f *backfillFixture) assertWeakestBroken(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	switch f.part {
	case "line":
		row, err := f.srv.DB.GetItemByGUID(ctx, f.line)
		if err != nil || row == nil {
			return // 清杯口径把整条线销毁，也是断
		}
		if now := f.srv.itemLength(ctx, row); now < f.lineLenBefore {
			return
		}
		t.Fatalf("最弱件是主线，但剩余长度没变：%d -> %d", f.lineLenBefore, f.srv.itemLength(ctx, row))
	case "rod":
		row, err := f.srv.DB.GetItemByGUID(ctx, f.rod)
		if err != nil || row == nil || row.Durability > 0 {
			t.Fatalf("最弱件是竿，但耐久未归零: %+v", row)
		}
	case "leader", "leadcore", "connector":
		if row, err := f.srv.DB.GetItemByGUID(ctx, f.leader); err == nil && row != nil {
			t.Fatal("最弱件是前导，但前导实例仍在")
		}
	default:
		t.Logf("最弱件 %s 不在断件断言覆盖内，只验证终态", f.part)
	}
}

// TestBackfillBreaksWhenDamageCrossesThreshold 是主链路：积分过了阈值，
// 14/8 到达后服务端自己按最弱环断件并清掉在途鱼。
func TestBackfillBreaksWhenDamageCrossesThreshold(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	t.Logf("最弱件=%s 阈值=%.3f", f.part, f.thresh)
	if !f.pendingCleared() {
		t.Fatalf("补判未触发：最弱件=%s 阈值=%.3f", f.part, f.thresh)
	}
	f.assertWeakestBroken(t)
}

// TestBackfillKeepsFightBelowThreshold 锁定阈值下沿：差一点就不能断。
func TestBackfillKeepsFightBelowThreshold(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh - 0.05)
	if f.pendingCleared() {
		t.Fatalf("积分未到阈值就断件了：最弱件=%s 阈值=%.3f", f.part, f.thresh)
	}
}

// TestBackfillDisabledByTunable 锁定灰度开关：默认关闭时行为完全不变。
func TestBackfillDisabledByTunable(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	backfillTestTunables(f.srv, map[string]float64{"server_break_backfill": 0})
	f.prime()
	f.forceDamage(f.thresh + 1)
	if f.pendingCleared() {
		t.Fatal("补判开关为 0 时不应断件")
	}
}

// TestBackfillRespectsAssistantProtection 锁定助手语义：满红不爆开启时
// 补判也必须跳过，关闭后立刻恢复。
func TestBackfillRespectsAssistantProtection(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	ctx := context.Background()
	if err := f.srv.DB.KVSet(ctx, overloadProtectionKey(f.uid), "1"); err != nil {
		t.Fatal(err)
	}
	f.prime()
	f.forceDamage(f.thresh + 1)
	if f.pendingCleared() {
		t.Fatal("助手保护开启时补判不应断件")
	}
	// 关闭保护后同一条鱼还能补判（backfillDone 已撤销）。
	if err := f.srv.DB.KVSet(ctx, overloadProtectionKey(f.uid), "0"); err != nil {
		t.Fatal(err)
	}
	f.forceDamage(f.thresh + 1)
	if !f.pendingCleared() {
		t.Fatal("助手关闭后补判应恢复")
	}
}

// TestBackfillSkipsSettledCatch 锁定边界：已结算等待入护/放生的鱼不再补判。
func TestBackfillSkipsSettledCatch(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.st.mu.Lock()
	f.st.Resolved = true
	f.st.mu.Unlock()
	f.forceDamage(f.thresh + 1)
	f.st.mu.Lock()
	still := f.st.Pending == f.fish
	f.st.mu.Unlock()
	if !still {
		t.Fatal("已结算的渔获不应被补判清掉")
	}
}

// TestBackfillResetsDamageOnNewFish 锁定换鱼清零：上一尾的积分不能算到下一尾头上。
func TestBackfillResetsDamageOnNewFish(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.st.mu.Lock()
	f.st.reelWear.overloadDamage = f.thresh + 1
	f.st.reelWear.overloadFish = f.fish.FishGUID
	f.st.Pending = &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	f.st.mu.Unlock()
	f.srv.recordFightReelLoad(f.frame())
	f.st.mu.Lock()
	damage := f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if damage >= f.thresh {
		t.Fatalf("换鱼后积分应清零，实得 %.3f（阈值 %.3f）", damage, f.thresh)
	}
}

// TestBackfillThenSeventeenNineDoesNotBreakTwice 锁定幂等：补判先断，
// 客户端迟到的 17/9 不能二次扣件。
func TestBackfillThenSeventeenNineDoesNotBreakTwice(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	before, err := f.srv.DB.GetItemByGUID(context.Background(), f.line)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := f.srv.breakLineOrRodWithLineOut(context.Background(), f.uid, f.rod, f.line, 0)
	if err != nil {
		t.Fatalf("迟到的 17/9 不应报错: %v", err)
	}
	if outcome == nil {
		t.Fatalf("迟到的 17/9 结果为空")
	}
	after, err := f.srv.DB.GetItemByGUID(context.Background(), f.line)
	if err == nil && before != nil && after != nil && after.Qty != before.Qty {
		t.Fatalf("二次断件改了主线数量：before=%d after=%d", before.Qty, after.Qty)
	}
}

// TestBackfillBreaksLeaderWhenLeaderWeakest 覆盖默认夹具：碳线前导最弱时断前导，
// 主线原样保留。
func TestBackfillBreaksLeaderWhenLeaderWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if f.part != "leader" {
		t.Fatalf("默认夹具的最弱件应为前导，实得 %s", f.part)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
	if row, err := f.srv.DB.GetItemByGUID(context.Background(), f.line); err != nil || row == nil {
		t.Fatal("断前导不应删除主线")
	}
}

// TestBackfillBreaksRodWhenRodWeakest 覆盖轻竿：竿身 3.08kg 比锁轮承力 3.89kg 与
// 主线 6.8kg 都低，断的就该是竿，基准按硬件的 0.7 秒。
func TestBackfillBreaksRodWhenRodWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15249",
	})
	if f.part != "rod" {
		t.Fatalf("轻竿夹具的最弱件应为竿，实得 %s", f.part)
	}
	if math.Abs(f.thresh-backfillBaseHard) > 1e-9 {
		t.Fatalf("竿的阈值应为 %.2f（满耐久），实得 %.3f", backfillBaseHard, f.thresh)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
}

// TestBackfillBreaksLineWhenLineWeakest 覆盖细主线：0.7kg 比竿身弱，按尼龙基准
// 1.2 秒判定，断的是主线。
func TestBackfillBreaksLineWhenLineWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15061",
	})
	if f.part != "line" {
		t.Fatalf("细线夹具的最弱件应为主线，实得 %s", f.part)
	}
	if math.Abs(f.thresh-backfillBaseNylon) > 1e-9 {
		t.Fatalf("尼龙主线的阈值应为 %.2f（满耐久），实得 %.3f", backfillBaseNylon, f.thresh)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
}
