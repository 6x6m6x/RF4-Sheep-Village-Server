package gameserver

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func registerSocialHandlers(d *Dispatch) {
	d.Register(24, 1, hSocialMove)
	d.Register(24, 2, hSocialCurrent)
	d.Register(24, 3, hSocialCurrent)
	d.Register(24, 4, hSocialMembers)
	d.Register(24, 5, hSocialChatList)
	d.Register(24, 6, hSocialCreateChannel)
	d.Register(24, 7, hSocialJoinChannel)
	d.RegisterResponseContract(24, 4, ResponseContractRule{Kind: proto.KindU32Arr})
	d.Register(24, 10, hSocialPublic)
	d.Register(24, 18, hSocialUserProfile)
	d.Register(24, 19, hSocialUserCard)
	d.Register(24, 20, hSocialMostExp)
	d.Register(24, 21, hSocialAbsoluteRecords)
	d.Register(24, 22, hSocialRecordFish)
	d.Register(24, 24, hSocialNamedFish)
}

func firstRequestUID(ctx *Ctx) int64 {
	if v, ok := ctx.ArgInt(0); ok {
		return int64(v)
	}
	if ints := deepInts(ctx.Tree); len(ints) > 0 {
		return ints[0]
	}
	return 0
}

func encodeSocialTree(ctx *Ctx, v *proto.Value) ([]byte, bool) {
	body, err := proto.EncodeValue(v, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("24/x 响应编码失败", "cmd", ctx.Key(), "err", err)
		return nil, false
	}
	return body, true
}

// bytesWrappedObject 把对象编码后套 bytes（0x08）外壳：客户端 dispatcher
// kdnajnloahj.moochffnnbf 会把响应体当字节序列取出再交给消息 reader，直接发
// 对象/args 列表都会抛 InvalidCastException。
func bytesWrappedObject(inner *proto.Value, table *proto.OpsTable) (*proto.Value, error) {
	raw, err := proto.EncodeValue(inner, table)
	if err != nil {
		return nil, err
	}
	return proto.BytesOf(raw), nil
}

// profileQualification 是玩家一种资格的实际达成情况，f4 资格徽章与 f7 资格
// 条目共用同一份计算结果，保证两处口径一致。
type profileQualification struct {
	branch      int64
	stage       int64 // 实际达到的最高阶段，1..qualificationStages
	badgeID     uint32
	completedTS float64
}

// collectProfileQualifications 从资格状态汇总每种永久分支（1..qualificationBranches）
// 的实际等级与完成时间。RuleID = branch*1000+(stage-1)*100+task；未完成不算。
//
// ★ 等级口径：一个阶段必须 3 条 task 全部完成才算「通过该阶段」，等级取从
// stage1 起连续通过的最大值（用户明确选择的 C 口径）。断档即停在断档处：
// 例如只完成 stage1/2/3/7 各一条时等级=0（stage1 未集齐 3 条）。
// 完成时间取已通过阶段中最后一条（最大时间戳）。
//
// ★ 全部永久分支都保留，包括没有官服徽章样本的分支 7（鲤鱼捕钓）与 8（海洋钓鱼）。
// f7 用「分支 ID」下发给客户端查 qlfctn_n_<分支> 名称/图标，分支 7/8 完全合法；
// badgeID=0 的分支只影响 f4（徽章墙）——f4 构造时会跳过，不往 typed_u32arr 塞 0。
func collectProfileQualifications(states map[int64]store.QualificationState) []profileQualification {
	type taskKey struct{ stage, task int64 }
	done := make(map[int64]map[taskKey]float64) // branch -> (stage,task) -> 完成时间
	for ruleID, st := range states {
		if st.CompletedTS <= 0 || ruleID < 1000 || ruleID > qualificationBranches*1000+999 {
			continue
		}
		branch, rem := ruleID/1000, ruleID%1000
		if branch < 1 || branch > qualificationBranches {
			continue
		}
		stage, task := rem/100+1, rem%100
		if stage < 1 || stage > qualificationStages || task < 1 || task > qualificationTasks {
			continue
		}
		if done[branch] == nil {
			done[branch] = make(map[taskKey]float64)
		}
		k := taskKey{stage, task}
		if st.CompletedTS > done[branch][k] {
			done[branch][k] = st.CompletedTS
		}
	}
	out := make([]profileQualification, 0, len(done))
	for branch, tasks := range done {
		q := profileQualification{branch: branch}
		for stage := int64(1); stage <= qualificationStages; stage++ {
			complete := true
			var stageTS float64
			for task := int64(1); task <= qualificationTasks; task++ {
				ts, ok := tasks[taskKey{stage, task}]
				if !ok {
					complete = false
					break
				}
				if ts > stageTS {
					stageTS = ts
				}
			}
			if !complete {
				break
			}
			q.stage = stage
			q.completedTS = stageTS
		}
		if q.stage == 0 {
			continue // 第一阶段都没集齐，不下发该分支
		}
		q.badgeID = qualificationBadgeID(q.branch, q.stage) // 7/8 为 0，f4 会跳过
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].branch < out[j].branch })
	return out
}

// buildProfileAchievementBadges 构造 24/18.f4 的 typed_u32arr(311) 成就徽章墙。
//
// ★ 数据源是 achievement_def + player_achievements（与「统计」3/3 完全同一套
// ID 和解锁状态），不是资格任务进度。资格分支等级走 f7，不要再往 f4 塞
// qualificationBadgeID —— 那会让已解锁的十几/几十条成就只剩 4 条。
//
// 顺序按成就定义的 sort,id（AchievementDefinitions 已排好），与客户端统计面板
// 一致；定义表里查不到的已解锁 ID 按数值升序补在末尾，避免漏发。
func buildProfileAchievementBadges(defs []int64, states map[int64]store.AchievementState) *proto.Value {
	ids := make([]uint32, 0, len(states))
	seen := make(map[int64]bool, len(defs))
	for _, id := range defs {
		st, ok := states[id]
		if !ok || !st.Unlocked || seen[id] {
			continue
		}
		ids = append(ids, uint32(id))
		seen[id] = true
	}
	extras := make([]int64, 0)
	for id, st := range states {
		if st.Unlocked && !seen[id] {
			extras = append(extras, id)
		}
	}
	sort.Slice(extras, func(i, j int) bool { return extras[i] < extras[j] })
	for _, id := range extras {
		ids = append(ids, uint32(id))
	}
	return proto.TypedU32Arr("311", ids)
}

// buildProfileQualificationEntries 构造 24/18.f7 的 args(207) obj5010 列表。
//
// ★ 按用户明确要求偏离官服语义：f7 不填水域排名，而是逐条对应玩家实际拥有的
// 资格分支——f0=分支ID(1..20)、f1=该分支连续通过等级(1..7，每阶段3条全做完才算
// 通过)、f2=完成时间 FILETIME。这样资格页显示的是真实资格等级，而不是之前按
// grade>=3 渔获数递增出来的"等级1~1769"。
//
// ★★ f0 必须是「分支 ID」而不是徽章 ID：客户端资格页按 qlfctn_n_<分支ID> 查
// 名称与勋章图标（见 timeline.go qualificationBranchNode 的 Idx0 注释）。
// 徽章 ID（153/253/307…）远超分支范围，客户端查不到就 fallback，名字与图标都
// 显示不出来；此前把 f0 填成徽章 ID 正是"等级对了但名字图标坏了"的根因。
// 第一版填水域小整数能显示，只是因为 1..20 恰好被误当成分支 ID。
func buildProfileQualificationEntries(quals []profileQualification) *proto.Value {
	items := make([]*proto.Value, 0, len(quals))
	for _, q := range quals {
		items = append(items, wiregen.MustMakeObj("iahhndknkbe", map[int]*proto.Value{
			0: proto.U32(uint32(q.branch)), // 分支ID → qlfctn_n_<branch> 名称/勋章
			1: proto.U32(uint32(q.stage)),  // 该分支实际最高等级 1..7
			2: proto.U64(unixToFiletime100ns(q.completedTS)),
		}))
	}
	return proto.Args(proto.S("207"), items...)
}

// emptyStats321 是 24/18.f2 的兜底骨架：客户端把 f2 直接当 321（ilhlknehckb）
// 使用，鱼列表/分类统计的容器若为 null，统计页会空引用。
func emptyStats321() *proto.Value {
	return wiregen.MustMakeObj("jahbacemfof", map[int]*proto.Value{
		6:  proto.Args(proto.S("129")),
		17: proto.Args(proto.S("125")),
		18: proto.Args(proto.S("126")),
		19: proto.Args(proto.S("127")),
		21: proto.Args(proto.S("128")),
	})
}

func hSocialUserProfile(ctx *Ctx) ([]byte, bool) {
	uid := firstRequestUID(ctx)
	decks := tradingDeckList()
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		var err error
		decks, err = s.playerTradingDecks(ctx.Sess.pushCtx(), uid)
		if err != nil {
			ctx.ReplyFailure("System.IO.IOException", s.chatText(msgCardAlbumReadFailed))
			return nil, true
		}
	}
	// 用户补丁（官服抓包 2026-11-25 校准）：24/18 顶层 10 字段，此前只填 f0/f9，
	// 客户端打开他人资料卡页会因 f1/f2 缺失而报错空白。
	// f1=obj322 统计快照、f2=obj321 鱼类记录（复用 3/2 的现成构造），
	// f3=空 args(186)、f8=空串；f4~f7/f9 保留既有/空形状。
	fields := map[int]*proto.Value{
		0: proto.U32(uint32(uid)),
		9: decks,
	}
	// f1 统计快照 f0 用档案钟（累计在线小时×1440，见 profileClockBase），
	// 与 307.f13.f0 同基准，客户端统计页据此显示「游戏中的天」。
	// f2 鱼统计失败时给空骨架，客户端统计页不会空引用。
	fields[1] = buildStats322W(0, 0, 0, 0, 0, 0)
	fields[2] = emptyStats321()
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		cctx := ctx.Sess.pushCtx()
		// 24/18 他人资料卡的统计块同样带「完成咖啡订购」（307.f13.f5）；
		// 查询失败按 0 下发，不让资料卡整页失败。
		cafeOrdersCompleted, cafeErr := s.DB.CafeOrdersCompleted(cctx, uid)
		if cafeErr != nil {
			ctx.Log.Warn("24/18 咖啡厅完成订单数读取失败，按 0 下发", "uid", uid, "err", cafeErr)
		}
		career := s.careerStatCards(cctx, uid)
		if stats322 := buildStats322W(s.profileClockBase(cctx, uid), cafeOrdersCompleted,
			career.brokenRods, career.brokenReels, career.competitions, career.wins); stats322 != nil {
			fields[1] = stats322
		}
		// 官服 f2=obj321 鱼类记录：复用 3/2 的 buildStats321，鱼卡片/纪录卡完整。
		// 经服务端解码器验证嵌套编码合法（netdecode 工具的 0x30 报错是工具限制，非真实问题）。
		if stats321, err := s.buildStats321(cctx, uid); err == nil && stats321 != nil {
			fields[2] = stats321
		}
	}
	// 官服抓包 f3~f8：页签数据。f4=成就ID、f5=奖赏、f6=稀有鱼/水域纪录、f7=资格分支。
	fields[3] = proto.Args(proto.S("186"))
	// f8 房屋/场景键：客户端「房子」页签用它加载场景，空串会崩页；
	// place_access 里的房屋 item_id 自带 _house 后缀可直接用，否则按当前地图拼。
	fields[8] = proto.StrVal("")
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		cctx := ctx.Sess.pushCtx()
		// ★ f4 成就徽章墙：读「统计」3/3 同一套成就（achievement_def /
		// player_achievements），不是资格任务进度。此前把资格徽章塞进 f4，
		// 导致已解锁成就只显示零星几条（且名称/图标错乱）。
		defs, defsErr := s.DB.AchievementDefinitions(cctx)
		achStates, achErr := s.DB.PlayerAchievementStates(cctx, uid)
		if defsErr == nil && achErr == nil {
			fields[4] = buildProfileAchievementBadges(defs, achStates)
		}
		// f7 资格条目：f0=分支ID(查名称/图标)、f1=实际等级、f2=完成时间。
		var quals []profileQualification
		if states, err := s.DB.QualificationStates(cctx, uid); err == nil {
			quals = collectProfileQualifications(states)
		}
		// f8 房屋场景键：没有房屋时退回当前所在地图的房屋场景。
		if houses, err := s.DB.HouseAccessList(cctx, uid); err == nil && len(houses) > 0 {
			fields[8] = proto.StrVal(houses[0])
		} else if lv := s.currentLevel(uid); lv != "" {
			if strings.HasSuffix(lv, "_house") {
				fields[8] = proto.StrVal(lv)
			} else {
				fields[8] = proto.StrVal(lv + "_house")
			}
		}
		// f5 奖赏：复用 3/16 的 obj2015 列表。
		if rows, err := s.playerRewardItems(cctx, uid); err == nil {
			items := make([]*proto.Value, 0, len(rows))
			for _, it := range rows {
				if obj, e := makeRewardEntry(it); e == nil {
					items = append(items, obj)
				}
			}
			fields[5] = proto.Args(proto.S("185"), items...)
		}
		// f6 稀有鱼：复用 3/17 的 args(132) obj323 水域分组。
		if trophies, err := s.buildFishTrophies323(cctx, uid); err == nil && trophies != nil {
			fields[6] = trophies
		}
		fields[7] = buildProfileQualificationEntries(quals)
	}
	if _, ok := fields[4]; !ok {
		fields[4] = proto.TypedU32Arr("311", nil)
	}
	if _, ok := fields[5]; !ok {
		fields[5] = proto.Args(proto.S("185"))
	}
	if _, ok := fields[6]; !ok {
		fields[6] = proto.Args(proto.S("132"))
	}
	if _, ok := fields[7]; !ok {
		fields[7] = proto.Args(proto.S("207"))
	}
	inner := wiregen.MustMakeObj("feaidppnpch", fields)
	outer, err := bytesWrappedObject(inner, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("24/18 档案编码失败", "uid", uid, "err", err)
		return []byte{0x00}, true
	}
	return encodeSocialTree(ctx, outer)
}

func hSocialUserCard(ctx *Ctx) ([]byte, bool) {
	uid := firstRequestUID(ctx)
	if isVirtualContact(uid) {
		name := fishQueryContactName
		if uid == gearAssistantUID {
			name = ctx.Sess.Srv.chatText(msgGearAssistantName)
		}
		outer, err := bytesWrappedObject(virtualContactCard(uid, name), ctx.Sess.Table())
		if err != nil {
			return nil, false
		}
		return encodeSocialTree(ctx, outer)
	}
	names := ""
	avatar := "" // 头像 URL（f2）：默认空串，从 profile.avatar 读取后台设置的完整 URL
	level := int64(1)
	role := int64(0)
	region := int64(0)
	trophies := int64(0)
	// ★f8=pfcgjmifmnd(qual) 是昵称下方绿字称号：(资格分支<<16)|等级。
	// 官服抓包 24/19 实包 f8=0x40007/0x60002 等；服务端此前恒填 0，
	// 别人资料卡看不到绿字。按玩家已通过资格+其选择计算。
	qualTitle := uint32(0)
	if ctx.Sess.Srv != nil && ctx.Sess.Srv.DB != nil {
		// P0：24/19 只需 5 个字段，GetProfileCard 取代 GetProfile 的 17 列全取，
		// 缩短唯一连接被读事务占用的时间（字段等价由 store 测试守着）。
		p, err := ctx.Sess.Srv.DB.GetProfileCard(ctx.Sess.Srv.dbCtx(), uid)
		if err != nil && err != sql.ErrNoRows {
			ctx.Log.Error("24/19 档案查询失败", "uid", uid, "err", err)
		}
		if p != nil {
			names = p.Name
			avatar = p.Avatar // 下发后台设置的头像，修复其他玩家显示默认头像的问题
			level = p.Level
			role = p.Role
			region = socialRegionCode(p.Region)
			// f5 与 profile f16 同落客户端 ifbfdldbana.gebeadddmlp（等级旁
			// 星号同一字段），官服按鱼种去重计，不按稀有渔获条数。
			if n, err := ctx.Sess.Srv.DB.RareSpeciesCount(ctx.Sess.Srv.dbCtx(), uid, 3); err == nil {
				trophies = n
			}
			qualTitle = ctx.Sess.Srv.currentQualTitle(ctx.Sess.Srv.dbCtx(), uid)
		}
	}
	// f6 是「在线（online）」字段：客户端据此点亮/熄灭联系人列表里的在线灯。
	// 此前恒传 0，在线灯永远灭着。
	online := int64(0)
	if ctx.Sess.Srv != nil && ctx.Sess.Srv.userOnline(uid) {
		online = 1
	}
	inner := wiregen.MustMakeObj("dgbmlekfpbg", map[int]*proto.Value{
		0: proto.U32(uint32(uid)),
		1: proto.StrVal(names),
		2: proto.Str(&avatar, 0x15),
		3: proto.U32(uint32(role)),
		4: proto.U32(uint32(level)),
		5: proto.U32(uint32(trophies)),
		6: proto.U32(uint32(online)),
		7: proto.U32(uint32(region)),
		8: proto.U32(qualTitle), // 绿字称号 (资格分支<<16)|等级，官服实包口径
	})
	ctx.Log.Debug("location_chat_user_card", "requested_uid", uid, "found", names != "")
	outer, err := bytesWrappedObject(inner, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("24/19 资料卡编码失败", "uid", uid, "err", err)
		return []byte{0x00}, true
	}
	return encodeSocialTree(ctx, outer)
}

func socialRegionCode(region string) int64 {
	switch region {
	case "GL":
		return 0
	case "RU":
		return 1
	case "DE":
		return 2
	case "EN":
		return 3
	case "CN":
		return 4
	case "FR":
		return 5
	case "PL":
		return 6
	case "US":
		return 7
	case "JP":
		return 8
	case "KR":
		return 9
	default:
		return 0
	}
}

// 24/21「记录与排行榜」的响应形状全部由实机报文反推并逐字段验证（见
// specs/changes/records-board/spec.md）：
//
//	records[]            = 一个鱼种一组（客户端 RUIRecordTableCell 有 m_labelFishName
//	                       + List<RUIRecordWidget>，即一行鱼种、行内多尾）
//	  fish.id            = fish_key（客户端按它解析名称/鱼图）
//	  records[]          = 该鱼种的渔获条目
//	    location.id      = loc_level（客户端解析水域名）
//	    bait_lure.id     = item_id（客户端解析饵名/图标）
//	    user{id,name,avatar,skin}
//	    date             = unix 秒（**数字**，不是字符串）
//	    exp              = 数字
//	    weight           = 克（**裸数字**，字符串会触发 JObject 解析分支报错）
//
// recordsBoardAvatarURL 是玩家未设置头像时的官服形状兜底图。
// 有自定义头像时由 avatarURLFor 读 profile.avatar 下发真实 URL。
const recordsBoardAvatarURL = "https://rf4game.com/img/avatar.png"

type recordsBoardRef struct {
	ID string `json:"id"`
}

type recordsBoardUser struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Skin   string `json:"skin"`
}

type recordsBoardCatch struct {
	Location recordsBoardRef  `json:"location"`
	BaitLure recordsBoardRef  `json:"bait_lure"`
	User     recordsBoardUser `json:"user"`
	Date     int64            `json:"date"`
	Exp      int64            `json:"exp"`
	Weight   int64            `json:"weight"`
}

type recordsBoardFish struct {
	ID      string              `json:"id"`
	Records []recordsBoardCatch `json:"records"`
}

type recordsBoardGroup struct {
	Fish    recordsBoardFish    `json:"fish"`
	Records []recordsBoardCatch `json:"records"`
}

// recordsBoardFilter 把客户端页签映射成查询条件。
// 页签名与请求里的 type 一一对应（实机抓包 + 窗口页签文字）：
//
//	DEF=记录（不限） UL=超轻型 L="轻"记录 TL=手竿记录 BL=底轻记录 SEA=海钓记录
//
// UL/L 是**竿的功率等级**，catch_log 只落了钓法大类（tackle_cat），无法区分
// 超轻与轻，因此这两档按「不限」处理并把全部渔获列出（不隐藏数据）。
func recordsBoardFilter(id, kind string, now float64) store.LeaderboardFilter {
	f := store.LeaderboardFilter{TackleCat: -1, PerFishLimit: 3, MaxFish: 60}
	if id != "absolute" {
		// 除「绝对的」以外的视图（每周的/周领先者/周获奖者）都按最近 7 天。
		f.SinceTS = now - 7*24*3600
	}
	switch kind {
	case "TL":
		f.TackleCat = tackleCatFloat
	case "BL":
		f.TackleCat = tackleCatBottom
	case "SEA":
		f.TackleCat = tackleCatMarine
	}
	return f
}

// buildRecordsBoardGroups 把扁平渔获按鱼种聚成协议要求的嵌套结构。
// avatar 解析函数由调用方传入（s.avatarURLFor），把 profile.avatar 补成完整 URL；
// nil 时回退官服默认头像，保证纯函数测试无需 Server 也能构造。
func buildRecordsBoardGroups(rows []store.LeaderboardCatch, maxFish int64, avatar func(string) string) []recordsBoardGroup {
	resolveAvatar := func(raw string) string {
		if strings.TrimSpace(raw) == "" {
			return recordsBoardAvatarURL // 未设置头像：保持官服形状兜底
		}
		if avatar != nil {
			return avatar(raw) // 自定义头像：补成完整 URL
		}
		return recordsBoardAvatarURL
	}
	groups := make([]recordsBoardGroup, 0, 8)
	index := make(map[string]int, 8)
	for _, r := range rows {
		i, ok := index[r.FishKey]
		if !ok {
			if maxFish > 0 && int64(len(groups)) >= maxFish {
				continue
			}
			i = len(groups)
			index[r.FishKey] = i
			groups = append(groups, recordsBoardGroup{
				Fish:    recordsBoardFish{ID: r.FishKey, Records: []recordsBoardCatch{}},
				Records: make([]recordsBoardCatch, 0, 3),
			})
		}
		groups[i].Records = append(groups[i].Records, recordsBoardCatch{
			Location: recordsBoardRef{ID: r.LocLevel},
			BaitLure: recordsBoardRef{ID: r.Bait},
			User: recordsBoardUser{
				ID: r.UID, Name: r.UserName,
				Avatar: resolveAvatar(r.Avatar), Skin: resolveAvatar(r.Avatar),
			},
			Date:   int64(r.TS),
			Exp:    r.XP,
			Weight: r.WeightG,
		})
	}
	return groups
}

func hSocialAbsoluteRecords(ctx *Ctx) ([]byte, bool) {
	strs := argStringsTop(ctx.Tree)
	pick := func(i int, def string) string {
		if i < len(strs) && strs[i] != "" {
			return strs[i]
		}
		return def
	}
	id, kind, locale := pick(0, "absolute"), pick(1, "DEF"), pick(2, "zh-CN")
	// 24/21 记录榜：按 fish_key 分组取前 3、绝对 URL 头像（官服形状）。
	// 每行带玩家在线天数（play_seconds），与 24/20 排行榜同口径。
	groups := []recordsBoardGroup{}
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		now := float64(time.Now().Unix())
		rows, err := s.DB.LeaderboardCatches(s.dbCtx(), recordsBoardFilter(id, kind, now))
		if err != nil {
			ctx.Log.Error("24/21 排行榜查询失败", "id", id, "type", kind, "err", err)
		} else {
			groups = buildRecordsBoardGroups(rows, 60, s.avatarURLFor)
		}
	}
	payload := struct {
		Success  bool                `json:"success"`
		ID       string              `json:"id"`
		Type     string              `json:"type"`
		Locale   string              `json:"locale"`
		Region   string              `json:"region"`
		Modified int64               `json:"modified"`
		Records  []recordsBoardGroup `json:"records"`
	}{
		Success: true, ID: id, Type: kind,
		Locale: locale, Region: "GL", Modified: 0, Records: groups,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		ctx.Log.Error("24/21 JSON 编码失败", "err", err)
		return []byte{0x00}, true
	}
	return encodeLeaderboardJSON(ctx, raw)
}

// recordsBoardUserEntry 是 24/20 经验排行榜的玩家条目。
type recordsBoardUserEntry struct {
	ID     int64  `json:"id"`
	UID    int64  `json:"uid"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Skin   string `json:"skin"`
	Level  int64  `json:"level"`
	Exp    int64  `json:"exp"`
	XP     int64  `json:"xp"`
	Points int64  `json:"points"`
	// GameTime 对应界面上的「游戏中的天」列。客户端把 users[].game_time
	// 原样显示（不除以 3600），所以直接填「玩了多久（天）」。
	GameTime int64 `json:"game_time"`
	// 其余键是同值候选，客户端只读它认识的那个。
	Days      int64 `json:"days"`
	GameDays  int64 `json:"gameDays"`
	PlayedDay int64 `json:"playedDays"`
	TotalDays int64 `json:"totalDays"`
	PlayDays  int64 `json:"playDays"`
	GameDays2 int64 `json:"game_days"`
}

func recordsBoardGameDays(playSeconds int64) int64 {
	if playSeconds <= 0 {
		return 0
	}
	return playSeconds / 3600
}

func hSocialMostExp(ctx *Ctx) ([]byte, bool) {
	users := make([]recordsBoardUserEntry, 0, 32)
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		rows, err := s.DB.TopPlayersByXP(s.dbCtx(), 50)
		if err != nil {
			ctx.Log.Error("24/20 排行榜查询失败", "err", err)
		} else {
			for _, p := range rows {
				days := recordsBoardGameDays(p.PlaySeconds)
				userAvatar := recordsBoardAvatarURL
				if strings.TrimSpace(p.Avatar) != "" {
					userAvatar = s.avatarURLFor(p.Avatar)
				}
				users = append(users, recordsBoardUserEntry{
					ID: p.UID, UID: p.UID, Name: p.Name,
					Avatar: userAvatar, Skin: userAvatar,
					Level: p.Level, Exp: p.XP, XP: p.XP, Points: p.XP,
					GameTime: days,
					Days:     days, GameDays: days, PlayedDay: days,
					TotalDays: days, PlayDays: days, GameDays2: days,
				})
			}
		}
	}
	payload := struct {
		Success  bool                    `json:"success"`
		ID       string                  `json:"id"`
		Type     string                  `json:"type"`
		Locale   string                  `json:"locale"`
		Region   string                  `json:"region"`
		Modified int64                   `json:"modified"`
		Users    []recordsBoardUserEntry `json:"users"`
	}{
		Success: true, ID: "most_exp", Type: "DEF",
		Locale: "zh-CN", Region: "GL", Modified: 0, Users: users,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		ctx.Log.Error("24/20 JSON 编码失败", "err", err)
		return []byte{0x00}, true
	}
	return encodeSocialTree(ctx, proto.BytesOf(raw))
}

func hSocialRecordFish(ctx *Ctx) ([]byte, bool) {
	water := argFirstStr(ctx.Tree)
	if ctx.Sess.Srv == nil || ctx.Sess.Srv.DB == nil {
		return encodeSocialTree(ctx, proto.Null())
	}
	row, err := ctx.Sess.Srv.DB.BestCatchByWater(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid, water)
	if err != nil {
		ctx.Log.Error("24/22 纪录鱼查询失败", "water", water, "err", err)
		return encodeSocialTree(ctx, proto.Null())
	}
	if row == nil {
		return encodeSocialTree(ctx, proto.Null())
	}
	angler := ""
	if p, err := ctx.Sess.Srv.DB.GetProfile(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid); err == nil {
		angler = p.Name
	}
	loc := row.LocLevel
	if loc == "" {
		loc = row.Loc
	}
	// f11（oajeeklppia）同样是模型族参数：留空就退回鱼种默认族（老模型），
	// 纪录页的预览会跟渔护/溜鱼对不上。这里用 catch_guid 推导同一个族名。
	modelKey := ctx.Sess.Srv.fishModelVariantForFish(row.FishKey, row.WeightG, row.LengthM,
		row.Grade, row.GUID)
	v := wiregen.MustMakeObj("kijhfkcpngc", map[int]*proto.Value{
		0:  proto.StrVal(row.FishKey),
		1:  proto.U32(uint32(row.WeightG)),
		2:  proto.F32(float32(row.LengthM)),
		3:  proto.U32(uint32(maxInt64(row.Grade, 1))),
		4:  proto.U32(uint32(row.XP)),
		5:  proto.U64(unixToFiletime100ns(row.TS)),
		6:  proto.U32(0),
		7:  proto.StrVal(angler),
		8:  proto.StrVal(""),
		9:  proto.StrVal(loc),
		10: proto.ArrayOf(nil),
		11: proto.StrVal(modelKey),
	})
	return encodeSocialTree(ctx, v)
}

// namedFishGUID 把 32 位十六进制鱼标识格式化成客户端使用的 GUID。
func namedFishGUID(id string) string {
	if len(id) == 32 && !strings.Contains(id, "-") {
		return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:32]
	}
	return id
}

// namedFishFallbackID 在没有结算记录且不知道归属 UID 时，生成一个稳定的
// history id；正常情况下官方 history.id 是玩家 UID（见 namedFishWire）。
func namedFishFallbackID(id string) int64 {
	var h int64
	for i := 0; i < len(id) && i < 8; i++ {
		h *= 16
		switch c := id[i]; {
		case c >= '0' && c <= '9':
			h += int64(c - '0')
		case c >= 'a' && c <= 'f':
			h += int64(c-'a') + 10
		case c >= 'A' && c <= 'F':
			h += int64(c-'A') + 10
		}
	}
	return h
}

// namedFishWire 按官方 24/24 JSON 结构编码一条命名鱼：
// {"id","systemID","name","history":[{"id","catched","weight","length","baitID"}]}
// weight 是公斤、length 是米、catched 是 Unix 秒（钓获时刻，不是命名时刻）。
//
// history 是数组：官方语义是「这条明星鱼的捕钓历史」，一条命名鱼被反复
// 钓到会累积多条记录，因此按 catch_log 的钓获时间逐条下发。
// history.id 取自钓获记录的 uid（玩家账号 ID），客户端据此显示是谁钓到/
// 放生的这条鱼；曾误填 catch_log 自增行号，面板永远查不到玩家。
// 没有关联到任何钓获记录时（老数据或后台恢复的虚拟纪录），退化为一条
// 以命名鱼自身字段构造的记录，保证客户端卡片不会因为空数组而缺行。
func namedFishWire(nf store.NamedFish, history []store.NamedFishHistory) map[string]any {
	hist := make([]any, 0, len(history))
	for _, h := range history {
		hist = append(hist, map[string]any{
			"id":      h.ID,
			"catched": int64(h.CaughtAt),
			"weight":  float64(h.WeightG) / 1000,
			"length":  h.LengthM,
			"baitID":  h.Bait,
		})
	}
	if len(hist) == 0 {
		fallbackID := nf.UID
		if fallbackID <= 0 {
			fallbackID = namedFishFallbackID(nf.FishID)
		}
		hist = append(hist, map[string]any{
			"id":      fallbackID,
			"catched": int64(nf.CatchTS),
			"weight":  float64(nf.WeightG) / 1000,
			"length":  nf.LengthM,
			"baitID":  nf.Bait,
		})
	}
	return map[string]any{
		"id":       namedFishGUID(nf.FishID),
		"systemID": nf.Species,
		"name":     nf.Name,
		"history":  hist,
	}
}

func hSocialNamedFish(ctx *Ctx) ([]byte, bool) {
	key := argFirstStr(ctx.Tree)
	entries := make([]any, 0)
	if s := ctx.Sess.Srv; s != nil && s.DB != nil {
		rows, err := s.DB.NamedFishList(s.dbCtx(), key)
		if err != nil {
			ctx.Log.Error("24/24 命名鱼查询失败", "place", key, "err", err)
		}
		for _, nf := range rows {
			history, err := s.DB.NamedFishHistoryList(s.dbCtx(), nf.FishID)
			if err != nil {
				ctx.Log.Error("24/24 命名鱼历史查询失败", "fish", nf.FishID, "err", err)
			}
			entries = append(entries, namedFishWire(nf, history))
		}
		ctx.Log.Info("24/24 明星居民", "place", key, "count", len(rows))
	}
	// 官服实包（2026-11-25，9 个水域双向包）顶层固定 4 键：
	// success / modified / placeid / namedfish。modified 是响应生成时刻的
	// Unix 秒（空榜也一样，紧跟每次请求递增），placeid 回显请求的水域 key。
	payload := struct {
		Success   bool   `json:"success"`
		Modified  int64  `json:"modified"`
		PlaceID   string `json:"placeid"`
		NamedFish []any  `json:"namedfish"`
	}{
		Success:   true,
		Modified:  time.Now().Unix(),
		PlaceID:   key,
		NamedFish: entries,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		ctx.Log.Error("24/24 JSON 编码失败", "err", err)
		return []byte{0x00}, true
	}
	return encodeSocialTree(ctx, proto.BytesOf(raw))
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
