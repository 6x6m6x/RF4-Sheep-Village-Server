package gameserver

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestFishEcologySeedsSpeciesAndMatchesWaterLayers(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	staticPath := filepath.Join("..", "..", "server_data", "static.sqlite3")
	if _, err := db.SQL.Exec(`ATTACH DATABASE ? AS src`, staticPath); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT OR IGNORE INTO species_weight SELECT * FROM src.species_weight`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DETACH DATABASE src`); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.ensureFishEcology(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM fish_ecology`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 253 {
		t.Fatalf("鱼种生态档案初始化 %d 条，期望 253", count)
	}
	if _, err := db.SQL.Exec(`UPDATE fish_ecology SET profile_version=1, layer_pref=.01, diel_curve='' WHERE fish_key='n.pike'`); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.ensureFishEcology(ctx); err != nil {
		t.Fatal(err)
	}
	var version int
	var layer float64
	if err := db.SQL.QueryRow(`SELECT profile_version,layer_pref FROM fish_ecology WHERE fish_key='n.pike'`).Scan(&version, &layer); err != nil {
		t.Fatal(err)
	}
	if version != fishEcologyProfileVersion || layer <= .01 {
		t.Fatalf("旧版本生态行未自动升级: version=%d layer=%f", version, layer)
	}
	srv.tunCache = map[string]float64{"fish_ecology_enabled": 1}
	srv.tunAt = time.Now()

	// 水层匹配与季节/时段无关，直接测水层因子：合成鱼口权重还乘了季节与水温，
	// 冬季鲶鱼季节权重低，会把「底层更偏鲶鱼」这条断言带偏。
	pike := srv.fishEcology(ctx, "n.pike")
	catfish := srv.fishEcology(ctx, "w_catfish")
	surface := fishRollContext{rigType: 1, depthCM: 50, measuredWaterDepthM: 5}
	bottom := fishRollContext{rigType: 12, depthCM: 500}
	pikeSurface := srv.fishLayerWeightProfile(pike, surface)
	pikeBottom := srv.fishLayerWeightProfile(pike, bottom)
	catSurface := srv.fishLayerWeightProfile(catfish, surface)
	catBottom := srv.fishLayerWeightProfile(catfish, bottom)
	if pikeSurface <= catSurface {
		t.Fatalf("上层水层应更偏向掠食鱼: pike=%f catfish=%f", pikeSurface, catSurface)
	}
	if catBottom <= pikeBottom {
		t.Fatalf("底层应更偏向鲶鱼: catfish=%f pike=%f", catBottom, pikeBottom)
	}

	// 合成鱼口权重：暖季底层偏向鲶鱼，冬季鲶鱼被季节权重压低（season_mask 不含冬）。
	// 本用例锁的是含水层因子的旧行为，补丁默认跳过水层，临时关掉以验旧断言。
	srv.tunCache["skip_layer_factor"] = 0
	defer func() { srv.tunCache["skip_layer_factor"] = 1 }()
	// 游戏历 24 倍速，这里固定游戏时刻，避免真实日期漂移。
	summer := time.Unix(worldDayEpochUnix+180*24*realSecPerGameHour+12*realSecPerGameHour, 0)
	winter := time.Unix(worldDayEpochUnix+350*24*realSecPerGameHour+12*realSecPerGameHour, 0)
	catSummer := srv.fishBiteEnvironmentWeight(ctx, "w_catfish", fishRollContext{rigType: 12, depthCM: 500, now: summer})
	catWinter := srv.fishBiteEnvironmentWeight(ctx, "w_catfish", fishRollContext{rigType: 12, depthCM: 500, now: winter})
	pikeSummer := srv.fishBiteEnvironmentWeight(ctx, "n.pike", fishRollContext{rigType: 12, depthCM: 500, now: summer})
	if catSummer <= pikeSummer {
		t.Fatalf("暖季底层应偏向鲶鱼: catfish=%f pike=%f", catSummer, pikeSummer)
	}
	if catWinter >= catSummer {
		t.Fatalf("冬季鲶鱼应被季节权重压低: 冬=%f 夏=%f", catWinter, catSummer)
	}
}

func TestEffectiveBaitDepthTracksFloatSinkingAndLureLayer(t *testing.T) {
	now := time.Now()
	floatState := &FishState{
		RigType: 1,
		DepthCM: 300,
		CastTs:  now.Add(-4 * time.Second),
		FallTs:  now.Add(-4 * time.Second),
	}
	if got := floatState.effectiveBaitDepthCMLocked(now); got != 100 {
		t.Fatalf("手杆下沉 4 秒后饵深=%d，期望 100cm", got)
	}
	floatState.FallTs = now.Add(-20 * time.Second)
	if got := floatState.effectiveBaitDepthCMLocked(now); got != 300 {
		t.Fatalf("手杆应停在调漂目标 300cm，实得 %d", got)
	}
	lureState := &FishState{RigType: 5, LureLayer: .8}
	if got := lureState.effectiveBaitDepthCMLocked(now); got != 400 {
		t.Fatalf("路亚水层 0.8 应折算 400cm，实得 %d", got)
	}
	if got := classifyLureMotion(0x800); got != "bottom_motionless" {
		t.Fatalf("0x800 应识别为在水底无移动，实得 %q", got)
	}
	if got := lureLayerFromMotion(0x1000, .5, 0); got != .08 {
		t.Fatalf("水面运动应映射到浅层，实得 %f", got)
	}
	// 水面系动作：犬步/激溅必须落到水面层，否则水面拟饵按中层判鱼，
	// 只能抽到中层鱼种，客户端表现为"鱼来了但不咬"。
	if got := lureLayerFromMotion(0xD1000100, .5, 0); got != .06 {
		t.Fatalf("犬步(walk_dog)应映射水面层 .06，实得 %f", got)
	}
	for _, mask := range []uint32{0x20, 0x420, 0x220, 0x820} {
		if got := lureLayerFromMotion(mask, .5, 0); got != .08 {
			t.Fatalf("激溅组合 mask=%#x 应映射水面层 .08，实得 %f", mask, got)
		}
	}
	// 犬步与激溅同时出现时，犬步仍是更具体的水面动作，保持 .06。
	if got := lureLayerFromMotion(0x520, .5, 0); got != .06 {
		t.Fatalf("犬步+激溅+收线 mask=0x520 应映射 .06，实得 %f", got)
	}
	if got := lureLayerFromMotion(0x400, .5, 0); got != .53 {
		t.Fatalf("普通收线应仍按 +.03 变化，实得 %f", got)
	}
	if got, ok := (&Server{}).rigWaterLayer(fishRollContext{rigType: 5, lureLayer: lureLayerFromMotion(0xD1000100, .5, 0)}); !ok || got > .2 {
		t.Fatalf("水面拟饵收线时水层应判水面，实得 %f", got)
	}
}

func TestLureLayerDiveClampAndRigWaterLayer(t *testing.T) {
	// dive>0 时运动推导值不得越过饵的物理泳层 dive+0.15：水面系饵匀速收线
	// 旧版按 +.03 无界漂深，深潜铁板的跳底位也越过物理深度。
	if got := lureLayerFromMotion(0x400, .30, .10); got != .25 {
		t.Fatalf("水面系饵（dive=.10）收线应钳在 dive+.15=.25，实得 %f", got)
	}
	if got := lureLayerFromMotion(0x400, .90, .10); got != .25 {
		t.Fatalf("历史漂深的水面饵收线应钳回 .25，实得 %f", got)
	}
	if got := lureLayerFromMotion(0x2000, .5, .72); got != .87 {
		t.Fatalf("深潜饵（dive=.72）跳底位应钳在 .87，实得 %f", got)
	}
	// 水面动作位不受钳：把深潜饵快收到水面是真实操作。
	if got := lureLayerFromMotion(0x1000, .5, .72); got != .08 {
		t.Fatalf("深潜饵收上水面应映射 .08，实得 %f", got)
	}
	// dive=0（未知）保持旧语义不钳。
	if got := lureLayerFromMotion(0x400, .5, 0); got != .53 {
		t.Fatalf("无 dive 时保持 +.03 语义，实得 %f", got)
	}
	srv := &Server{}
	// 路亚无运动证据：按饵名义泳层兜底，不再一律中层 .5。
	if got, ok := srv.rigWaterLayer(fishRollContext{rigType: 5,
		runtime: &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: .10}}}); !ok || got > .15 {
		t.Fatalf("水面系饵无运动证据应判表层，实得 %f", got)
	}
	if got, ok := srv.rigWaterLayer(fishRollContext{rigType: 5}); !ok || got != .5 {
		t.Fatalf("无饵证据时保持 .5 兜底，实得 %f", got)
	}
}

func TestClassifyLureMotionUsesClientStatusBits(t *testing.T) {
	cases := []struct {
		mask uint32
		want string
	}{
		{0xD1000010, "twitch"},
		{0xD1000080, "jig"},
		{0xD1000100, "walk_dog"},
		{0xD1002000, "bottom_move"},
		{0xD1004000, "trolling"},
		{0xD1010000, "stop_go"},
		{0xD1020000, "medium_jerk"},
		{0xD1040000, "little_jerk"},
		{0xD1400000, "bottom_layer_move"},
		{0xD1000404, "retrieval_pause"},
		{0xD1000400, "steady"},
		{0xD1000420, "splash"},
		{0xD1000520, "walk_dog"},
		{0xD1008000, ""},
		{0xD1100000, ""},
	}
	for _, mask := range []uint32{0x4, 0x40, 0x80, 0x100, 0x2000, 0x4000, 0x20000, 0x40000} {
		if lureMotionInWaterMask&mask == 0 {
			t.Errorf("0x%X 应算饵在水中运动", mask)
		}
	}
	for _, mask := range []uint32{0x8, 0x200, 0x800, 0x1000} {
		if lureMotionInWaterMask&mask != 0 {
			t.Errorf("0x%X 是静置或触底姿态，不应算饵在水中运动", mask)
		}
	}
	for _, tc := range cases {
		if got := classifyLureMotion(tc.mask); got != tc.want {
			t.Errorf("classifyLureMotion(0x%X)=%q，期望 %q", tc.mask, got, tc.want)
		}
	}
	if got := lureLayerFromMotion(0xD1080000, .1, 0); got != .18 {
		t.Fatalf("下沉动作应增加水层深度到 .18，实得 %f", got)
	}
}

func TestFishLayerWeightProfileSymmetricDecay(t *testing.T) {
	srv := &Server{}
	mk := func(lo, pref, hi float64) fishEcologyProfile {
		return fishEcologyProfile{LayerMin: lo, LayerPref: pref, LayerMax: hi, Enabled: true}
	}
	// 浮钓用已知的落点水深，路亚按 lureLayer，底层杆恒 .93。
	cases := []struct {
		name string
		p    fishEcologyProfile
		c    fishRollContext
		flo  float64
		fhi  float64
	}{
		{"区间内命中 pref 峰≈1", mk(.50, .70, .90), fishRollContext{rigType: 1, depthCM: 350, measuredWaterDepthM: 5}, .99, 1.001},
		{"区间内偏离 pref 落地板 0.75", mk(.50, .70, .90), fishRollContext{rigType: 1, depthCM: 255, measuredWaterDepthM: 5}, .74, .76},
		{"水面饵打鲤鱼型（出界对称衰减）", mk(.32, .65, .77), fishRollContext{rigType: 5, lureLayer: .08}, .14, .22},
		{"底钓打表层鱼（对称，保留杂口）", mk(.08, .20, .30), fishRollContext{rigType: 12}, .015, .04},
		{"极端出界取 floor 0.02", mk(.52, .78, .96), fishRollContext{rigType: 5, lureLayer: .06}, .015, .03},
		{"跳底饵打上层滤食鱼", mk(.10, .30, .55), fishRollContext{rigType: 5, lureLayer: .92}, .05, .07},
	}
	for _, tc := range cases {
		got := srv.fishLayerWeightProfile(tc.p, tc.c)
		if got < tc.flo || got > tc.fhi {
			t.Errorf("%s: factor=%f，期望 [%f,%f]", tc.name, got, tc.flo, tc.fhi)
		}
	}
	// 对称性：同量级出界距离的因子一致（旧版对"饵比鱼浅"无硬惩罚，只有高斯尾巴）。
	shallowFish := srv.fishLayerWeightProfile(mk(.08, .20, .30), fishRollContext{rigType: 12})
	deepFish := srv.fishLayerWeightProfile(mk(.52, .78, .96), fishRollContext{rigType: 5, lureLayer: .06})
	if math.Abs(shallowFish-deepFish) > .02 {
		t.Errorf("对称衰减应方向无关: 浅鱼×底钓=%f 深鱼×水面饵=%f", shallowFish, deepFish)
	}
	// runtime/spotEnv 组合（评审 P3）：路亚无运动证据时按 runtime.lure 兜底，
	// 组合下对称性同样成立。
	runtimeDeep := srv.fishLayerWeightProfile(mk(.52, .78, .96),
		fishRollContext{rigType: 5, runtime: &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: .06}}})
	if math.Abs(runtimeDeep-deepFish) > .02 {
		t.Errorf("runtime 兜底路径应与 lureLayer 路径同因子: %f vs %f", runtimeDeep, deepFish)
	}
	runtimeSurface := srv.fishLayerWeightProfile(mk(.08, .20, .30),
		fishRollContext{rigType: 5, runtime: &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: .93}}})
	if runtimeSurface > .1 {
		t.Errorf("深潜饵底钓打表层鱼应出界强衰减: %f", runtimeSurface)
	}
}

func TestFishEcologyActionWeightFallsBackToLegacyRows(t *testing.T) {
	legacy := map[string]float64{
		"moving":                  1.25,
		"bottom_motionless":       1.4,
		"water_column_motionless": 1.1,
		"surface_motionless":      1.2,
	}
	cases := []struct {
		action string
		want   float64
	}{
		{"steady", 1.25},
		{"bottom_move", 1.4},
		{"bottom_contact", 1.4},
		{"surface", 1.2},
		{"sinking", 1.1},
	}
	for _, tc := range cases {
		got, ok := fishEcologyActionWeight(legacy, tc.action)
		if !ok || got != tc.want {
			t.Errorf("action %s weight=%f,%v，期望 %f,true", tc.action, got, ok, tc.want)
		}
	}
}

func TestLurePulseOverridesSteadyReelState(t *testing.T) {
	now := time.Now()
	st := &FishState{LureMotionMask: 0xD1000400}
	st.recordLurePulseLocked(now)
	if st.LureAction != "twitch" {
		t.Fatalf("单次右键脉冲应覆盖 steady，得到 %q", st.LureAction)
	}
	st.recordLurePulseLocked(now.Add(100 * time.Millisecond))
	if st.LureAction != "jerk" {
		t.Fatalf("第二次右键脉冲应为 jerk，得到 %q", st.LureAction)
	}
	st.recordLurePulseLocked(now.Add(200 * time.Millisecond))
	if st.LureAction != "hard_twitch" {
		t.Fatalf("连续三次右键脉冲应为 hard_twitch，得到 %q", st.LureAction)
	}
}

// hCastPrepare 桥接（评审 P1/P2-4）：真实抛竿路径上验证 LureDive/LureLayer
// 无条件重置——上一杆深潜铁板的残留不得污染下一杆。
func TestCastPrepareResetsLureDiveAndLayer(t *testing.T) {
	s, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	// 路亚竿：同一竿连续两杆（评审 P1 场景：换饵后旧 LureDive 残留）
	rod, err := s.CreateItem(ctx, uid, "cast_10006_C60MH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctxCast := &Ctx{Sess: sess, Main: 14, Sub: 1, Tree: rigRequestTree(t, proto.Guid(rod.GUID)),
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}
	if _, handled := hCastPrepare(ctxCast); !handled {
		t.Fatal("hCastPrepare 未处理")
	}
	// 模拟上一杆深潜铁板的残留（写进该竿的 rod-state）
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.LureDive, st.LureLayer = .72, .72
	rig := st.RigType
	st.mu.Unlock()
	// 第二杆：无拟饵装配（currentBaits 空，lureDiveForGear=0）
	if _, handled := hCastPrepare(ctxCast); !handled {
		t.Fatal("第二杆 hCastPrepare 未处理")
	}
	st.mu.Lock()
	dive, layer := st.LureDive, st.LureLayer
	st.mu.Unlock()
	if dive != 0 {
		t.Fatalf("第二杆 LureDive 应清零（上一杆 .72 残留）: %f", dive)
	}
	if rigTypeLureFamily[rig] && layer != 0 {
		t.Fatalf("路亚第二杆 LureLayer 应清零走 runtime 兜底: %f", layer)
	}
	// 换非路亚竿：旧竿的 LureDive 残留不得带过去（各竿独立 state，天然为 0；
	// 断言新竿 state 从零开始）
	tele, err := s.CreateItem(ctx, uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, handled := hCastPrepare(&Ctx{Sess: sess, Main: 14, Sub: 1, Tree: rigRequestTree(t, proto.Guid(tele.GUID)),
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}); !handled {
		t.Fatal("hCastPrepare 未处理")
	}
	st.mu.Lock()
	dive, layer = st.LureDive, st.LureLayer
	st.mu.Unlock()
	if dive != 0 || layer != 0 {
		t.Fatalf("换竿后旧竿残留不得迁移: dive=%f layer=%f", dive, layer)
	}
}

// 换饵 + 14/7 联动（评审 P2-4 后半）：同竿装上拟饵组件后，
// lureDiveForGear 取到新饵、抛竿种子写入，14/7 运动推导受新钳制。
func TestCastPrepareLureSwapAndStepLink(t *testing.T) {
	s, _ := newRigTestServer(t)
	ctx := context.Background()
	sess := newProbeSess(s)
	uid := sess.Userid
	rod, err := s.CreateItem(ctx, uid, "cast_10006_C60MH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	lure, err := s.CreateItem(ctx, uid, "hm_popper_65f_001_lq", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hook, err := s.CreateItem(ctx, uid, "c_hook_20712", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hookRes := s.rigSetComponent(ctx, uid, rod.GUID, catHook, hook.GUID, 250,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true})
	if hookRes.Rejected || hookRes.MountedGUID == "" {
		t.Fatalf("mount hook: %+v", hookRes)
	}
	mounted := s.rigSetComponent(ctx, uid, rod.GUID, catLure, lure.GUID, 1002,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true})
	if mounted.Rejected || mounted.MountedGUID == "" {
		t.Fatalf("mount lure: %+v", mounted)
	}
	st := s.fishingStateForRod(uid, rod.GUID)
	// 不预设 RigType（新竿 state 默认 0）：复审 P2 修复前，第一杆会因
	// 旧 st.RigType=0 不做路亚种子——修复后按竿行 rigType 判定，必须种子。
	if _, handled := hCastPrepare(&Ctx{Sess: sess, Main: 14, Sub: 1, Tree: rigRequestTree(t, proto.Guid(rod.GUID)),
		DecodeOK: true, ExpectResponse: true, Log: logging.New("debug", "console")}); !handled {
		t.Fatal("hCastPrepare 未处理")
	}
	st.mu.Lock()
	dive, layer := st.LureDive, st.LureLayer
	st.mu.Unlock()
	if dive != .10 || layer != .10 {
		t.Fatalf("新竿第一杆（RigType=0）种子应为 dive=layer=0.10: dive=%f layer=%f", dive, layer)
	}
	// 场景 B：float 残留（RigType=1）→ 换路亚钓组第一杆同样要种子
	st.mu.Lock()
	st.RigType = 1
	st.LureDive, st.LureLayer = 0, 0
	st.mu.Unlock()
	if _, handled := hCastPrepare(&Ctx{Sess: sess, Main: 14, Sub: 1, Tree: rigRequestTree(t, proto.Guid(rod.GUID)),
		DecodeOK: true, ExpectResponse: true, Log: logging.New("debug", "console")}); !handled {
		t.Fatal("float 残留后 hCastPrepare 未处理")
	}
	st.mu.Lock()
	dive, layer = st.LureDive, st.LureLayer
	st.mu.Unlock()
	if dive != .10 || layer != .10 {
		t.Fatalf("float 残留第一杆种子应为 dive=layer=0.10: dive=%f layer=%f", dive, layer)
	}
	sendStep := func(anim uint64) {
		t.Helper()
		fields := make([]proto.Field, 7)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1].Num = nil // f1 缺失：本用例验证运动位推导
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(anim)}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("loc1_02")} // 真实协议 f3=STR 地点；f6 是 U32 浮点
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.New("debug", "console")}); !ok {
			t.Fatal("14/7 未处理")
		}
	}
	sendStep(0x400)
	st.mu.Lock()
	layer = st.LureLayer
	st.mu.Unlock()
	if layer != .13 {
		t.Fatalf("steady 收线应 +0.03: %f", layer)
	}
	sendStep(0x100)
	st.mu.Lock()
	layer = st.LureLayer
	st.mu.Unlock()
	if layer != .06 {
		t.Fatalf("犬步应映射水面层 .06: %f", layer)
	}
}

// 评审 P2-1：同一根竿从路亚换回非路亚钓组时，旧 LureAction/LureMotionMask
// 不得残留。旧实现只按 newRigType 判断，非路亚分支不再重置；这里用一根
// tele 竿 + 手工写入旧路亚状态复现该路径。
func TestCastPrepareClearsStaleLureStateOnNonLureRod(t *testing.T) {
	s, _ := newRigTestServer(t)
	ctx := context.Background()
	sess := newProbeSess(s)
	uid := sess.Userid
	rod, err := s.CreateItem(ctx, uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.RigType = 5 // 模拟这根竿此前是路亚钓组
	st.LureAction = "steady"
	st.LureMotionMask = 0x400
	st.LureLayer = .72
	st.LureDive = .72
	st.LureDepthCM = 21524 // 上一杆海图实测饵深，14/1 必须清零（P1-2）
	st.mu.Unlock()
	if _, handled := hCastPrepare(&Ctx{Sess: sess, Main: 14, Sub: 1, Tree: rigRequestTree(t, proto.Guid(rod.GUID)),
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}); !handled {
		t.Fatal("hCastPrepare 未处理")
	}
	st.mu.Lock()
	action, mask, layer, dive, depthCM := st.LureAction, st.LureMotionMask, st.LureLayer, st.LureDive, st.LureDepthCM
	st.mu.Unlock()
	if action != "" || mask != 0 || layer != 0 || dive != 0 || depthCM != 0 {
		t.Fatalf("非路亚竿抛竿后旧拟饵状态必须清零: action=%q mask=%#x layer=%f dive=%f depthCM=%d",
			action, mask, layer, dive, depthCM)
	}
}

func TestFloatWaterLayerUsesMeasuredColumn(t *testing.T) {
	srv := &Server{}
	for _, tc := range []struct {
		waterM, want float64
	}{{.30, .6}, {3, .06}, {.12, 1}} {
		c := fishRollContext{rigType: 1, depthCM: 18, measuredWaterDepthM: tc.waterM}
		if got, ok := srv.rigWaterLayer(c); !ok || math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("18cm in %gm of water: layer=%g want %g", tc.waterM, got, tc.want)
		}
	}
}

func TestFloatEcologySkipsUnknownWaterLayer(t *testing.T) {
	srv := &Server{}
	p := defaultFishEcology("crucian")
	for _, waterM := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		c := fishRollContext{rigType: 1, depthCM: 18, measuredWaterDepthM: waterM,
			spotEnv: fishSpotEnvironment{Known: true, DepthM: 10}}
		if got := srv.fishLayerWeightProfile(p, c); got != 1 {
			t.Errorf("unknown water column %g: layer weight=%g want 1", waterM, got)
		}
	}
}

func TestFloatEcologyContinuousAtToleranceEdge(t *testing.T) {
	srv := &Server{}
	for _, tc := range []struct {
		pref   float64
		edgeCM int64
	}{{.2, 60}, {.8, 440}} {
		p := fishEcologyProfile{LayerMin: .2, LayerPref: tc.pref, LayerMax: .8}
		c := fishRollContext{rigType: 1, measuredWaterDepthM: 5, depthCM: tc.edgeCM - 1}
		left := srv.fishLayerWeightProfile(p, c)
		c.depthCM += 2
		right := srv.fishLayerWeightProfile(p, c)
		if math.Abs(left-right) > .04 {
			t.Errorf("weights jumped across %dcm edge: %g and %g", tc.edgeCM, left, right)
		}
	}
}

// 14/7 f1 是钩体垂直坐标（y<=0 在水下或恰在水面），f10 是当前钩位水深。
// 表层窗口按 f1/f10 实测归一并钳到哨兵；离水(y>0)虽返回 false，但调用方写
// 表层哨兵而非回退运动位（P0-1/P3-3）。
func TestLureLayerFromDepthUsesMeasuredVerticalPosition(t *testing.T) {
	cases := []struct {
		y, waterM, want float64
		ok              bool
	}{
		{-0.81, 3.983, .2034, true},
		{-3.95, 3.967, .9957, true},
		{-10.4, 10.43, .9971, true},
		{-1.5, 3.9, .3846, true},
		// 跨地图实证：挪威海 215 坑 / 阿赫图巴河 / 白河触底帧，
		// -f1/f10 分别 1.002/0.999/0.991，均应按实测水深归一化并钳到 1。
		{-215.238, 214.798, 1, true},
		{-11.557, 11.571, .9988, true},
		{-1.339, 1.351, .9911, true},
		{-3.95, 0, 0, false},    // P1-1：f10 缺失不伪造 5m 分母贴底，回退运动位
		{-3.95, -1, 0, false},   // f10 负值无效
		{-3.95, 0.03, 0, false}, // f10 过浅无效
		{-0.01, 4, .01, true},   // 表层哨兵，避免被当成未知水层
		{0, 4, .01, true},       // 水面系拟饵贴水面
		{1.58, 4, 0, false},     // 钩体高于水面：离水态
		{math.NaN(), 4, 0, false},
		{math.Inf(1), 4, 0, false},
	}
	for _, tc := range cases {
		got, ok := lureLayerFromDepth(tc.y, tc.waterM)
		if ok != tc.ok || math.Abs(got-tc.want) > 1e-3 {
			t.Errorf("lureLayerFromDepth(%g,%g) = (%g,%v), want (%g,%v)", tc.y, tc.waterM, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLureDepthAnomalous(t *testing.T) {
	cases := []struct {
		y, waterM float64
		want      bool
	}{
		{-3.95, 3.967, false},
		{-10.4, 10.43, false},
		// 跨地图三杆最深帧：226 条 14/7 全部通过校验，不得误伤。
		{-215.238, 214.798, false},
		{-11.557, 11.571, false},
		{-1.339, 1.351, false},
		{-3.2, 3, false},
		{-3.5, 3, true},
		{-12, 3, true},
		{0, 3, false},
		{-3.95, 0, false},
	}
	for _, tc := range cases {
		if got := lureDepthAnomalous(tc.y, tc.waterM); got != tc.want {
			t.Errorf("lureDepthAnomalous(%g,%g) = %v, want %v", tc.y, tc.waterM, got, tc.want)
		}
	}
}

func TestFishingStepLureLayerPrefersDepthOverMotion(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.LureLayer = .9
	st.LureDive = .1
	st.mu.Unlock()

	sendStep := func(anim uint64, y, waterM float64) {
		t.Helper()
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(y))))}
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(anim)}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")} // 真实协议 f3=STR 地点；f6 是 U32 浮点
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(waterM))))}
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
			t.Fatal("14/7 未处理")
		}
	}
	state := func() (float64, int64) {
		t.Helper()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.LureLayer, st.LureDepthCM
	}

	// 勺子抓包最深帧：f5=0 但 f1=-3.95、f10=3.967，应接近水底 .996，
	// 而不是上一帧 .9，也不是固定 5m 分母得到的 .79。
	sendStep(0, -3.95, 3.967)
	layer, depthCM := state()
	if math.Abs(layer-.9957) > 1e-3 || depthCM != 395 {
		t.Fatalf("14/7 f1=-3.95 应取 .996/395cm，得到 %f/%d", layer, depthCM)
	}

	// 关键回归：推进 LureLayerAt 超过 1.5s 并切换 anim=0x400，
	// 有 f1 证据时仍不得被 lureLayerFromMotion 覆盖。
	st.mu.Lock()
	st.LureLayerAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	sendStep(0x400, -3.95, 3.967)
	layer, depthCM = state()
	if math.Abs(layer-.9957) > 1e-3 || depthCM != 395 {
		t.Fatalf("动画位变化且超时后不得回退运动位，得到 %f/%d", layer, depthCM)
	}

	// 钩体高于水面：明确离水态，绝不留着上一帧深水值。
	sendStep(0x400, 1.58, 3.967)
	layer, depthCM = state()
	if layer != lureSurfaceLayer || depthCM != 0 {
		t.Fatalf("离水态应为表层哨兵/0cm，得到 %f/%d", layer, depthCM)
	}

	// P0-1 回归（评审 P2-3 补充）：f1>0 的证据帧在超过 1.5s 节流窗口、且动画位
	// 变化后，仍必须写表层哨兵并清 LureDepthCM，绝不能被 lureLayerFromMotion
	// 覆盖（旧实现在 logEligible 分支会把离水态退回运动位深水层）。
	st.mu.Lock()
	st.LureLayer = .9
	st.LureLayerAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	sendStep(0x0, 1.58, 3.967) // anim 从 0x400 变 0x0，且已超时
	layer, depthCM = state()
	if layer != lureSurfaceLayer || depthCM != 0 {
		t.Fatalf("超时+anim 变化后 f1>0 仍应表层哨兵/0cm，得到 %f/%d", layer, depthCM)
	}

	// 水面系拟饵 y=0：表层哨兵，同样不回退运动位。
	sendStep(0x400, 0, 3.967)
	layer, depthCM = state()
	if layer != lureSurfaceLayer || depthCM != 0 {
		t.Fatalf("表层 y=0 应为表层哨兵/0cm，得到 %f/%d", layer, depthCM)
	}

	// -0.05 <= f1 <= 0 表层窗口（旧版 f1>=-0.05 保持上一帧的边界）：
	// 当前口径把该窗口视为有效浅层深度证据，按 f1/f10 归一化后钳到 >= 表层哨兵，
	// 绝不再"保持上一帧"深水值；绝对饵深按 f1 实测（几厘米）。
	for _, y := range []float64{-0.05, -0.01} {
		st.mu.Lock()
		st.LureLayer = .9
		st.mu.Unlock()
		sendStep(0x400, y, 3.967)
		layer, depthCM = state()
		wantLayer := math.Max(lureSurfaceLayer, -y/3.967)
		if math.Abs(layer-wantLayer) > 1e-3 || depthCM != int64(math.Round(-y*100)) {
			t.Fatalf("表层窗口 y=%g 应为 %f/%dcm，得到 %f/%d", y, wantLayer, int64(math.Round(-y*100)), layer, depthCM)
		}
	}

	// 白河表水饵整杆 f1=0.006~0.105 的微小正值：正常浮态，按表层哨兵处理，
	// 不得当成离水态，也不得回退运动位（f5=0x500 犬步会给 .06）。
	for _, y := range []float64{0.009, 0.046, 0.105} {
		sendStep(0x500, y, 3.66)
		layer, depthCM = state()
		if layer != lureSurfaceLayer || depthCM != 0 {
			t.Fatalf("表水饵 y=%g 应为表层哨兵/0cm，得到 %f/%d", y, layer, depthCM)
		}
	}

	// 实测深度明显超过 f10（跨地图水面基准非 0 的典型症状）：拒绝本帧 f1，
	// 回退运动位并清掉旧实测饵深，避免分裂。
	st.mu.Lock()
	st.LureLayer = .9
	st.LureLayerAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	sendStep(0x400, -12, 3)
	layer, depthCM = state()
	// 名义泳层 dive=.1 会把运动位结果钳到 .25，这是既有口径。
	if math.Abs(layer-.25) > 1e-3 || depthCM != 0 {
		t.Fatalf("异常深度应回退运动位 .25/0cm，得到 %f/%d", layer, depthCM)
	}
}

// P1 回归：f10 无效时不能让每帧无效数据持续刷新 LureLayerAt，否则运动位
// 回退的 1.5 秒节流窗口永远打不开，LureLayer 会停在上一帧深水值，而
// LureDepthCM 已按本帧 f1 更新，形成两套互相矛盾的水层。
func TestFishingStepInvalidWaterDepthDoesNotStarveMotionFallback(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.LureDive = .1
	st.LureLayer = .5
	st.mu.Unlock()

	send := func(y, waterM float64) {
		t.Helper()
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(y))))}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")}
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x400)}
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(waterM))))}
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
			t.Fatal("14/7 未处理")
		}
	}

	// 先建立有效实测水层，并记录真正更新相对水层的时刻。
	send(-3.95, 3.967)
	st.mu.Lock()
	validLayer, validAt := st.LureLayer, st.LureLayerAt
	st.mu.Unlock()
	if math.Abs(validLayer-.9957) > 1e-3 {
		t.Fatalf("有效 f10 应得到 .9957，实际 %f", validLayer)
	}

	// 同一动画位收到无效 f10：绝对饵深更新，但相对水层尚未到回退窗口，
	// 因此不得刷新 LureLayerAt。旧实现会在这里消耗掉唯一的节流窗口。
	send(-1, 0)
	st.mu.Lock()
	layerAfterInvalid := st.LureLayer
	atAfterInvalid := st.LureLayerAt
	depthAfterInvalid := st.LureDepthCM
	st.mu.Unlock()
	if math.Abs(layerAfterInvalid-.9957) > 1e-3 || depthAfterInvalid != 100 {
		t.Fatalf("无效 f10 帧应为旧相对水层 .9957/实测 100cm，实际 %f/%d", layerAfterInvalid, depthAfterInvalid)
	}
	if !atAfterInvalid.Equal(validAt) {
		t.Fatalf("无效 f10 帧不得刷新 LureLayerAt：有效帧=%v，无效帧后=%v", validAt, atAfterInvalid)
	}

	// 模拟 1.5 秒窗口到期；同一动画位仍应重新进入运动位回退。
	st.mu.Lock()
	st.LureLayerAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	send(-1, 0)
	st.mu.Lock()
	layer, depthCM := st.LureLayer, st.LureDepthCM
	st.mu.Unlock()
	if math.Abs(layer-.25) > 1e-3 || depthCM != 100 {
		t.Fatalf("节流到期后应回退运动位 .25/100cm，实际 %f/%d", layer, depthCM)
	}
}

// P2-3：14/7 处理器级非有限/无效字段边界。纯函数 lureDepthCMFromY 已有 NaN/Inf
// 用例，这里验证整条 hFishingStep 链路（字段解码 → hasDepthY → 分支）同样稳健：
// f1 NaN/Inf 视为无证据回退运动位；f10 为负/NaN 时相对水层回退运动位，但绝对
// 饵深只依赖 f1、仍按实测写入（P1-1 解耦），不得被伪造成贴底或溢出。
func TestFishingStepDepthNonFiniteFields(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.LureDive = 0
	st.mu.Unlock()

	// send 直接写 float32 位型，避免经 float64 丢失 NaN/Inf 语义。
	send := func(yBits, tenBits uint32) (float64, int64) {
		t.Helper()
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(yBits))}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")} // 真实协议 f3=STR
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x400)}
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(tenBits))}
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
			t.Fatal("14/7 未处理")
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.LureLayer, st.LureDepthCM
	}
	bits := func(f float32) uint32 { return math.Float32bits(f) }
	reset := func() {
		t.Helper()
		st.mu.Lock()
		st.LureLayer = .5
		st.LureLayerAt = time.Time{}
		st.mu.Unlock()
	}

	// f1=NaN：hasDepthY=false → 回退运动位（0x400 收线，.5+.03=.53），清绝对饵深。
	reset()
	layer, depthCM := send(bits(float32(math.NaN())), bits(3.967))
	if math.Abs(layer-.53) > 1e-3 || depthCM != 0 {
		t.Fatalf("f1=NaN 应回退运动位 .53/0cm，得到 %f/%d", layer, depthCM)
	}
	// f1=+Inf：同样无有效深度证据。
	reset()
	layer, depthCM = send(bits(float32(math.Inf(1))), bits(3.967))
	if math.Abs(layer-.53) > 1e-3 || depthCM != 0 {
		t.Fatalf("f1=+Inf 应回退运动位 .53/0cm，得到 %f/%d", layer, depthCM)
	}
	// f1=-Inf：非有限，hasDepthY=false，不得被当成极端深水。
	reset()
	layer, depthCM = send(bits(float32(math.Inf(-1))), bits(3.967))
	if math.Abs(layer-.53) > 1e-3 || depthCM != 0 {
		t.Fatalf("f1=-Inf 应回退运动位 .53/0cm，得到 %f/%d", layer, depthCM)
	}
	// f10 为负：相对水层回退运动位，绝对饵深仍按 f1 实测 395cm。
	reset()
	layer, depthCM = send(bits(-3.95), bits(-5))
	if math.Abs(layer-.53) > 1e-3 || depthCM != 395 {
		t.Fatalf("f10=-5 应回退运动位 .53 且保留实测 395cm，得到 %f/%d", layer, depthCM)
	}
	// f10=NaN：同上，且 lureDepthAnomalous 对 NaN f10 返回 false，不误判异常帧。
	reset()
	layer, depthCM = send(bits(-3.95), bits(float32(math.NaN())))
	if math.Abs(layer-.53) > 1e-3 || depthCM != 395 {
		t.Fatalf("f10=NaN 应回退运动位 .53 且保留实测 395cm，得到 %f/%d", layer, depthCM)
	}
}

// P3-1：14/7 的 f1/f10 必须是 U32 承载的 float32 位型。字段 Op 不匹配时
// 按“无证据”回退运动位，不得把其它类型里的相同位型误读成实测深度。
func TestFishingStepTelemetryRequiresU32Op(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.LureLayer = .5
	st.LureDive = .1
	st.mu.Unlock()

	fields := make([]proto.Field, 11)
	for i := range fields {
		fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
	}
	bits := func(f float32) uint64 { return uint64(math.Float32bits(f)) }
	fields[1] = proto.Field{Op: "BYTE", Num: ptrU64(bits(-3.95))} // 错误 Op：位型相同但类型不对
	fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")}
	fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x400)} // 收线位触发运动位推导
	fields[10] = proto.Field{Op: "BYTE", Num: ptrU64(bits(3.967))}
	if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
		Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatal("14/7 未处理")
	}
	st.mu.Lock()
	layer, depthCM := st.LureLayer, st.LureDepthCM
	st.mu.Unlock()
	// 0x400 → .5+.03=.53，再受 dive+.15=.25 钳制；错误 Op 不得写实测 395cm。
	if math.Abs(layer-.25) > 1e-3 || depthCM != 0 {
		t.Fatalf("f1/f10 非 U32 应按无证据回退运动位 .25/0cm，得到 %f/%d", layer, depthCM)
	}
}

// P3-2：实测坐标日志必须用独立节流戳，不能复用 LureLayerAt——深度证据帧每帧
// 都会刷新 LureLayerAt，1.5s 窗口永远打不开，自然下沉（f5 恒 0）时就只剩首帧
// 一条坐标日志，跨地图抓包无法从服务端日志核对 f1/f10。
func TestFishingStepTelemetryLogThrottledIndependently(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.LureLayer = .5
	st.LureDive = .1
	st.mu.Unlock()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	send := func(anim uint64, y float64) {
		t.Helper()
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(y))))}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")}
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(anim)}
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(10))))}
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logger}); !ok {
			t.Fatal("14/7 未处理")
		}
	}
	telemetryLogs := func() int { return strings.Count(buf.String(), "14/7 实测深度坐标") }

	// 首帧：节流戳为零 → 必打。
	send(0, -1)
	if got := telemetryLogs(); got != 1 {
		t.Fatalf("首帧应打 1 条实测坐标日志，得到 %d", got)
	}
	// 立即再发：仍在 1.5s 窗口内 → 不重复刷屏。
	send(0, -2)
	if got := telemetryLogs(); got != 1 {
		t.Fatalf("窗口内不应重复打日志，得到 %d", got)
	}
	// 关键回归：只推进独立节流戳（深度证据帧仍会刷新 LureLayerAt），
	// 旧实现复用 LureLayerAt 时这里永远打不出第二条。
	st.mu.Lock()
	st.LureTelemetryLogAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	send(0, -3)
	if got := telemetryLogs(); got != 2 {
		t.Fatalf("超过 1.5s 后应再打 1 条实测坐标日志，得到 %d", got)
	}
	// 动画位变化帧由 changed 日志承担（已带 y/water_m），坐标日志不重复。
	st.mu.Lock()
	st.LureTelemetryLogAt = time.Now().Add(-2 * time.Second)
	st.mu.Unlock()
	send(0x400, -4)
	if got := telemetryLogs(); got != 2 {
		t.Fatalf("changed 帧不应重复打坐标日志，得到 %d", got)
	}
	if !strings.Contains(buf.String(), "14/7 钓组动画位") || !strings.Contains(buf.String(), "water_m=") {
		t.Fatalf("changed 日志应带 y/water_m：%s", buf.String())
	}
}

// 挪威海 215 坑抓包给出海钓 14/7 实证（f10 稳定 215m、触底 -f1/f10=1.002、
// 226 帧 0 异常），P1-1 的保护前提不再成立。海钓路亚 50–54 现在与淡水路亚
// 统一消费 f1/f10：有效 f10 时按实测水层/绝对饵深，f10 缺失时回退运动位，
// 不得用 5m 分母把 100m+ 深水铁板钳成贴底。
func TestFishingStepMarineLureUsesTelemetry(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 50
	st.LureLayer = .5
	st.LureDive = 0
	st.mu.Unlock()

	step := func(waterM float32) (float64, int64) {
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(-3.95))))}
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x400)}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")} // 真实协议 f3=STR 地点；f6 是 U32 浮点
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(waterM)))}
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
			t.Fatal("14/7 未处理")
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.LureLayer, st.LureDepthCM
	}

	// 海图实证量级：f10=3.967 时按实测归一化，得 .9957/395cm。
	layer, depthCM := step(3.967)
	if math.Abs(layer-.9957) > 1e-3 || depthCM != 395 {
		t.Fatalf("海钓路亚有效 f10 应按实测水层，得到 %f/%dcm", layer, depthCM)
	}
	if got := st.effectiveBaitDepthCMLocked(time.Now()); got != 395 {
		t.Fatalf("海钓路亚有 f1 证据应用实测饵深 395cm，得到 %d", got)
	}

	// f10 缺失：相对水层回退运动位，绝不被 5m 分母钳成贴底 1.0；
	// 绝对饵深仍由 f1 实测得 395cm（与归一化基准无关，P1-2 口径）。
	// 先把 LureLayer 复位到 .5，避免上一帧实测值影响运动位推导。
	st.mu.Lock()
	st.LureLayer = .5
	st.LureLayerAt = time.Time{}
	st.mu.Unlock()
	layer, depthCM = step(0)
	if math.Abs(layer-.53) > 1e-3 || depthCM != 395 {
		t.Fatalf("海钓路亚 f10 缺失应回退运动位 .53 且保留实测 395cm，得到 %f/%d", layer, depthCM)
	}
}

// P1-2：14/7 f1 换算绝对饵深必须防溢出与穿模。
// f10 有效时按钩位水深钳制；f10 缺失/异常时套 500m 全局上限；
// 极端负值不得在 float64→int64 时变成负数或极小值。
func TestLureDepthCMFromYClamps(t *testing.T) {
	cases := []struct {
		name      string
		y, waterM float64
		want      int64
	}{
		{"正常勺子", -3.95, 3.967, 395},
		{"水面", 0, 3.967, 0},
		{"高于零点", 0.5, 3.967, 0},
		{"NaN", math.NaN(), 3, 0},
		{"负无穷", math.Inf(-1), 3, 0},
		// 穿模下坠：f10=3m 时钳到 3*1.05+0.10=3.25m，不得直接写 1200cm。
		{"穿模", -12, 3, 325},
		// 正常深水不误伤：挪威海 -215.238 / f10=214.798 → 21524cm。
		{"深水正常", -215.238, 214.798, 21524},
		// 极端负值：f10 缺失或非有限时套 500m 上限，绝不能溢出。
		{"极端值无f10", -1e30, 0, 50000},
		{"极端值f10无穷", -1e30, math.Inf(1), 50000},
	}
	for _, tc := range cases {
		if got := lureDepthCMFromY(tc.y, tc.waterM); got != tc.want {
			t.Errorf("%s: lureDepthCMFromY(%g,%g)=%d, want %d", tc.name, tc.y, tc.waterM, got, tc.want)
		}
	}
}

// P1-2：14/7 收到极端 f1 负值且 f10 缺失时，绝对饵深钳到 50000cm 而非溢出；
// 14/4 收竿后拟饵运行态全部清零，声呐/上下文不会再读到上一杆残留。
func TestFishingStepDepthClampAndFishingEndClears(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.mu.Unlock()

	fields := make([]proto.Field, 11)
	for i := range fields {
		fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
	}
	fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(-1e30))))}
	fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x400)}
	fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")} // 真实协议 f3=STR 地点；f6 是 U32 浮点
	if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
		Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatal("14/7 未处理")
	}
	st.mu.Lock()
	got := st.LureDepthCM
	st.mu.Unlock()
	if got != 50000 {
		t.Fatalf("极端 f1 应钳到 50000cm，得到 %d", got)
	}

	// 14/4 收竿：与 14/1、装备移除/回收共用 resetLureRuntimeLocked。
	hFishingEnd(&Ctx{Sess: sess, Log: logging.Discard()})
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.LureDepthCM != 0 || st.LureLayer != 0 || st.LureDive != 0 ||
		st.LureMotionMask != 0 || st.LureAction != "" || !st.LureLayerAt.IsZero() {
		t.Fatalf("收竿后拟饵运行态应清零，得到 depth=%d layer=%g dive=%g mask=%#x action=%q at=%v",
			st.LureDepthCM, st.LureLayer, st.LureDive, st.LureMotionMask, st.LureAction, st.LureLayerAt)
	}
}

// P1-3：hFishingStep 解锁后不得再读 st 字段（尤其持锁约定的
// effectiveBaitDepthCMLocked）。本测试让两个 goroutine 并发：一个反复
// 发 14/7 帧触发 changed 日志块，另一个反复持锁改写日志涉及的 st 字段。
// 修复前在 -race 下会报 data race；修复后只读锁内快照，无竞争。
func TestFishingStepLogUsesSnapshotsNoRace(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.RigType = 5
	st.CastActive = false // 不触发入水/补排/排咬钩等副作用
	st.mu.Unlock()

	step := func(anim uint64) {
		fields := make([]proto.Field, 11)
		for i := range fields {
			fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
		}
		fields[1] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(-2.5))))}
		fields[5] = proto.Field{Op: "U32", Num: ptrU64(anim)}
		fields[3] = proto.Field{Op: "STR", Str: strPtr("lvl3_20")} // 真实协议 f3=STR 地点；f6 是 U32 浮点
		fields[10] = proto.Field{Op: "U32", Num: ptrU64(uint64(math.Float32bits(float32(3.0))))}
		hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7,
			Tree: proto.Args524(proto.Obj("lobemkloehp", 0, fields...)), DecodeOK: true, Log: logging.Discard()})
	}

	const rounds = 60
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			// 动画位每帧交替，保证 changed=true 走进日志块。
			step(uint64(0x400 + i%2))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			st.mu.Lock()
			st.LureLayer = float64(i) / 100
			st.LureDepthCM = int64(i)
			st.LureAction = "steady"
			st.MarineState = i
			st.MarineLayer = float64(i) / 100
			st.ReelSetting = int64(i)
			st.LureStateAt = time.Now()
			st.GearGuid = "gear-x"
			st.mu.Unlock()
		}
	}()
	wg.Wait()
}

// 14/7 当场用 f1 算绝对饵深，f10 只用于相对水层，不作为状态保存。
// 勺子抓包 f1=-3.95、f10=3.967 → 相对 .9957 → 绝对 395cm。
func TestEffectiveBaitDepthUsesMeasuredDepth(t *testing.T) {
	now := time.Now()
	st := &FishState{RigType: 5, LureLayer: .9957, LureDepthCM: 395}
	if got := st.effectiveBaitDepthCMLocked(now); got != 395 {
		t.Fatalf("14/7 实测饵深应直接返回 395cm，得到 %d", got)
	}
	st.LureDepthCM = 0
	if got := st.effectiveBaitDepthCMLocked(now); got != 498 {
		t.Fatalf("无 f1 证据才退旧口径 .9957×5m = 498cm，得到 %d", got)
	}
}
