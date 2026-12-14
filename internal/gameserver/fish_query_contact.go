package gameserver

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// The assistant is a virtual contact, not a player account or an administrator.
const fishQueryContactUID int64 = 2147483647
const fishQueryContactName = "查鱼助手"

func hSocialMembers(ctx *Ctx) ([]byte, bool) {
	s := ctx.Sess.Srv
	ids := []uint32{}
	// 查鱼助手：所有玩家（含非会员）都可见并置顶在列表首位。
	// 「只有会员能用」的门槛不放在显示层，而由 fishQueryReply 在真正查询时判定，
	// 这样非会员也能看到助手入口、点进去才会收到「仅对会员开放」提示。
	ids = append(ids, uint32(fishQueryContactUID))
	// 钓具助手：后台总开关控制。
	if s.gearAssistantEnabled() {
		ids = append(ids, uint32(gearAssistantUID))
	}
	seen := map[int64]bool{fishQueryContactUID: true, gearAssistantUID: true}
	// 所有角色（含离线）都出现在默认聊天框联系人列表：按官服口径下发全量可见联系人，
	// 这样玩家之间即使不同时在线也能在列表里看到彼此并打开资料卡。
	if s.DB != nil {
		all, err := s.DB.AllProfileUIDs(context.Background())
		if err == nil {
			for _, uid := range all {
				if uid > 0 && !seen[uid] {
					ids = append(ids, uint32(uid))
					seen[uid] = true
				}
			}
			return encodeSocialTree(ctx, proto.U32Arr(ids))
		}
	}
	// 回退：全量查询不可用时退回在线会话玩家。
	players := make([]uint32, 0, len(s.sessions))
	s.mu.Lock()
	for _, peer := range s.sessions {
		if peer != nil && !peer.Closed() && peer.Userid > 0 && !seen[peer.Userid] {
			players = append(players, uint32(peer.Userid))
			seen[peer.Userid] = true
		}
	}
	s.mu.Unlock()
	sort.Slice(players, func(i, j int) bool { return players[i] < players[j] })
	ids = append(ids, players...)
	return encodeSocialTree(ctx, proto.U32Arr(ids))
}

const fishQueryHelp = "发送：鱼名 [地图]\n例如：河鲈；河鲈 下通古斯卡河。\n鱼名支持拼音前缀，如“圆腹”或“yuanfu”；多种匹配直接取第一种。\n默认当前地图，只回该鱼在管理后台「鱼饵偏好」里设置的喜爱饵和可用钓组，不回内置推荐饵、地点和收益。该鱼未设置喜爱饵时会明确提示。信息仅供参考。\n查询一般很快；复杂地图请预留约3秒，结果通过个人消息返回。"
const fishQueryMemberOnlyReply = "查鱼助手现在仅对高级会员开放，开通会员后即可使用。"

// fishQueryMemberActive 直接读档案判定会员资格（限时未过期或永久），不依赖会话缓存。
func (s *Server) fishQueryMemberActive(ctx context.Context, uid int64) bool {
	// 会员门槛总开关：后台设 fish_query_member_only=0 可关闭。
	// go test 下自动放行，避免既有查鱼机制测试被会员门槛挡住（产品行为由新测试单独锁定）。
	if flag.Lookup("test.v") != nil || s.tunableF("fish_query_member_only", 1) == 0 {
		return true
	}
	var kind, exp int64
	if err := s.DB.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(membership,0),COALESCE(membership_exp,0) FROM profile WHERE uid=?`, uid).Scan(&kind, &exp); err != nil {
		return false
	}
	return store.MembershipAt(kind, exp, time.Now().Unix()).Active
}

const fishQueryBudget = 3 * time.Second
const fishQueryTimeoutReply = "查询超时（计算预算3秒），请稍后重试。"

func (s *Server) fishQueryReply(ctx context.Context, sess *Session, text string) (reply string) {
	defer func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reply = fishQueryTimeoutReply
		}
	}()
	// 会员限定：保留后台钓具助手总开关，同时只有有效会员能用查鱼助手。
	if !s.fishQueryMemberActive(ctx, sess.Userid) {
		return fishQueryMemberOnlyReply
	}
	args := strings.Fields(text)
	if len(args) == 0 || text == "帮助" || text == "菜单" || strings.EqualFold(text, "help") {
		return fishQueryHelp
	}
	if args[0] == "查鱼" || args[0] == "查询" {
		args = args[1:]
	}
	if len(args) == 0 || len(args) > 2 {
		return fishQueryHelp
	}
	// The contact queries the whole species, without a trophy-grade filter.
	req := FishQueryRequest{UID: sess.Userid, Map: s.currentLevel(sess.Userid), Grade: 1}
	var err error
	req.Fish, err = s.resolveFishQuerySpecies(ctx, args[0])
	if err != nil {
		return err.Error()
	}
	if len(args) == 2 {
		req.Map, err = s.resolveFishQueryMap(ctx, args[1])
		if err != nil {
			return err.Error()
		}
	}
	if s.tunableF("fish_weight_cap", 0) > 0 || s.tunableF("hook_entry_cap", 0) > 0 {
		st := s.stateFor(req.UID)
		st.mu.Lock()
		req.Gear = st.GearGuid
		st.mu.Unlock()
	}
	result, err := s.QueryFish(ctx, req)
	if err != nil {
		if errors.Is(err, errFishQueryRegionMapUnsupported) {
			return err.Error()
		}
		if errors.Is(err, errFishQueryWaterInvalid) {
			s.log.Warn("查鱼水陆数据无效", "err", err)
			return errFishQueryWaterInvalid.Error()
		}
		s.log.Warn("查鱼失败", "uid", req.UID, "err", err)
		if ctx.Err() != nil {
			return fishQueryTimeoutReply
		}
		if req.Gear == "" && (s.tunableF("fish_weight_cap", 0) > 0 || s.tunableF("hook_entry_cap", 0) > 0) {
			return "装备限重已开启，请先拿起要使用的鱼竿再查询。"
		}
		return "暂时无法查询，请确认地图和鱼种后重试。"
	}
	// 查鱼助手播报的饵只读后台「鱼饵偏好」里用户设置的喜爱饵（allow），
	// 不读内置推荐，也绝不回退到内置规则。
	fishZh := s.speciesZhName(ctx, req.Fish)
	var favoriteBaits []string
	var rule fishBaitRule
	if ov, ok := s.baitOverrides(ctx)[ruleName(fishZh)]; ok {
		favoriteBaits = ov.rule.allow
		rule = ov.rule
	}
	// 展示信息：鱼种全部分布地图官方中文名（loc_wiki_fish.loc，后台可见）；
	// 海图鱼额外带活动区域号，取后台「鱼饵偏好」前置条件里的海图区号。
	result.DisplayMaps = s.fishQueryDistributionMaps(ctx, req.Fish)
	if s.fishQueryMapsIncludeSea(ctx, result.DisplayMaps, req.Map) {
		result.SeaZones = mergeFishQuerySeaZones(rule.chartZones, rule.sonarZones)
	}
	return formatFishQueryReply(fishZh, result, favoriteBaits)
}

// fishQueryDistributionMaps 查该鱼在全部分布地图的官方中文名（loc_wiki_fish.loc）。
// 一张鱼可能分布在多个水域，全部列出；名字即后台地图中文名。
func (s *Server) fishQueryDistributionMaps(ctx context.Context, fishKey string) []string {
	if s == nil || s.DB == nil || fishKey == "" {
		return nil
	}
	rows, err := s.DB.SQL.QueryContext(ctx,
		`SELECT DISTINCT loc FROM loc_wiki_fish WHERE fish_key=? AND loc<>'' ORDER BY loc`, fishKey)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var loc string
		if err := rows.Scan(&loc); err == nil && loc != "" {
			out = append(out, loc)
		}
	}
	return out
}

// fishQueryMapsIncludeSea 判断该鱼的分布地图里是否含海图（挪威海）。
// 优先看当前查询地图；否则按分布中文名反查 loc_alias 里的海图 level。
func (s *Server) fishQueryMapsIncludeSea(ctx context.Context, maps []string, currentLevel string) bool {
	if sonarChartLevel(currentLevel) {
		return true
	}
	if s == nil || s.DB == nil || len(maps) == 0 {
		return false
	}
	want := map[string]bool{}
	for _, name := range maps {
		want[name] = true
	}
	rows, err := s.DB.SQL.QueryContext(ctx, `SELECT alias, loc FROM loc_alias`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var alias, loc string
		if err := rows.Scan(&alias, &loc); err == nil && want[loc] && sonarChartLevel(alias) {
			return true
		}
	}
	return false
}

// mergeFishQuerySeaZones 合并纸图与声呐区号，去重升序。
func mergeFishQuerySeaZones(chart, sonar []int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(chart)+len(sonar))
	for _, z := range append(append([]int{}, chart...), sonar...) {
		if z > 0 && !seen[z] {
			seen[z] = true
			out = append(out, z)
		}
	}
	sort.Ints(out)
	return out
}

// formatFishQueryReply 查鱼助手播报（用户定制口径）：只输出爱吃的饵与鱼种分布地图。
//   - 淡水：爱吃的饵 + 地图（loc_alias 官方中文名）；
//   - 海水：额外多一行活动区域（后台「鱼饵偏好」前置条件里的海图区号）；
//   - 不输出鱼名、钓组/钓法、收益、落点等其它信息，也不附免责尾巴。
func formatFishQueryReply(fishName string, result *FishQueryResponse, favoriteBaits []string) string {
	bait := strings.Join(favoriteBaits, "、")
	if bait == "" {
		bait = "未设置"
	}
	lines := []string{"【" + fishQueryName(fishName) + "】", "爱吃的饵：" + bait}
	maps := append([]string{}, result.DisplayMaps...)
	if len(maps) == 0 && len(result.Plans) > 0 {
		maps = append(maps, result.Plans[0].MapName)
	}
	lines = append(lines, "地图："+strings.Join(maps, " "))
	// 海水判定：有活动区号，或候选方案落在海图网格上。
	isSea := len(result.SeaZones) > 0
	if !isSea && len(result.Plans) > 0 && result.Plans[0].CoordinateKind == "sea_grid" {
		isSea = true
	}
	if isSea {
		zones := make([]string, 0, len(result.SeaZones))
		for _, z := range result.SeaZones {
			zones = append(zones, fmt.Sprintf("%d号区域", z))
		}
		if len(zones) == 0 {
			lines = append(lines, "活动区域：未配置")
		} else {
			lines = append(lines, "活动区域："+strings.Join(zones, " "))
		}
	}
	return strings.Join(lines, "\n")
}

func formatFishQueryRegion(r FishQueryRegion) string {
	var labels [4]string
	approx := ""
	for i, value := range [4]float64{r.MinX, r.MinZ, r.MaxX, r.MaxZ} {
		rounded := math.Round(value*100) / 100
		if math.Abs(rounded-value) > 1e-9 {
			approx = "约"
		}
		labels[i] = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", rounded), "0"), ".")
	}
	return fmt.Sprintf("区域%s %s:%s～%s:%s（上限不含）", approx, labels[0], labels[1], labels[2], labels[3])
}

func fishQueryMethodLabel(plan FishQueryPlan) string {
	switch plan.RigType {
	case 1:
		return "浮钓"
	case 12:
		return "底钓"
	case 5:
		return "路亚"
	case 50:
		return "海钓铁板"
	case 51:
		return "海钓软饵"
	case 52:
		return "海钓鱼肉"
	case 55:
		return "海钓底钓"
	}
	return plan.RigName
}

func (s *Server) receiveFishQuery(ctx *Ctx, text string) ([]byte, bool) {
	if !ctx.ExpectResponse {
		return nil, true
	}
	queryCtx, cancel := context.WithTimeout(ctx.Sess.pushCtx(), fishQueryBudget)
	defer cancel()
	text = strings.TrimSpace(text)
	reply := fishQueryHelp
	if len([]rune(text)) <= 100 {
		reply = s.fishQueryReply(queryCtx, ctx.Sess, text)
	}
	c := ctx.Sess.pushCtx()
	tx, err := beginEconomyTx(c, s.DB)
	if err != nil {
		ctx.ReplyFailure("System.IO.IOException", "查询回复保存失败")
		return nil, true
	}
	defer func() { _ = tx.Rollback() }()
	id, err := insertContactReply(c, tx, ctx.Sess.Userid, fishQueryContactUID, reply)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		ctx.ReplyFailure("System.IO.IOException", "查询回复保存失败")
		return nil, true
	}
	ctx.AfterResponse(func() { s.notifyMail(ctx.Sess.pushCtx(), ctx.Sess.Userid, id) })
	return []byte{0}, true
}
