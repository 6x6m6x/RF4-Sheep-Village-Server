package gameserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const defaultCompetitionDurationSec int64 = 3600

func registerCompetitionHandlers(d *Dispatch) {
	d.Register(6, 1, hCompetitionList)
	d.Register(6, 2, hCompetitionLoad)
	d.Register(6, 3, hCompetitionResults)
	d.Register(6, 4, hCompetitionCreate)
	d.Register(6, 5, hCompetitionChange)
	d.Register(6, 6, hCompetitionKick)
	d.Register(6, 7, hCompetitionJoin)
	d.Register(6, 8, hCompetitionLeave)
	d.Register(6, 9, hCompetitionChangeTeam)
	d.Register(6, 10, hCompetitionReady)
	d.Register(6, 11, hCompetitionMessage)
	d.Register(6, 12, hCompetitionStart)
	d.Register(6, 13, hCompetitionTestCreate)
	d.Register(6, 14, hCompetitionTestJoin)
}

func competitionDB(ctx *Ctx) *store.DB {
	if ctx == nil || ctx.Sess == nil || ctx.Sess.Srv == nil {
		return nil
	}
	return ctx.Sess.Srv.DB
}

func encodeCompetitionValue(ctx *Ctx, v *proto.Value) ([]byte, bool) {
	body, err := proto.EncodeValue(v, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("6/x 响应编码失败", "cmd", ctx.Key(), "err", err)
		return nil, false
	}
	return body, true
}

func competitionNull(ctx *Ctx) ([]byte, bool) {
	return encodeCompetitionValue(ctx, proto.Null())
}

// pushCompetitionMembers 把一条赛事推送发给该赛事所有当前在线成员。
// 官服 6/16（赛事更新）/6/17（赛事移除）都是 S2C push，expect=1：
//   - 6/16 body = args(524)[更新后的赛事对象]，合同 ["obj:1"]；
//   - 6/17 body = 空 args(524)，合同 []。
//
// 抓包实证：6/4 创建、6/5 编辑后官服各推 2 条 6/16（call 号相邻），
// 6/8 退出后推 1 条 6/17。客户端依赖这些推送重绘比赛面板；本地缺失时
// 会出现"编辑无反应 / N 无法切回 / ESC 黑屏"。
//
// 只推在线成员（离线玩家不缓存推送），并复用 liveSessionByUID 按 uid 定位；
// 不持有 s.mu 时推送，避免死锁。
func pushCompetitionMembers(ctx *Ctx, c *store.Competition, main, sub uint8, body *proto.Value) {
	if ctx == nil || ctx.Sess == nil || ctx.Sess.Srv == nil || c == nil {
		return
	}
	srv := ctx.Sess.Srv
	seen := make(map[int64]bool, len(c.Members)+1)
	for _, m := range competitionMembersWithOwner(c) {
		if seen[m.UID] {
			continue
		}
		seen[m.UID] = true
		sess := srv.liveSessionByUID(m.UID)
		if sess == nil || sess.Closed() {
			continue
		}
		sess.Push(main, sub, body)
	}
}

// pushCompetitionUpdate 推 6/16：把更新后的赛事对象推给所有在线成员。
// times=2 对齐官服（创建/编辑后实包连推 2 条）；每次生成独立 call_id。
func pushCompetitionUpdate(ctx *Ctx, c *store.Competition, times int) {
	pushCompetitionUpdateWithState(ctx, c, times, competitionDisplayState(c))
}

// pushCompetitionUpdateWithState 与 pushCompetitionUpdate 相同，但允许显式指定
// 赛事对象 f3。官服在全员准备后连推两条：第一条 f3=1（成员状态已更新），
// 第二条 f3=5（可开始）；两条实包除 f3 外逐字节相同。
func pushCompetitionUpdateWithState(ctx *Ctx, c *store.Competition, times int, displayState uint32) {
	if times < 1 {
		times = 1
	}
	for i := 0; i < times; i++ {
		pushCompetitionMembers(ctx, c, 6, 16, proto.Args524(buildCompetitionObjectWithState(c, displayState)))
	}
}

// pushCompetitionUpdateAfter 兼容官服两种请求形态：tail=0x00 有响应时先回包
// 再推 6/16；tail=0x01（fire-and-forget）时 dispatch 不执行 AfterResponse
// 回调，必须当场推，否则客户端永远看不到准备/开始后的状态变化。
func pushCompetitionUpdateAfter(ctx *Ctx, c *store.Competition, times int) {
	send := func() { pushCompetitionUpdate(ctx, c, times) }
	if ctx != nil && ctx.ExpectResponse {
		ctx.AfterResponse(send)
		return
	}
	send()
}

// pushCompetitionReadyAfter 对齐官服 6/10 准备后的双推送：先 f3=1 更新成员
// 状态，再 f3=5 点亮房主"开始比赛"按钮。fire-and-forget 时同样必须当场推。
func pushCompetitionReadyAfter(ctx *Ctx, c *store.Competition) {
	send := func() {
		pushCompetitionUpdateWithState(ctx, c, 1, uint32(store.CompetitionRegistration))
		pushCompetitionUpdate(ctx, c, 1)
	}
	if ctx != nil && ctx.ExpectResponse {
		ctx.AfterResponse(send)
		return
	}
	send()
}

// pushCompetitionRemoved 推 6/17：赛事解散/退出后，把空 args 推给（原）所有在线成员。
// 注意：最后一个成员退出时比赛行已被删除，c.Members 用的是退出前读到的快照。
func pushCompetitionRemoved(ctx *Ctx, c *store.Competition) {
	pushCompetitionMembers(ctx, c, 6, 17, proto.Args524())
}

func hCompetitionNoReply(ctx *Ctx) ([]byte, bool) {
	return nil, true
}

// competitionMembersWithOwner 保证房主一定在参赛者数组里，且按 UID 升序排列。
// 官服 6/16 全流程实包（seq925 房主 3506384、玩家 1225255）：成员按 UID 升序，
// 房主 f1=1（队长）、f2=2（恒已准备），玩家 f1=0；房主并不排在第一位。
// 之前把房主强制排第一与官服相反，客户端按位次识别参赛者时会错判，
// 表现为列表人数不对、参赛者全部准备好后"开始比赛"仍灰。
func competitionMembersWithOwner(c *store.Competition) []store.CompetitionMember {
	if c == nil {
		return nil
	}
	out := make([]store.CompetitionMember, 0, len(c.Members)+1)
	seen := make(map[int64]bool, len(c.Members)+1)
	for _, m := range c.Members {
		seen[m.UID] = true
		if m.UID == c.Owner {
			// 房主 f1=1、f2=2 恒已准备（官服实包），用副本覆盖，不动库里的值。
			out = append(out, store.CompetitionMember{UID: m.UID, Team: 1, Ready: true})
		} else {
			out = append(out, m)
		}
	}
	if c.Owner != 0 && !seen[c.Owner] {
		// 老赛事漏写房主成员行时兜底，避免列表 0/N、开始按钮不可用。
		out = append(out, store.CompetitionMember{UID: c.Owner, Team: 1, Ready: true})
	}
	// 官服成员按 UID 升序下发（与 seq749/925 一致），不再把房主提到首位。
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

// competitionMemberState 把本地 member 状态映射成官服 khkhngaihbk.f2。
// 官服 6/16 实包实证：成员刚加入时 f2=1，点准备（6/10）后 f2=2。
// 之前映射写反（已准备=1），客户端看到的状态与按钮操作对不上，导致
// 参与玩家点准备无效、主人看不到全员准备而无法开始比赛。
func competitionMemberState(m store.CompetitionMember) uint32 {
	if m.Ready {
		return 2
	}
	return 1
}

// competitionAllReady 判断报名中的赛事是否已全员准备。官服只有创建者一人时
// 不下发 f3=5，至少要有另一名参赛者也准备好才进入"可开始"显示态。
func competitionAllReady(c *store.Competition) bool {
	members := competitionMembersWithOwner(c)
	if len(members) < 2 {
		return false
	}
	for _, m := range members {
		if !m.Ready {
			return false
		}
	}
	return true
}

// competitionDisplayState 把库内赛事状态映射为客户端 6/16.f3。
// 官服抓包（2026-11-26 seq925、2026-11-28 r2/r3）：
//   - 创建/有人未准备：f3=1；
//   - 全员准备：f3=5（与 f3=1 的包仅差 1 字节）；
//   - 开赛：f3=2。
//
// 本地此前直接下发库内状态，始终停在 1，房主"开始比赛"按钮一直是灰的。
// f3=5 是由成员状态派生的显示态，不写库，也不影响 6/12 权限校验。
func competitionDisplayState(c *store.Competition) uint32 {
	if c == nil {
		return 0
	}
	switch c.State {
	case store.CompetitionRunning, store.CompetitionFinished, store.CompetitionAborted:
		return uint32(c.State)
	}
	if c.StartedTS > 0 {
		return uint32(store.CompetitionRunning)
	}
	if competitionAllReady(c) {
		return 5
	}
	return uint32(store.CompetitionRegistration)
}

// buildCompetitionObject 按官服实包形状构造赛事对象 idmlhhjaepi。
// 关键字段（逆向自官服 6/2 997B 实包）：
//   - f1  = 组织者 UID（不是赛事 id 的数值）—— 客户端据此判定"组织者"身份与按钮权限；
//   - f5  = 赛事形式枚举（官服典型 1）；
//   - f22 = 鱼种限制 bytes 数组（本地未存，留空=任意）；
//   - f23 = args(5) 参赛者数组，元素 obj3 khkhngaihbk{f0:uid, f1:team, f2:state}。
//
// 之前 f1 填随机 hex id 的数值、f23 填 null，导致面板"组织者空/参赛者0/按钮不可用"。
func buildCompetitionObject(c *store.Competition) *proto.Value {
	return buildCompetitionObjectWithState(c, competitionDisplayState(c))
}

// buildCompetitionObjectWithState 与 buildCompetitionObject 相同，但显式指定 f3，
// 用于复现官服全员准备后 f3=1 → f3=5 的双推送。
func buildCompetitionObjectWithState(c *store.Competition, displayState uint32) *proto.Value {
	started := uint64(0)
	if c.StartedTS > 0 {
		started = unixToFiletime100ns(c.StartedTS)
	}
	durationPreset := uint32(0)
	switch c.DurationSec {
	case 1800:
		durationPreset = 1
	case 3600:
		durationPreset = 2
	case 7200:
		durationPreset = 4
	}
	owner := uint32(c.Owner)
	if owner == 0 && len(c.Members) > 0 {
		owner = uint32(c.Members[0].UID)
	}
	memberRows := competitionMembersWithOwner(c)
	members := make([]*proto.Value, 0, len(memberRows))
	for _, m := range memberRows {
		members = append(members, wiregen.MustMakeObj("khkhngaihbk", map[int]*proto.Value{
			0: proto.U32(uint32(m.UID)),
			1: proto.U32(uint32(m.Team)),
			2: proto.U32(competitionMemberState(m)),
		}))
	}
	cond := competitionCondOf(c)
	// 四组规则限制：f15/f16 渔具种类、f17/f18 鱼竿、f19/f20 渔竿强力、
	// f29/f30 钓组（开关+值）。实包里 OPT/BYTE 均单字节，MustMakeObj 按
	// ClassOps 把 U32 值转成正确 op，0 表示未限制。
	// f10 门票：官服为 U64，0 时仍按 U64(0) 回显，与实包一致。
	entryFeeVal := proto.U64(uint64(cond.EntryFee))
	// f11 费种：0/null=银币，1=金币（官服 [事实]）。
	feeCurrency := uint32(0)
	if cond.FeeCurrency == 1 {
		feeCurrency = 1
	}
	// f25 佣金率：银币 0.15（15%），金币 0（无佣金）。
	commission := float32(0.15)
	if cond.FeeCurrency == 1 {
		commission = 0
	}
	// f26 区域码：金币赛用区域码（CN 等），全球赛 GL 不能金币报名；银币赛保持 GL。
	regionCode := "GL"
	if cond.FeeCurrency == 1 && cond.RegionCode != "" {
		regionCode = cond.RegionCode
	}
	// f24 奖池：银币=门票×人数×0.85，金币=门票×人数×1.0。
	// 与结果对象冠军 f2 同一个来源，避免赛事对象显示 0 而结果页给奖。
	prizePoolVal := proto.U64(uint64(competitionPrizePool(c)))
	// f22 限定鱼种：官服为 VAL=array(bytes...)，无限制时回 null。
	var fishKeysVal *proto.Value
	if len(cond.FishKeys) > 0 {
		fishKeysVal = proto.ArrayOf(cond.FishKeys)
	} else {
		fishKeysVal = proto.Null()
	}
	return wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0:  proto.StrVal(c.ID),
		1:  proto.U32(owner),
		2:  proto.StrVal(c.Name),
		3:  proto.U32(displayState),
		4:  proto.U64(started),
		5:  proto.U32(1),
		6:  proto.U32(durationPreset),
		7:  proto.U32(uint32(c.MaxMembers)),
		8:  proto.StrVal(c.MapKey),
		9:  proto.U32(0),
		10: entryFeeVal,
		11: proto.U32(feeCurrency),
		12: proto.U32(1),
		13: proto.U32(1),
		14: proto.U32(80),
		15: proto.U32(uint32(cond.GearOn)),
		16: proto.U32(uint32(cond.Gear)),
		17: proto.U32(uint32(cond.RodOn)),
		18: proto.U32(uint32(cond.Rod)),
		19: proto.U32(uint32(cond.RodPowerOn)),
		20: proto.U32(uint32(cond.RodPower)),
		21: proto.U32(uint32(competitionWinCond(c))),
		22: fishKeysVal,
		23: proto.Args(proto.S("5"), members...),
		24: prizePoolVal,
		25: proto.F32(commission),
		26: proto.StrVal(regionCode),
		27: proto.U32(0),
		28: proto.U32(0),
		29: proto.U32(uint32(cond.RigOn)),
		30: proto.U32(uint32(cond.Rig)),
	})
}

// competitionCond 是 CondJSON 的结构。win_cond=胜负判定、entry_fee=门票（官服
// 赛事对象 f10，银币）、fish_keys=限定鱼种 key 列表（官服 f22，bytes 数组）。
// 这三项都来自客户端 6/4 创建 / 6/5 编辑的赛事对象，必须原样回显，否则
// 客户端按 f10 显示门票、按 f22 显示限定鱼种时会读到本地的零值。
type competitionCond struct {
	WinCond     int64    `json:"win_cond"`
	EntryFee    int64    `json:"entry_fee,omitempty"`
	FeeCurrency int64    `json:"fee_currency,omitempty"` // 0/null=银币（受每日限额），1=金币（免限额、无佣金）
	RegionCode  string   `json:"region_code,omitempty"`  // 区域码（f26）：金币赛仅限区域赛（CN 等），全球赛 GL 不能金币报名
	FishKeys    []string `json:"fish_keys,omitempty"`
	PrizePool   int64    `json:"prize_pool,omitempty"` // 冠军奖励手工覆盖（协议单位）；为 0 时按门票×人数自动算

	// 四组规则限制，每组 OPT 开关 + BYTE 值。官服 6/16 实包字段位：
	//   f15/f16 渔具种类、f17/f18 鱼竿、f19/f20 渔竿强力、f29/f30 钓组。
	// 2026-11-30 logs/net_capture_20261130.jsonl 130 帧逐项编辑实包确认。
	GearOn     int64 `json:"gear_on,omitempty"`
	Gear       int64 `json:"gear,omitempty"`
	RodOn      int64 `json:"rod_on,omitempty"`
	Rod        int64 `json:"rod,omitempty"`
	RodPowerOn int64 `json:"rod_power_on,omitempty"`
	RodPower   int64 `json:"rod_power,omitempty"`
	RigOn      int64 `json:"rig_on,omitempty"`
	Rig        int64 `json:"rig,omitempty"`
}

func competitionCondOf(c *store.Competition) competitionCond {
	var cond competitionCond
	if c != nil && json.Unmarshal([]byte(c.CondJSON), &cond) != nil {
		return competitionCond{}
	}
	return cond
}

// competitionPrizePool 按官服口径算冠军奖金（协议单位，1 银币 = 100）：
// 银币赛：奖池 = 门票 × 参赛人数，抽 15% 佣金（f25=0.15）→ ×0.85。
//
//	2026-11-27 win5 实包互证：门票 f10=1500、4 人 → 6000，扣 900 → 5100。
//
// 金币赛：无佣金（f25=0），奖池 = 门票 × 参赛人数 × 1.0。
// CondJSON.prize_pool 非 0 时作为手工覆盖（例如特殊赛事的固定奖金）。
func competitionPrizePool(c *store.Competition) int64 {
	if c == nil {
		return 0
	}
	cond := competitionCondOf(c)
	if cond.PrizePool > 0 {
		return cond.PrizePool
	}
	if cond.EntryFee <= 0 || len(c.Members) == 0 {
		return 0
	}
	gross := cond.EntryFee * int64(len(c.Members))
	if cond.FeeCurrency == 1 {
		return gross // 金币无佣金
	}
	return gross * 85 / 100
}

func competitionWinCond(c *store.Competition) int64 {
	cond := competitionCondOf(c)
	if validCompetitionWinCond(cond.WinCond) {
		return cond.WinCond
	}
	return 2
}

func validCompetitionWinCond(v int64) bool { return v >= 1 && v <= 11 }

// competitionObjFishKeys 取赛事对象 f22 的 VAL=array(bytes...) 元素，
// 每个元素 Hex 是鱼种 key 的 ASCII hex（如 635f626c65616b = "c_bleak"）。
func competitionObjFishKeys(obj *proto.Value) []string {
	if obj == nil || len(obj.Fields) <= 22 {
		return nil
	}
	val := obj.Fields[22].Val
	if val == nil || val.Kind != proto.KindArray || len(val.Items) == 0 {
		return nil
	}
	keys := make([]string, 0, len(val.Items))
	for _, it := range val.Items {
		if it == nil || it.IsNull || it.Hex == "" {
			continue
		}
		keys = append(keys, it.Hex)
	}
	return keys
}

// competitionObjRestrictions 从请求对象读四组规则限制的 OPT 开关 + BYTE 值。
// 字段位来自官服 6/16 实包；OPT/BYTE 在 wire 上都是单字节，Num 直接可用。
func competitionObjRestrictions(obj *proto.Value, cond *competitionCond) {
	if obj == nil {
		return
	}
	cond.GearOn = competitionObjNum(obj, 15)
	cond.Gear = competitionObjNum(obj, 16)
	cond.RodOn = competitionObjNum(obj, 17)
	cond.Rod = competitionObjNum(obj, 18)
	cond.RodPowerOn = competitionObjNum(obj, 19)
	cond.RodPower = competitionObjNum(obj, 20)
	cond.RigOn = competitionObjNum(obj, 29)
	cond.Rig = competitionObjNum(obj, 30)
}

// encodeCompetitionCond 把条件字段编码成 CondJSON。win_cond 非法时归 2。
// 四组规则限制按实包原样写入（0=关闭/未选，已带 omitempty 兼容历史数据）。
func encodeCompetitionCond(cond competitionCond) string {
	if !validCompetitionWinCond(cond.WinCond) {
		cond.WinCond = 2
	}
	if cond.EntryFee < 0 {
		cond.EntryFee = 0
	}
	raw, _ := json.Marshal(cond)
	return string(raw)
}

func hCompetitionList(ctx *Ctx) ([]byte, bool) {
	empty := func() ([]byte, bool) {
		return encodeCompetitionValue(ctx, proto.Args(proto.S("3")))
	}
	db := competitionDB(ctx)
	if db == nil {
		return empty()
	}
	rows, err := db.ListCompetitions(ctx.Sess.Srv.dbCtx(), nil)
	if err != nil {
		ctx.Log.Error("6/1 竞赛列表查询失败", "err", err)
		return empty()
	}
	items := make([]*proto.Value, 0, len(rows))
	for _, c := range rows {
		items = append(items, buildCompetitionObject(c))
	}
	return encodeCompetitionValue(ctx, proto.Args(proto.S("3"), items...))
}

func hCompetitionLoad(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return competitionNull(ctx)
	}
	c, err := db.ActiveCompetitionForUser(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid)
	if err != nil {
		ctx.Log.Error("6/2 当前竞赛查询失败", "err", err)
		return competitionNull(ctx)
	}
	if c == nil {
		return competitionNull(ctx)
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

// competitionRequestObject 在 6/x 请求树里定位客户端下发的赛事对象 idmlhhjaepi。
// 官服 6/4 实包形状是 args(524)[obj1 idmlhhjaepi, str]，而非散装 str/int 列表。
func competitionRequestObject(v *proto.Value) *proto.Value {
	if v == nil {
		return nil
	}
	if v.Kind == proto.KindObj && v.Class == "idmlhhjaepi" {
		return v
	}
	for _, it := range v.Items {
		if got := competitionRequestObject(it); got != nil {
			return got
		}
	}
	for i := range v.Fields {
		if f := v.Fields[i].Val; f != nil {
			if got := competitionRequestObject(f); got != nil {
				return got
			}
		}
	}
	return nil
}

func competitionObjNum(obj *proto.Value, idx int) int64 {
	if obj == nil || idx >= len(obj.Fields) || obj.Fields[idx].Num == nil {
		return 0
	}
	return int64(*obj.Fields[idx].Num)
}

func competitionObjStr(obj *proto.Value, idx int) string {
	if obj == nil || idx >= len(obj.Fields) || obj.Fields[idx].Str == nil {
		return ""
	}
	return *obj.Fields[idx].Str
}

// competitionObjFeeCurrency 取赛事对象 f11 费种：0/null=银币，1=金币。
// OPT 字段解码后 Num 为 0/1 或 nil（null），异常一律当银币（0）。
func competitionObjFeeCurrency(obj *proto.Value) int64 {
	if obj == nil || len(obj.Fields) <= 11 {
		return 0
	}
	f := obj.Fields[11]
	if f.Num == nil {
		return 0
	}
	if *f.Num == 1 {
		return 1
	}
	return 0
}

// competitionCreateParams 从请求对象按官服字段位取参数：f2=名称 f7=人数上限
// f8=水域 f21=胜负判定。旧实现用 deepInts()[0] 当人数，实际取到的是 f1（组织者
// UID），导致测试服里 max_members=1000003 显示在面板"玩家最大数量"一栏。
func competitionCreateParams(ctx *Ctx, fallbackName string) (string, string, int64, int64) {
	if obj := competitionRequestObject(ctx.Tree); obj != nil {
		name := competitionObjStr(obj, 2)
		if name == "" {
			name = fallbackName
		}
		maxMembers := competitionObjNum(obj, 7)
		if maxMembers <= 0 || maxMembers > 1000 {
			maxMembers = 100
		}
		winCond := competitionObjNum(obj, 21)
		if !validCompetitionWinCond(winCond) {
			winCond = 2
		}
		return name, competitionObjStr(obj, 8), maxMembers, winCond
	}
	strs := deepStrings(ctx.Tree)
	ints := deepInts(ctx.Tree)
	name := fallbackName
	if len(strs) > 0 && strs[0] != "" {
		name = strs[0]
	}
	mapKey := ""
	if len(strs) > 1 {
		mapKey = strs[1]
	}
	var maxMembers int64
	if len(ints) > 0 && ints[0] >= 0 {
		maxMembers = ints[0]
	}
	if maxMembers <= 0 || maxMembers > 1000 {
		maxMembers = 100
	}
	winCond := int64(2)
	for _, v := range ints[1:] {
		if validCompetitionWinCond(v) {
			winCond = v
			break
		}
	}
	return name, mapKey, maxMembers, winCond
}

func newCompetitionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func createCompetition(ctx *Ctx, name, mapKey string, maxMembers, winCond int64) (*store.Competition, error) {
	db := competitionDB(ctx)
	if db == nil {
		return nil, errors.New("database unavailable")
	}
	id, err := newCompetitionID()
	if err != nil {
		return nil, err
	}
	// 6/4 创建对象里带门票 f10（U64 银币）、限定鱼种 f22（bytes 数组）与
	// 四组规则限制 f15~f20/f29~f30，和胜负判定一起存进 CondJSON 回显。
	cond := competitionCond{WinCond: winCond}
	if obj := competitionRequestObject(ctx.Tree); obj != nil {
		cond.EntryFee = competitionObjNum(obj, 10)
		cond.FeeCurrency = competitionObjFeeCurrency(obj)
		cond.RegionCode = competitionObjStr(obj, 26)
		cond.FishKeys = competitionObjFishKeys(obj)
		competitionObjRestrictions(obj, &cond)
	}
	condJSON := encodeCompetitionCond(cond)
	c := &store.Competition{
		ID: id, Name: name, State: store.CompetitionCreated, Owner: ctx.Sess.Userid,
		MapKey: mapKey, MaxMembers: maxMembers, CondJSON: condJSON,
		DurationSec: defaultCompetitionDurationSec,
	}
	if err := db.CreateCompetition(ctx.Sess.Srv.dbCtx(), c, true); err != nil {
		return nil, err
	}
	return db.GetCompetition(ctx.Sess.Srv.dbCtx(), id)
}

func hCompetitionCreate(ctx *Ctx) ([]byte, bool) {
	name, mapKey, maxMembers, winCond := competitionCreateParams(ctx, "新竞赛")
	c, err := createCompetition(ctx, name, mapKey, maxMembers, winCond)
	if err != nil {
		if errors.Is(err, store.ErrCompetitionInsufficientFunds) {
			ctx.Log.Warn("6/4 报名银币不足，竞赛未创建", "uid", ctx.Sess.Userid)
		} else {
			ctx.Log.Error("6/4 创建竞赛失败", "err", err)
		}
		return competitionNull(ctx)
	}
	// 官服实包：6/4 回包后连推 2 条 6/16（更新后的赛事对象），客户端据此刷新面板。
	ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, c, 2) })
	// 手册 §6.1：扣报名费后推 2/1 刷新余额，否则客户端显示滞后。
	if competitionCondOf(c).EntryFee > 0 {
		ctx.AfterResponse(func() { ctx.Sess.Push2_1() })
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionTestCreate(ctx *Ctx) ([]byte, bool) {
	c, err := createCompetition(ctx, "测试竞赛", "", 0, 2)
	if err != nil {
		ctx.Log.Error("6/13 创建测试竞赛失败", "err", err)
		return competitionNull(ctx)
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func firstCompetitionID(ctx *Ctx) string {
	strs := deepStrings(ctx.Tree)
	if len(strs) > 0 {
		return strs[0]
	}
	return ""
}

// currentCompetitionObject 返回当前用户所在的比赛对象。
// 官服 6/8(退出)/6/9(换队)/6/10(准备)/6/12(开始) 请求里根本不带比赛 ID
// （实测 6/8=空 args、6/10=单个 bool），必须按 uid 反查，否则操作静默失败。
// 返回对象而非 null，与官服 6/7/6/2 一致，避免客户端状态机收到 null 后卡死黑屏。
func currentCompetitionObject(ctx *Ctx, db *store.DB) (*store.Competition, error) {
	return db.ActiveCompetitionForUser(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid)
}

// competitionIDFromRequest 优先用请求显式携带的比赛 ID；官服多数操作命令不带，
// 此时回退到按 uid 反查当前所在比赛。
func competitionIDFromRequest(ctx *Ctx, db *store.DB) (string, error) {
	if id := firstCompetitionID(ctx); id != "" {
		return id, nil
	}
	c, err := currentCompetitionObject(ctx, db)
	if err != nil || c == nil {
		return "", err
	}
	return c.ID, nil
}

func hCompetitionJoin(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return competitionNull(ctx)
	}
	compID := firstCompetitionID(ctx)
	if compID == "" {
		c, err := db.ActiveCompetitionForUser(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid)
		if err != nil || c == nil {
			return competitionNull(ctx)
		}
		return encodeCompetitionValue(ctx, buildCompetitionObject(c))
	}
	ints := deepInts(ctx.Tree)
	var team int64
	if len(ints) > 0 && ints[len(ints)-1] >= 0 {
		team = ints[len(ints)-1]
	}
	ctxDB := ctx.Sess.Srv.dbCtx()
	c, joined, err := db.JoinCompetition(ctxDB, compID, ctx.Sess.Userid, team)
	if err != nil {
		if errors.Is(err, store.ErrCompetitionInsufficientFunds) {
			ctx.Log.Warn("6/7 报名银币不足，未加入竞赛", "comp", compID, "uid", ctx.Sess.Userid)
		} else {
			ctx.Log.Info("6/7 加入竞赛未成功", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
		}
		// 官服 6/7 无论首入还是重复加入，都回完整赛事对象。任何失败都尽量
		// 回退到当前赛事对象（尤其是"已在比赛中"这种幂等情形），绝不回 null ——
		// 客户端把 null 当成赛事消失，会卡死面板状态机导致按 N 无法返回 / ESC 黑屏。
		if fallback, ferr := db.GetCompetition(ctx.Sess.Srv.dbCtx(), compID); ferr == nil && fallback != nil {
			ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, fallback, 2) })
			return encodeCompetitionValue(ctx, buildCompetitionObject(fallback))
		}
		if fallback, ferr := currentCompetitionObject(ctx, db); ferr == nil && fallback != nil {
			ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, fallback, 2) })
			return encodeCompetitionValue(ctx, buildCompetitionObject(fallback))
		}
		return competitionNull(ctx)
	}
	// 官服 6/7 加入后同样连推 2 条 6/16（r3 seq856 call42/43）。
	ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, c, 2) })
	// 手册 §6.1：扣报名费后推 2/1 刷新余额。
	if competitionCondOf(c).EntryFee > 0 {
		ctx.AfterResponse(func() { ctx.Sess.Push2_1() })
	}
	// 生涯计数只在本轮真的新增报名行时累加：JoinCompetition 在「已报名」时
	// 返回 joined=false（幂等），重连重发不会把参赛次数刷高。
	// 不能改成「数 competition_member 行数」——退出竞赛、被踢、整场清理都会
	// DELETE 该行，那样数出来的是「当前在报名中的场次」，生涯计数会往回掉。
	if joined {
		marker := careerCompetitionJoinMarker(ctx.Sess.Userid, compID)
		if first, err := ctx.Sess.Srv.bumpCareerCounterOnce(
			ctxDB, ctx.Sess.Userid, careerCounterCompetitions, marker,
		); err != nil {
			ctx.Log.Warn("6/7 参赛生涯计数失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
		} else if first {
			ctx.Log.Info("6/7 参赛生涯计数 +1", "comp", compID, "uid", ctx.Sess.Userid)
		}
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionLeave(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db != nil {
		// 官服 6/8 请求是空 args，不带比赛 ID，必须按 uid 反查。
		compID, _ := competitionIDFromRequest(ctx, db)
		// 6/8 空请求：ActiveCompetitionForUser 只查报名/进行中，已结束赛事拿不到。
		// 确认成绩（手册 §7）必须能定位到刚结束的比赛，回退到 CompetitionForUser。
		if compID == "" {
			if c, err := db.CompetitionForUser(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid); err == nil && c != nil {
				compID = c.ID
			}
		}
		if compID != "" {
			before, _ := db.GetCompetition(ctx.Sess.Srv.dbCtx(), compID) // 退出前快照：最后一个成员退出会删行
			// 手册 §7：已结束/进行中的比赛，6/8 是"确认成绩"而非退出——
			// 只标记 competition_member.confirmed=1，绝不删成员行、不广播 6/16
			// （否则成绩单参与者缺失、玩家反复弹确认框）。
			if before != nil && (before.State == store.CompetitionFinished || before.State == store.CompetitionRunning) {
				if err := db.ConfirmCompetitionMember(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid); err != nil {
					ctx.Log.Info("6/8 确认成绩失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
				}
				return competitionNull(ctx) // 官服 6/8 响应为 null，无推送
			}
			after, err := db.LeaveCompetition(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid)
			if err != nil {
				ctx.Log.Info("6/8 退出竞赛未成功", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
			} else {
				// 报名阶段退出有退款，推 2/1 刷新余额（手册 §6.1/§6.4）。
				// 房主解散时给全体在线成员推（他们也被退款了）。
				if before != nil && competitionCondOf(before).EntryFee > 0 {
					refundUIDs := []int64{ctx.Sess.Userid}
					if before.Owner == ctx.Sess.Userid {
						refundUIDs = refundUIDs[:0]
						for _, m := range before.Members {
							refundUIDs = append(refundUIDs, m.UID)
						}
					}
					ctx.AfterResponse(func() {
						for _, uid := range refundUIDs {
							if sess := ctx.Sess.Srv.liveSessionByUID(uid); sess != nil && !sess.Closed() {
								sess.Push2_1()
							}
						}
					})
				}
				if after != nil {
					// 还有成员留在赛事里（典型：参与玩家退出、主人仍在）。
					// 官服参与玩家实包 6/8 回 null 后没有 6/17 推送——6/17 会让
					// 主人客户端把整场赛事移除、连带退出。这里改推 6/16 更新对象，
					// 让剩余成员重绘参赛者列表，赛事本身保持存在。
					ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, after, 1) })
				} else if before != nil {
					// 最后一个成员离开、赛事行已删除：此时才推 6/17 空 args 通知移除。
					ctx.AfterResponse(func() { pushCompetitionRemoved(ctx, before) })
				}
			}
		}
	}
	return competitionNull(ctx) // 官服 6/8 响应为 null
}

// hCompetitionMessage 处理比赛聊天 6/11：请求 args(524)[str=文本]，
// 官服无 S2C 响应，改为向赛事全体在线成员推 6/15（obj401 消息对象）。
// 官服参与玩家实包：6/11 后紧接 6/15 push，
// obj401 lfbdbaffeai{f0=BYTE 0, f1=文本, f2=发送者uid, f3=FILETIME, f4=null}。
func hCompetitionMessage(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil || ctx.Tree == nil || len(ctx.Tree.Items) == 0 {
		return competitionNull(ctx)
	}
	text := ctx.Tree.Items[0].StrOr()
	if text == "" {
		return competitionNull(ctx)
	}
	// 6/11 的第一个参数是聊天文本，不是赛事 ID——不能走从字符串取 ID 的
	// competitionIDFromRequest（会把消息文本误当赛事 ID），必须按 uid 反查。
	c, err := currentCompetitionObject(ctx, db)
	if err != nil || c == nil {
		return competitionNull(ctx)
	}
	uid := uint32(ctx.Sess.Userid)
	msg := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(0), // 消息类型：0 = 玩家发言
		1: proto.StrVal(text),
		2: proto.U32(uid),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Null(),
	})
	// 官服 6/11 的尾字节是 0x01（fire-and-forget，无 S2C 响应）：
	// dispatch 对 ExpectResponse=false 的命令直接返回且不执行 AfterResponse
	// 回调。此前把 6/15 挂在 AfterResponse 上，回调永远不触发 —— 这就是
	// "比赛聊天发不出去、别人只看到加入提示"的根因。这里必须直接推。
	pushCompetitionMembers(ctx, c, 6, 15, proto.Args524(msg))
	return nil, true
}

// pushCompetitionCatch 在比赛渔获结算后向全体在线成员推 6/15 比赛事件（f0=3 上鱼）。
// 官服实包（official_score seq1464/1494）：
//
//	args(524)[obj401 lfbdbaffeai{f0:BYTE 3, f1:U16STR空, f2:U32 uid,
//	          f3:U64 FILETIME, f4:VAL=args(135)[
//	            obj400{f0:BYTE 1, f1:VAL str=鱼key},
//	            obj400{f0:BYTE 2, f1:VAL u32=重量g}]}]
//
// 该事件只有本人在比赛中时才发；无比赛则静默。f1 文本留空（区别于 f0=0 聊天）。
func pushCompetitionCatch(ctx *Ctx, uid int64, fishKey string, weightG int64) {
	db := competitionDB(ctx)
	if db == nil || ctx.Sess == nil {
		return
	}
	c, err := db.ActiveCompetitionForUser(ctx.Sess.Srv.dbCtx(), uid)
	if err != nil || c == nil || c.State != store.CompetitionRunning {
		return
	}
	f0 := wiregen.MustMakeObj("plbmkhnmeim", map[int]*proto.Value{
		0: proto.U32(1),
		1: proto.StrVal(fishKey),
	})
	f1 := wiregen.MustMakeObj("plbmkhnmeim", map[int]*proto.Value{
		0: proto.U32(2),
		1: proto.U32(uint32(weightG)),
	})
	msg := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(3), // 事件类型：3 = 比赛上鱼
		1: proto.StrVal(""),
		2: proto.U32(uint32(uid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Args(proto.S("135"), f0, f1),
	})
	ctx.AfterResponse(func() {
		pushCompetitionMembers(ctx, c, 6, 15, proto.Args524(msg))
	})
}

func hCompetitionReady(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db != nil {
		// 官服 6/10 请求只带一个 bool，不带比赛 ID。参与玩家实包连发 3 次
		// bool=false，每次 6/16 推送里该成员 f2 都从 1 变成 2（已准备），
		// 可见 bool 并不表示"是否准备"，客户端只是用它触发"确认准备"。
		// 参考后端同样无条件 set ready=true，忽略该参数。
		if compID, err := competitionIDFromRequest(ctx, db); err == nil && compID != "" {
			if c, changed, err := db.SetCompetitionReady(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid, true); err != nil {
				ctx.Log.Info("6/10 设置准备失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
			} else if c != nil {
				if changed && competitionAllReady(c) {
					pushCompetitionReadyAfter(ctx, c)
				} else {
					pushCompetitionUpdateAfter(ctx, c, 1)
				}
			}
		}
	}
	return competitionNull(ctx)
}

func hCompetitionChangeTeam(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db != nil {
		if compID, err := competitionIDFromRequest(ctx, db); err == nil && compID != "" {
			ints := deepInts(ctx.Tree)
			var team int64
			if len(ints) > 0 {
				team = ints[len(ints)-1]
			}
			if c, _, err := db.SetCompetitionTeam(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid, team); err != nil {
				ctx.Log.Info("6/9 换队失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
			} else if c != nil {
				ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, c, 1) })
			}
		}
	}
	return competitionNull(ctx)
}

func hCompetitionStart(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db != nil {
		if compID, err := competitionIDFromRequest(ctx, db); err == nil && compID != "" {
			if c, err := db.StartCompetition(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid); err != nil {
				ctx.Log.Info("6/12 开始竞赛失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
			} else if c != nil {
				pushCompetitionUpdateAfter(ctx, c, 1)
			}
		}
	}
	return competitionNull(ctx)
}

func hCompetitionKick(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return competitionNull(ctx)
	}
	compID := firstCompetitionID(ctx)
	ints := deepInts(ctx.Tree)
	if compID == "" || len(ints) == 0 {
		return competitionNull(ctx)
	}
	target := ints[0]
	c, err := db.KickCompetitionMember(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid, target)
	if err != nil {
		ctx.Log.Info("6/6 踢人失败", "comp", compID, "actor", ctx.Sess.Userid, "target", target, "err", err)
		return competitionNull(ctx)
	}
	ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, c, 1) })
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionChange(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return competitionNull(ctx)
	}
	var compID string
	patch := store.CompetitionPatch{}
	// 编辑请求对象完整下发赛事对象（含 f10 门票 / f22 鱼种 / f21 胜负）。
	// 官服 6/5 实包带整份 obj，未带的字段（如 f22=null）表示清空限制，
	// 因此这里按对象全量重算 CondJSON，而不是只覆盖 win_cond。
	var newWinCond int64 = -1
	var newEntryFee int64
	var newFeeCurrency int64
	var newRegionCode string
	var newFishKeys []string
	var newRestrictions competitionCond
	condFromObject := false

	// 编辑请求若与 6/4 同形（args[obj1 idmlhhjaepi]），按官服字段位取：
	// f0=赛事 ID、f2=名称、f7=人数上限、f8=水域、f10=门票、f21=胜负、f22=鱼种、f6=时长。
	// 旧实现把 deepStrings()[0] 当 ID，实际取到对象里的其它字符串 → 编辑静默失败。
	if obj := competitionRequestObject(ctx.Tree); obj != nil {
		compID = competitionObjStr(obj, 0)
		if compID == "" {
			// 编辑请求的对象 f0 常为空；编辑的必然是自己所在赛事，直接按 uid 反查，
			// 不能走 deepStrings（会取到赛事名称/水域等无关字符串）。
			if c, err := currentCompetitionObject(ctx, db); err == nil && c != nil {
				compID = c.ID
			}
		}
		if name := competitionObjStr(obj, 2); name != "" {
			patch.Name = &name
		}
		if mapKey := competitionObjStr(obj, 8); mapKey != "" {
			patch.MapKey = &mapKey
		}
		if n := competitionObjNum(obj, 7); n > 0 && n <= 1000 {
			patch.MaxMembers = &n
		}
		if w := competitionObjNum(obj, 21); validCompetitionWinCond(w) {
			newWinCond = w
		}
		newEntryFee = competitionObjNum(obj, 10)
		newFeeCurrency = competitionObjFeeCurrency(obj)
		newRegionCode = competitionObjStr(obj, 26)
		newFishKeys = competitionObjFishKeys(obj)
		competitionObjRestrictions(obj, &newRestrictions)
		condFromObject = true
		if d := competitionObjNum(obj, 6); d > 0 {
			var sec int64
			switch d {
			case 1:
				sec = 1800
			case 2:
				sec = 3600
			case 4:
				sec = 7200
			}
			if sec > 0 {
				patch.DurationSec = &sec
			}
		}
	} else {
		strs := deepStrings(ctx.Tree)
		if len(strs) == 0 {
			return competitionNull(ctx)
		}
		compID = strs[0]
		if len(strs) > 1 {
			name := strs[1]
			patch.Name = &name
		}
		if len(strs) > 2 {
			mapKey := strs[2]
			patch.MapKey = &mapKey
		}
		ints := deepInts(ctx.Tree)
		if len(ints) > 0 && ints[0] >= 0 {
			maxMembers := ints[0]
			patch.MaxMembers = &maxMembers
		}
		for _, v := range ints[1:] {
			if validCompetitionWinCond(v) {
				newWinCond = v
				break
			}
		}
	}
	if compID == "" {
		return competitionNull(ctx)
	}
	if condFromObject {
		// 对象形编辑：以对象里的值全量重建条件（win_cond 未给则沿用旧值）。
		base := competitionCond{WinCond: 2}
		if old, err := db.GetCompetition(ctx.Sess.Srv.dbCtx(), compID); err == nil && old != nil {
			base = competitionCondOf(old)
		}
		if newWinCond >= 0 {
			base.WinCond = newWinCond
		}
		base.EntryFee = newEntryFee
		base.FeeCurrency = newFeeCurrency
		base.RegionCode = newRegionCode
		base.FishKeys = newFishKeys
		base.GearOn, base.Gear = newRestrictions.GearOn, newRestrictions.Gear
		base.RodOn, base.Rod = newRestrictions.RodOn, newRestrictions.Rod
		base.RodPowerOn, base.RodPower = newRestrictions.RodPowerOn, newRestrictions.RodPower
		base.RigOn, base.Rig = newRestrictions.RigOn, newRestrictions.Rig
		condJSON := encodeCompetitionCond(base)
		patch.CondJSON = &condJSON
	} else if newWinCond >= 0 {
		// 平铺形编辑：只更新 win_cond，其余条件保留旧值（含四组限制）。
		base := competitionCond{WinCond: newWinCond}
		if old, err := db.GetCompetition(ctx.Sess.Srv.dbCtx(), compID); err == nil && old != nil {
			base = competitionCondOf(old)
			base.WinCond = newWinCond
		}
		condJSON := encodeCompetitionCond(base)
		patch.CondJSON = &condJSON
	}
	c, err := db.UpdateCompetition(ctx.Sess.Srv.dbCtx(), compID, ctx.Sess.Userid, patch)
	if err != nil {
		ctx.Log.Info("6/5 修改竞赛失败", "comp", compID, "uid", ctx.Sess.Userid, "err", err)
		return competitionNull(ctx)
	}
	// 官服实包：6/5 编辑回包后同样连推 2 条 6/16。这就是"编辑参数生效"的刷新信号。
	ctx.AfterResponse(func() { pushCompetitionUpdate(ctx, c, 2) })
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionTestJoin(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return competitionNull(ctx)
	}
	c, err := db.ActiveCompetitionForUser(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid)
	if err != nil || c == nil {
		return competitionNull(ctx)
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

type competitionCatch struct {
	FishKey string
	WeightG int64
	Grade   int64
	TS      float64
	Loc     string // 钓点 mapKey，官服结果对象 f0 鱼详情的 f6
}

type competitionStanding struct {
	UID        int64
	Team       int64
	Score      int64
	BestWeight int64
	BestGrade  int64
	// KeyFish 是决定本场名次的那尾鱼，仅单尾类 cond（MM1/MM/LM1/LM）填写。
	// 官服 6/18 结果对象 fnjglfejkeg.f0 装的是它，f1 恒 0；聚合类不用它。
	KeyFish *competitionCatch
}

// competitionScore 按获胜条件算一名玩家的本场分数。
// fishKeys 来自赛事 f22（选定鱼种 key 列表），仅衍生条件 MM1/TM1（cond=1/7）使用：
// 只统计这些鱼种的渔获。历史赛事 CondJSON 没存 fishKeys 时退化为全部渔获，
// 避免老数据被算成 0 分；官服实包的衍生条件都带至少一个选定鱼种。
func competitionScore(cond int64, fishKeys []string, catches []competitionCatch) int64 {
	if len(catches) == 0 {
		return 0
	}
	// selected 返回"选定鱼种"的渔获子集，cond=1(MM1)/cond=7(TM1) 专用。
	selected := func() []competitionCatch {
		if len(fishKeys) == 0 {
			return catches
		}
		allowed := make(map[string]bool, len(fishKeys))
		for _, k := range fishKeys {
			allowed[k] = true
		}
		out := make([]competitionCatch, 0, len(catches))
		for _, c := range catches {
			if allowed[c.FishKey] {
				out = append(out, c)
			}
		}
		return out
	}
	type group struct {
		key   string
		total int64
		count int64
		min   int64
	}
	groupsByKey := make(map[string]*group)
	minAny := catches[0].WeightG
	var maxWeight int64
	for _, c := range catches {
		if c.WeightG > maxWeight {
			maxWeight = c.WeightG
		}
		if c.WeightG < minAny {
			minAny = c.WeightG
		}
		g := groupsByKey[c.FishKey]
		if g == nil {
			g = &group{key: c.FishKey, min: c.WeightG}
			groupsByKey[c.FishKey] = g
		}
		g.total += c.WeightG
		g.count++
		if c.WeightG < g.min {
			g.min = c.WeightG
		}
	}
	groups := make([]*group, 0, len(groupsByKey))
	for _, g := range groupsByKey {
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].total != groups[j].total {
			return groups[i].total > groups[j].total
		}
		return groups[i].key < groups[j].key
	})
	sumTop := func(n int) int64 {
		var total int64
		for i := 0; i < len(groups) && i < n; i++ {
			total += groups[i].total
		}
		return total
	}
	// cond 语义以用户 2026-11-27 定版为准：6 基础 + 4 衍生 = 10 种。
	// 归属定版：1=MM1(特定鱼种最大重量) 2=MM 3=MM3 4=MC1 5=MC 6=MTC
	//           7=TM1(特定鱼种总重) 8=TM 10=LM1 11=LM；cond=9 客户端不存在。
	// 计分口径定版（用户 2026-11-27）：
	//   TM(8)=全部渔获总重，不分鱼种；MM(2)=全场最重一尾；
	//   TM1(7)=仅选定鱼种的总重；MM1(1)=仅选定鱼种里最重的一尾。
	//   cond=7 已由 win8 全程场实包证实（限定鱼种 bream 全部渔获总重，7/8 人零误差）。
	//   cond=1 算法按用户定版实现（选定鱼种最大单尾），尚无有分数实包直接对拍；
	//   cond=3/4/5/6/10/11 仍是推断，见 checklist 待抓包清单，不当官服口径。
	switch cond {
	case 1:
		// MM1：只在选定鱼种里取最重的一尾（不是鱼种总重）。
		var best int64
		for _, c := range selected() {
			if c.WeightG > best {
				best = c.WeightG
			}
		}
		return best
	case 7:
		// TM1：只累加选定鱼种的渔获重量。
		var total int64
		for _, c := range selected() {
			total += c.WeightG
		}
		return total
	case 2:
		return maxWeight
	case 3:
		return sumTop(3)
	case 4:
		var best int64
		for _, g := range groups {
			if g.count > best {
				best = g.count
			}
		}
		return best
	case 5:
		return int64(len(catches))
	case 6:
		return int64(len(groups))
	case 8:
		var total int64
		for _, c := range catches {
			total += c.WeightG
		}
		return total
	case 9:
		// 客户端不存在此条件（用户定版 + 全量抓包 0 命中，见 checklist）。
		// 保留分支仅为兼容历史数据，官服不会产生 cond=9 的比赛。
		return sumTop(2)
	case 10:
		var dominant *group
		for _, g := range groups {
			if dominant == nil || g.count > dominant.count ||
				(g.count == dominant.count && g.key < dominant.key) {
				dominant = g
			}
		}
		if dominant != nil {
			return dominant.min
		}
	case 11:
		return minAny
	}
	return maxWeight
}

// competitionSingleFishCond 是"单尾类"胜负条件：名次由某一尾具体的鱼决定，
// 官服 6/18 结果对象 fnjglfejkeg.f0 装那尾鱼的详情、f1 恒 0（LM1 实包证实）。
// 其余聚合类 cond 的 f0=null、f1=聚合分数（win8/TM1 实包证实）。
func competitionSingleFishCond(cond int64) bool {
	return cond == 1 || cond == 2 || cond == 10 || cond == 11
}

// competitionKeyFish 挑出决定本场名次的那尾鱼，口径与 competitionScore 严格一致：
//
//	MM1(1) = 选定鱼种里最重的一尾
//	MM(2)  = 全场最重的一尾
//	LM1(10)= 尾数最多鱼种里最轻的一尾
//	LM(11) = 全场最轻的一尾
//
// 无 fishKeys 时 MM1 退化为全场最重（同 competitionScore）。聚合类返回 nil。
func competitionKeyFish(cond int64, fishKeys []string, catches []competitionCatch) *competitionCatch {
	if len(catches) == 0 || !competitionSingleFishCond(cond) {
		return nil
	}
	allowed := func(key string) bool {
		if len(fishKeys) == 0 {
			return true
		}
		for _, k := range fishKeys {
			if k == key {
				return true
			}
		}
		return false
	}
	var best *competitionCatch
	switch cond {
	case 1, 2:
		for i := range catches {
			if cond == 1 && !allowed(catches[i].FishKey) {
				continue
			}
			if best == nil || catches[i].WeightG > best.WeightG {
				best = &catches[i]
			}
		}
	case 10:
		type grp struct {
			key      string
			count    int64
			lightest *competitionCatch
		}
		groups := make(map[string]*grp)
		for i := range catches {
			g := groups[catches[i].FishKey]
			if g == nil {
				g = &grp{key: catches[i].FishKey}
				groups[catches[i].FishKey] = g
			}
			g.count++
			if g.lightest == nil || catches[i].WeightG < g.lightest.WeightG {
				g.lightest = &catches[i]
			}
		}
		var dom *grp
		for _, g := range groups {
			if dom == nil || g.count > dom.count || (g.count == dom.count && g.key < dom.key) {
				dom = g
			}
		}
		if dom != nil {
			best = dom.lightest
		}
	case 11:
		for i := range catches {
			if best == nil || catches[i].WeightG < best.WeightG {
				best = &catches[i]
			}
		}
	}
	return best
}

func rankCompetition(cond int64, standings []competitionStanding) {
	ascending := cond == 10 || cond == 11
	sort.SliceStable(standings, func(i, j int) bool {
		a, b := standings[i], standings[j]
		if a.Score == 0 && b.Score != 0 {
			return false
		}
		if b.Score == 0 && a.Score != 0 {
			return true
		}
		if a.Score != b.Score {
			if ascending {
				return a.Score < b.Score
			}
			return a.Score > b.Score
		}
		return a.UID < b.UID
	})
}

// catchMatchesFilter 按比赛创建/编辑时设定的条件严格过滤渔获（手册 §4.2）。
// 真官服结算只统计"同时满足全部条件"的渔获；每一项开关关闭/值 0 表示不限。
// 注意：cond.fish_keys 限定鱼种对所有获胜条件生效（不只 cond=1/7），
// 地图用 Competition.MapKey 与渔获 loc_level 精确匹配。
func catchMatchesFilter(r *store.CatchRecord, cond competitionCond, mapKey string, fishAllowed map[string]bool) bool {
	if len(fishAllowed) > 0 && !fishAllowed[r.FishKey] {
		return false
	}
	// 地图精确匹配；渔获 loc_level 为空（0=未知，老数据/测试服渔获）时不排除。
	if mapKey != "" && r.LocLevel != "" && r.LocLevel != mapKey {
		return false
	}
	if cond.GearOn != 0 && cond.Gear != 0 && r.TackleCat != cond.Gear {
		return false
	}
	if cond.RodOn != 0 && cond.Rod != 0 && r.RodType != cond.Rod {
		return false
	}
	if cond.RodPowerOn != 0 && cond.RodPower != 0 && r.RodPower != cond.RodPower {
		return false
	}
	if cond.RigOn != 0 && cond.Rig != 0 && r.RigType != cond.Rig {
		return false
	}
	return true
}

func (s *Server) buildCompetitionStandings(ctx context.Context, c *store.Competition) ([]competitionStanding, error) {
	cond := competitionWinCond(c)
	matchCond := competitionCondOf(c)
	fishKeys := matchCond.FishKeys
	fishAllowed := make(map[string]bool, len(fishKeys))
	for _, k := range fishKeys {
		fishAllowed[k] = true
	}
	since := c.StartedTS
	if since <= 0 {
		since = c.CreatedTS
	}
	until := c.FinishedTS
	if until <= 0 {
		until = float64(time.Now().UnixNano()) / 1e9
	}
	out := make([]competitionStanding, 0, len(c.Members))
	for _, member := range c.Members {
		rows, err := s.DB.PlayerCatchRecords(ctx, member.UID)
		if err != nil {
			return nil, err
		}
		catches := make([]competitionCatch, 0)
		st := competitionStanding{UID: member.UID, Team: member.Team, BestGrade: 1}
		for _, r := range rows {
			if r.TS < since || r.TS > until {
				continue
			}
			if !catchMatchesFilter(&r, matchCond, c.MapKey, fishAllowed) {
				continue
			}
			catches = append(catches, competitionCatch{
				FishKey: r.FishKey, WeightG: r.WeightG, Grade: r.Grade, TS: r.TS, Loc: r.Loc,
			})
			if r.WeightG > st.BestWeight {
				st.BestWeight = r.WeightG
				st.BestGrade = r.Grade
			}
		}
		st.Score = competitionScore(cond, fishKeys, catches)
		st.KeyFish = competitionKeyFish(cond, fishKeys, catches)
		out = append(out, st)
	}
	rankCompetition(cond, out)
	return out, nil
}

// buildCompetitionResultsObject 按官服 6/3 响应 / 6/18 广播实包形状构造结果对象
// kabpkpdlcbc。逐字段依据：2026-11-26 平局包 + 2026-11-27 有分数包
// (logs/net_capture_competition_win5_20261127.jsonl seq5661，用户口述 UID3506384=第二名互证)：
//
//	外层 kabpkpdlcbc{I0:VAL=args(8)[dfilcinmdha...], I1:BYTE=0, I2:VAL=null, I3:VAL=null}
//	条目 dfilcinmdha{I0:U32=名次, I1:OPT=奖励标志, I2:U64=奖励数额, I3:OPT=0,
//	                I4:VAL=fnjglfejkeg{null,U32}, I5:U32=uid, I6:BYTE=队伍, I7:BYTE=2}
//
// 2026-11-27 有分数实包四条（f0/f1/f2/f4.f1/uid）：
//
//	1/1/5100/50012  · 2/0/0/42773  · 3/0/0/37005  · 4/0/0/31332
//
// 由此定案：
//   - f0 = 名次（1..N），不是分数。用户 UID3506384 实为 f0=2 第二名，口述证实。
//     11-26 平局包全 0 分、f0 也为 0 —— 0 分无名次，平局按实包全填 0。
//   - f1(OPT) + f2(U64) = 奖励：仅第一名 f1=1/f2=奖金额，其余 0。
//     奖金额由 competitionPrizePool 算（门票×人数扣 15% 手续费），与赛事对象 f24
//     同源；实包 5100 = 1500门票×4人×85%。
//   - f4.f1 = 本场分数（2026-11-27 win8 全程场实包证实，8 人中 7 人与限定鱼种渔获
//     总重零误差吻合）。此前填 0 是因 win5 只抓到比赛后段、渔获不全导致的误判。
//   - f6 = 队伍号（不是「自己」标记；11-26 把 f6=1 当自己是误读），f7 恒 2。
//
// buildKeyFishObject 按官服 LM1 6/18 实包构造 pdoehjijlah（obj7）关键鱼详情：
// f0=鱼种 key、f1=玩家 UID、f2=重量 g、f3=尺寸档、f4=线重、f5=0、
// f6=钓点 mapKey、f7=OPT 0、f8~f10=钓组/竿/线组类别。
// 本地渔获记录没有线重与装备类别，f4/f8/f9/f10 用官服样本默认值；
// f3 尺寸档按重量简单分档（与 fish_ecology 的量级一致），保证字段非空。
func buildKeyFishObject(fish *competitionCatch, uid int64) *proto.Value {
	grade := uint32(1)
	switch {
	case fish.WeightG >= 5000:
		grade = 4
	case fish.WeightG >= 1000:
		grade = 3
	case fish.WeightG >= 100:
		grade = 2
	}
	return wiregen.MustMakeObj("pdoehjijlah", map[int]*proto.Value{
		0:  proto.StrVal(fish.FishKey),
		1:  proto.U32(uint32(uid)),
		2:  proto.U32(uint32(fish.WeightG)),
		3:  proto.U32(grade),
		4:  proto.U32(1012202996), // 线重：官服样本默认，本地无来源
		5:  proto.U32(0),
		6:  proto.StrVal(fish.Loc),
		7:  proto.U32(0),
		8:  proto.U32(3),  // 钓组类别 Bottom：官服样本默认
		9:  proto.U32(10), // 竿类 Feeder：官服样本默认
		10: proto.U32(12), // 线组类别：官服样本默认
	})
}

func buildCompetitionResultsObject(cond int64, state int64, standings []competitionStanding, selfUID int64, prizePool int64) *proto.Value {
	entries := make([]*proto.Value, 0, len(standings))
	// 平局包所有人为 0 分，官服 f0 全填 0（无名次）；有分数才按排序给名次。
	anyScored := false
	for _, st := range standings {
		if st.Score > 0 {
			anyScored = true
			break
		}
	}
	for i, st := range standings {
		rank := 0
		if anyScored && st.Score > 0 {
			rank = i + 1
		}
		rewardFlag := uint32(0)
		var rewardAmount uint64
		if rank == 1 {
			rewardFlag = 1
			if prizePool > 0 {
				rewardAmount = uint64(prizePool)
			}
		}
		// fnjglfejkeg 分两种形状（官服实包对拍）：
		//   聚合类 cond（win8/cond=7）：f0=null，f1=本场聚合分数 st.Score。
		//   单尾类 cond（LM1/cond=10）：f0=args(9)[pdoehjijlah 关键鱼详情]，
		//     f1=0 —— 客户端分数栏读 f0 里那条鱼的重量（20g），不读 f1。
		// 鱼详情缺的装备字段（线重/钓组类别/竿类/钓组）无本地数据源，
		// 按 LM1 官服样本默认值填；鱼种/uid/重量/尺寸档/钓点用真实值。
		var rewardFields map[int]*proto.Value
		if competitionSingleFishCond(cond) && st.KeyFish != nil {
			rewardFields = map[int]*proto.Value{
				0: proto.Args(proto.S("9"), buildKeyFishObject(st.KeyFish, st.UID)),
				1: proto.U32(0),
			}
		} else {
			rewardFields = map[int]*proto.Value{
				0: proto.Null(),
				1: proto.U32(uint32(st.Score)),
			}
		}
		reward := wiregen.MustMakeObj("fnjglfejkeg", rewardFields)
		entries = append(entries, wiregen.MustMakeObj("dfilcinmdha", map[int]*proto.Value{
			0: proto.U32(uint32(rank)),
			1: proto.U32(rewardFlag),
			2: proto.U64(rewardAmount),
			3: proto.U32(0),
			4: reward,
			5: proto.U32(uint32(st.UID)),
			6: proto.U32(uint32(st.Team)),
			7: proto.U32(2),
		}))
	}
	return wiregen.MustMakeObj("kabpkpdlcbc", map[int]*proto.Value{
		0: proto.Args(proto.S("8"), entries...),
		1: proto.U32(0),
		2: proto.Null(),
		3: proto.Null(),
	})
}

// saveCompetitionStandings 把名次表写入 competition_result（DB 层 rank 恒存 1..N；
// wire 结果对象 f0 在有分数时同为 1..N 名次、平局 0 分全填 0，见
// buildCompetitionResultsObject；Score 仅用于排序与 DB 存储，不下发到 f0）。
func saveCompetitionStandings(s *Server, ctx context.Context, c *store.Competition, standings []competitionStanding) {
	if c == nil || len(standings) == 0 {
		return
	}
	now := float64(time.Now().UnixNano()) / 1e9
	rows := make([]store.CompetitionResult, 0, len(standings))
	for i, st := range standings {
		rows = append(rows, store.CompetitionResult{
			CompID: c.ID, UID: st.UID, Rank: int64(i + 1), Score: st.Score,
			WeightG: st.BestWeight, Grade: st.BestGrade, UpdatedTS: now,
		})
	}
	// PR711：标记、结果行与冠军计数原子提交；结果写失败时标记一起回滚，
	// 后续 6/3 重试可补齐且冠军只计一次。标记/计数表不可用时降级为只存结果，
	// 不为了统计卡永久丢成绩。
	if _, err := s.DB.SaveCompetitionResultsOnce(ctx, c.ID, rows,
		careerCounterResultsDonePrefix+c.ID, careerCounterWins); err != nil {
		if s.log != nil {
			s.log.Warn("竞赛原子结算失败，降级保存结果", "comp", c.ID, "err", err)
		}
		if saveErr := s.DB.SaveCompetitionResults(ctx, c.ID, rows); saveErr != nil && s.log != nil {
			s.log.Error("竞赛结果降级落库失败", "comp", c.ID, "err", saveErr)
		}
	}
}

// finishCompetitionAndPush 检查进行中的比赛是否已到期；状态由 Running 翻转到
// Finished 时落库成绩，并向全体在线成员推 6/18：args(524)[赛事对象, 结果对象]。
// 官服实包（official_match seq905）证明 6/18 是服务端在比赛结束时主动推的，
// 早于客户端用 6/3 拉取同一份结果；本地无比赛定时器，故在 6/3 查询与 14/4
// 钓鱼结算两个自然时点检查，FinishCompetitionIfDue 保证只翻转一次、不重复推。
// awardCompetitionPrizeIfNeeded 结算后把奖金发给积分第一（standings[0]）。
// 平局全 0 分不发（官服无名次）；KV comp_prize_awarded_<compID> 保证整场只发一次。
// 费种决定加 silver 还是 gold，与报名扣费币种一致；发奖后给冠军在线会话推 2/1 刷余额。
func (s *Server) awardCompetitionPrizeIfNeeded(ctx *Ctx, c *store.Competition, standings []competitionStanding) {
	if c == nil || len(standings) == 0 || standings[0].Score <= 0 {
		return
	}
	prize := competitionPrizePool(c)
	if prize <= 0 {
		return
	}
	cond := competitionCondOf(c)
	winner := standings[0].UID
	awarded, err := s.DB.AwardCompetitionPrize(s.dbCtx(), c.ID, winner, prize, cond.FeeCurrency == 1)
	if err != nil {
		s.log.Warn("比赛发奖失败", "comp", c.ID, "uid", winner, "err", err)
		return
	}
	if !awarded {
		return // 已发过，幂等
	}
	if ctx != nil {
		if sess := s.liveSessionByUID(winner); sess != nil && !sess.Closed() {
			sess.Push2_1()
		}
	}
}

func (s *Server) finishCompetitionAndPush(ctx *Ctx, c *store.Competition) (*store.Competition, bool) {
	if c == nil || c.State != store.CompetitionRunning {
		return c, false
	}
	ctxDB := s.dbCtx()
	now := float64(time.Now().UnixNano()) / 1e9
	finished, changed, err := s.DB.FinishCompetitionIfDue(ctxDB, c.ID, now)
	if err != nil || !changed {
		if err != nil {
			s.log.Warn("6/18 竞赛到期结算失败", "comp", c.ID, "err", err)
		}
		return c, false
	}
	standings, err := s.buildCompetitionStandings(ctxDB, finished)
	if err != nil {
		s.log.Warn("6/18 竞赛计分失败", "comp", finished.ID, "err", err)
		standings = nil
	}
	saveCompetitionStandings(s, ctxDB, finished, standings)
	// 结算发奖给冠军（KV 防重复；平局全 0 分不发）。
	s.awardCompetitionPrizeIfNeeded(ctx, finished, standings)
	resultObj := buildCompetitionResultsObject(competitionWinCond(finished), finished.State, standings, 0, competitionPrizePool(finished))
	final := finished
	ctx.AfterResponse(func() {
		pushCompetitionMembers(ctx, final, 6, 18, proto.Args524(buildCompetitionObject(final), resultObj))
	})
	return finished, true
}

func hCompetitionResults(ctx *Ctx) ([]byte, bool) {
	db := competitionDB(ctx)
	if db == nil {
		return encodeCompetitionValue(ctx, buildCompetitionResultsObject(0, 0, nil, ctx.Sess.Userid, 0))
	}
	ctxDB := ctx.Sess.Srv.dbCtx()
	c, err := db.CompetitionForUser(ctxDB, ctx.Sess.Userid)
	if err != nil || c == nil {
		if err != nil {
			ctx.Log.Error("6/3 当前竞赛查询失败", "err", err)
		}
		return encodeCompetitionValue(ctx, buildCompetitionResultsObject(0, 0, nil, ctx.Sess.Userid, 0))
	}
	if c.State == store.CompetitionRunning {
		if finished, changed := ctx.Sess.Srv.finishCompetitionAndPush(ctx, c); changed {
			c = finished
		}
	}
	standings, err := ctx.Sess.Srv.buildCompetitionStandings(ctxDB, c)
	if err != nil {
		ctx.Log.Error("6/3 竞赛计分失败", "comp", c.ID, "err", err)
		return encodeCompetitionValue(ctx, buildCompetitionResultsObject(competitionWinCond(c), c.State, nil, ctx.Sess.Userid, competitionPrizePool(c)))
	}
	if c.State == store.CompetitionFinished {
		saveCompetitionStandings(ctx.Sess.Srv, ctxDB, c, standings)
		// 补发兜底：若结算时未走到发奖（如服务端重启后状态已是 Finished），
		// 这里按 KV 幂等补发一次；已发过则静默跳过。
		ctx.Sess.Srv.awardCompetitionPrizeIfNeeded(ctx, c, standings)
	}
	return encodeCompetitionValue(ctx, buildCompetitionResultsObject(competitionWinCond(c), c.State, standings, ctx.Sess.Userid, competitionPrizePool(c)))
}
