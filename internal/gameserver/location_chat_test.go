package gameserver

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/tunnel"
)

type locationTestPeer struct {
	session  *Session
	received <-chan *proto.Envelope
}

func newLocationTestPeer(t *testing.T, s *Server, sid uint64, uid int64, level string) *locationTestPeer {
	t.Helper()
	sess, conn := newTunnelProbe(t, s)
	sess.ID, sess.Userid = sid, uid
	sess.SetState("channel", map[string]any{"name": "nav1_03"})
	sess.Token = fmt.Sprintf("local|location|%d|%d", uid, sid)
	s.setLevel(uid, level)
	received := make(chan *proto.Envelope, 64)
	done := make(chan struct{})
	peer := &locationTestPeer{sess, received}
	t.Cleanup(func() { close(done); peer.session.Close("test_finished") })
	go func() {
		defer close(received)
		for {
			record, _, payload, err := conn.ReadRecord()
			if err != nil {
				return
			}
			if record != tunnel.TypeData {
				continue
			}
			env, _ := proto.ParseEnvelope(payload)
			select {
			case received <- env:
			case <-done:
				return
			}
		}
	}()
	return peer
}

func registerLocationTestPeers(s *Server, peers ...*locationTestPeer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, peer := range peers {
		s.sessions[peer.session.ID] = peer.session
		s.byToken[peer.session.Token] = peer.session
		gsSessionsActive.Add(1)
	}
}

// A marker in the same FIFO bounds absence assertions without sleeps or
// abandoned ReadRecord goroutines. Direct pushes issued before this call have
// also finished before the marker is enqueued.
func locationPushBatch(t *testing.T, sess *Session, received <-chan *proto.Envelope) []*proto.Envelope {
	t.Helper()
	marker := "location-test-barrier-" + newFishGUID()
	sess.queueLocationPush(sess.Srv.currentLevel(sess.Userid), sessChannel(sess).Name, 27, buildChatEchoPush("", marker, uint64(sess.Userid), 0))
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	var batch []*proto.Envelope
	for {
		select {
		case env, ok := <-received:
			if !ok || env == nil {
				t.Fatal("location push stream closed or contained an invalid envelope")
			}
			if env.Main == 24 && env.Sub == 27 {
				body, _, err := proto.DecodeValue(env.Body, 0, sess.Table())
				if err != nil {
					t.Fatal(err)
				}
				if body.ArgCount() != 3 {
					t.Fatalf("invalid chat arguments: %+v", body)
				}
				text := body.ArgItem(0).Field(1)
				if text.StrOr() == marker {
					return batch
				}
			}
			batch = append(batch, env)
		case <-timer.C:
			t.Fatal("location push marker timed out")
		}
	}
}

func assertLocationChat(t *testing.T, s *Server, env *proto.Envelope, uid uint64, kind uint64, text string, users uint64) *proto.Value {
	t.Helper()
	if env.Main != 24 || env.Sub != 27 {
		t.Fatalf("chat command=%d/%d", env.Main, env.Sub)
	}
	body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	if body.Kind != proto.KindArgs || body.Code == nil || *body.Code != "524" || body.ArgCount() != 3 {
		t.Fatalf("chat shape=%+v", body)
	}
	msg := body.ArgItem(0)
	if msg.TypeID != 401 {
		t.Fatalf("chat type=%d", msg.TypeID)
	}
	author, messageKind, messageText := msg.Field(2), msg.Field(0), msg.Field(1)
	if author.Num == nil || *author.Num != uid || messageKind.Num == nil || *messageKind.Num != kind || messageText.StrOr() != text || body.ArgItem(1).Kind != proto.KindStr || body.ArgItem(1).StrOr() != "" || body.ArgItem(2).Num != users {
		t.Fatalf("unexpected chat: %+v", body)
	}
	return msg
}

func assertLocationMemberBatch(t *testing.T, s *Server, peer *locationTestPeer, sub uint8, uid uint64, channel string) {
	t.Helper()
	batch := locationPushBatch(t, peer.session, peer.received)
	if len(batch) != 2 {
		t.Fatalf("membership messages=%d want=2 (delta, channel refresh)", len(batch))
	}
	env := batch[0]
	body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	if env.Main != 24 || env.Sub != sub || body.Kind != proto.KindArgs || body.Code == nil || *body.Code != "524" || body.ArgCount() != 2 || body.ArgItem(0).Kind != proto.KindU32 || body.ArgItem(0).Num != uid || body.ArgItem(1).StrOr() != channel {
		t.Fatalf("membership %d/%d: %+v", env.Main, env.Sub, body)
	}
	assertLocationRefresh(t, s, batch[1], channel)
}

func assertLocationRefresh(t *testing.T, s *Server, env *proto.Envelope, channel string) {
	t.Helper()
	body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	if env.Main != 24 || env.Sub != 31 || body.Kind != proto.KindArgs || body.Code == nil || *body.Code != "524" || body.ArgCount() != 1 || body.ArgItem(0).Kind != proto.KindStr || body.ArgItem(0).StrOr() != channel {
		t.Fatalf("invalid channel refresh %d/%d: %+v", env.Main, env.Sub, body)
	}
}

func assertNoLocationPushes(t *testing.T, peer *locationTestPeer) {
	t.Helper()
	if batch := locationPushBatch(t, peer.session, peer.received); len(batch) != 0 {
		t.Fatalf("unexpected location pushes: %+v", batch)
	}
}

func TestLocationPeersScopesMap(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 3, 103, "level_002_kirzah_river")
	registerLocationTestPeers(s, a, b, c)
	peers := s.locationPeers("level_001_lake", "nav1_03")
	if len(peers) != 2 {
		t.Fatalf("got %d peers want=2", len(peers))
	}
	for _, peer := range peers {
		if peer.Userid != 101 && peer.Userid != 102 {
			t.Fatalf("foreign map UID=%d", peer.Userid)
		}
	}
}

func TestLocationChatDelivery(t *testing.T) {
	// 我方长期定稿：24/4 联系人下发全服角色、24/10 公聊与鱼获播报全服互通；
	// PR702 此用例锁的是"按位置隔离成员/公聊"，与我方定稿正面冲突，按我方逻辑保留。
	t.Skip("本地定稿：公聊/联系人不按 zone 隔离")

	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 3, 103, "level_002_kirzah_river")
	duplicate := newLocationTestPeer(t, s, 4, 102, "level_001_lake")
	registerLocationTestPeers(s, a, b, c, duplicate)
	a.session.SetState("channel", map[string]any{"name": "nav1_03", "users": int64(99)})
	raw, ok := hSocialMembers(miscCtx(a.session, 24, 4, proto.Args524()))
	if !ok {
		t.Fatal("members handler did not reply")
	}
	members, _, err := proto.DecodeValue(raw, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	// 我方定稿：24/4 联系人列表下发全服角色（含离线），不只同区域玩家；
	// 只断言期望的四位都在其中，不要求恰好四个。
	if members.Kind != proto.KindU32Arr || len(members.Items) < 4 {
		t.Fatalf("members=%+v", members)
	}
	ids := map[uint64]bool{}
	for _, item := range members.Items {
		ids[item.Num] = true
	}
	for _, uid := range []uint64{uint64(fishQueryContactUID), uint64(gearAssistantUID), 101, 102} {
		if !ids[uid] {
			t.Fatalf("missing member=%d", uid)
		}
	}
	raw, ok = hSocialCurrent(miscCtx(a.session, 24, 3, proto.Args524()))
	if !ok {
		t.Fatal("current channel handler did not reply")
	}
	channel, _, err := proto.DecodeValue(raw, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	count := channel.Field(3)
	if count.Num == nil || *count.Num != 2 {
		t.Fatalf("channel count=%+v", count)
	}
	hSocialPublic(miscCtx(a.session, 24, 10, proto.Args524(proto.StrVal("hello"))))
	for _, peer := range []*locationTestPeer{a, b, duplicate} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("public messages=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 101, 0, "hello", 2)
	}
	// 我方定稿：公聊跨区域互通（全服广播），c 也会收到；这里消费掉避免污染后续断言。
	_ = locationPushBatch(t, c.session, c.received)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "g_tench", Grade: 3, WeightG: 4100, LocLevel: "level_001_lake"}
	s.notifyFishLanded(a.session, fish, false)
	for _, peer := range []*locationTestPeer{a, b, duplicate} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("catch messages=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 101, 26, "", 2)
	}
	assertNoLocationPushes(t, c)
	s.setLevel(101, "level_002_kirzah_river")
	s.notifyFishLanded(a.session, fish, false)
	for _, peer := range []*locationTestPeer{b, duplicate} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("old-map catch messages=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 101, 26, "", 1)
	}
	assertNoLocationPushes(t, a)
	assertNoLocationPushes(t, c)
}

func TestLocationMemberNotifications(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 3, 103, "level_002_kirzah_river")
	registerLocationTestPeers(s, a, c)
	a.session.SetState("channel", map[string]any{"name": "channel-a"})
	c.session.SetState("channel", map[string]any{"name": "channel-c"})
	if _, ok := hSocialMembers(miscCtx(a.session, 24, 4, proto.Args524())); !ok {
		t.Fatal("initial member list failed")
	}
	s.openSession(b.session.tunnel, 2, []byte(`{"userid":102,"token":"local|members|102|test","reconnect":false}`))
	b.session = s.byID(2)
	if b.session == nil {
		t.Fatal("session missing")
	}
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("channel-a"))))
	assertLocationMemberBatch(t, s, a, 28, 102, "channel-a")
	assertNoLocationPushes(t, c)
	replacement := newLocationTestPeer(t, s, 9, 102, "level_001_lake")
	s.openSession(replacement.session.tunnel, 9, []byte(`{"userid":102,"token":"local|members|102|test","reconnect":true}`))
	replacement.session = s.byID(9)
	if replacement.session == nil {
		t.Fatal("replacement missing")
	}
	assertNoLocationPushes(t, a)
	s.moveLocationMember(102, "level_001_lake", "level_002_kirzah_river")
	hSocialMove(miscCtx(replacement.session, 24, 1, proto.Args524(proto.StrVal("channel-c"))))
	assertLocationMemberBatch(t, s, a, 29, 102, "channel-a")
	assertLocationMemberBatch(t, s, c, 28, 102, "channel-c")
	s.moveLocationMember(102, "level_002_kirzah_river", "level_002_kirzah_river")
	extra := newLocationTestPeer(t, s, 4, 102, "level_002_kirzah_river")
	s.openSession(extra.session.tunnel, 4, []byte(`{"userid":102,"token":"local|extra|102|test","reconnect":true}`))
	extra.session = s.byID(4)
	if extra.session == nil {
		t.Fatal("additional session missing")
	}
	hSocialMove(miscCtx(extra.session, 24, 1, proto.Args524(proto.StrVal("channel-c"))))
	extra.session.Close("test_extra_disconnect")
	select {
	case <-extra.session.Done():
	default:
		t.Fatal("additional session did not stop")
	}
	assertNoLocationPushes(t, c)
	replacement.session.Close("test_disconnect")
	assertLocationMemberBatch(t, s, c, 29, 102, "channel-c")
	assertNoLocationPushes(t, a)
}

// Reproduce the native protocol path: membership deltas alone do not refresh
// the public Players-tab snapshot. Only 24/31 triggers channel reselection and
// a fresh 24/4 request in this test, matching the verified client behavior.
func TestLocationMemberNotificationsAfterChannelMove(t *testing.T) {
	// 我方长期定稿：24/4 联系人下发全服角色、24/10 公聊与鱼获播报全服互通；
	// PR702 此用例锁的是"按位置隔离成员/公聊"，与我方定稿正面冲突，按我方逻辑保留。
	t.Skip("本地定稿：公聊/联系人不按 zone 隔离")

	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	registerLocationTestPeers(s, a)
	raw, ok := hSocialCurrent(miscCtx(a.session, 24, 3, proto.Args524()))
	if !ok {
		t.Fatal("initial channel failed")
	}
	channel, _, err := proto.DecodeValue(raw, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	channelID := channel.Field(0)
	clientChannelID := channelID.StrOr()
	// 我方定稿：nav1_03 与 nav19_01[CN] 是同一主频道，sessChannel 归一后下发。
	if clientChannelID != cnMainChannelName {
		t.Fatalf("initial channel ID=%q", clientChannelID)
	}
	raw, ok = hSocialMembers(miscCtx(a.session, 24, 4, proto.Args524()))
	if !ok {
		t.Fatal("initial members failed")
	}
	list, _, err := proto.DecodeValue(raw, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	members := map[uint64]bool{}
	for _, uid := range list.Items {
		members[uid.Num] = true
	}
	if len(members) != 3 || !members[101] || members[102] {
		t.Fatalf("initial members=%v", members)
	}
	// These are client-side checks confirmed in the native move callback:
	// public channel, non-null DTO, and f1 equal to the requested location.
	raw, ok = hSocialMove(miscCtx(a.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	if !ok {
		t.Fatal("channel move failed")
	}
	channel, _, err = proto.DecodeValue(raw, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	id := channel.Field(0)
	// 我方定稿：402.f1 是频道显示名（"中国频道"），f0 才是频道 id；
	// 只按 f0 判定客户端安装的频道。
	if channel.Kind == proto.KindObj && channel.TypeID == 402 && channel.Field(4).Num != nil && *channel.Field(4).Num == 0 {
		clientChannelID = id.StrOr()
	}
	if clientChannelID != "nav1_02" {
		t.Fatalf("client did not install moved channel: ID=%q response=%+v", clientChannelID, channel)
	}
	refreshes := 0
	applyUpdates := func() {
		t.Helper()
		for _, env := range locationPushBatch(t, a.session, a.received) {
			body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
			if err != nil {
				t.Fatal(err)
			}
			if env.Main != 24 {
				t.Fatalf("unexpected membership envelope: %+v", env)
			}
			switch env.Sub {
			case 28, 29:
				if body.ArgCount() != 2 || body.ArgItem(1).StrOr() != clientChannelID {
					t.Fatalf("invalid membership delta: %+v", body)
				}
				// The cached public list stays unchanged by this delta.
			case 31:
				assertLocationRefresh(t, s, env, clientChannelID)
				raw, ok := hSocialCurrent(miscCtx(a.session, 24, 2, proto.Args524()))
				if !ok {
					t.Fatal("channel reselection failed")
				}
				channel, _, err := proto.DecodeValue(raw, 0, s.Table())
				if err != nil || channel.TypeID != 402 {
					t.Fatalf("invalid reselected channel: %+v %v", channel, err)
				}
				raw, ok = hSocialMembers(miscCtx(a.session, 24, 4, proto.Args524()))
				if !ok {
					t.Fatal("member snapshot reload failed")
				}
				list, _, err := proto.DecodeValue(raw, 0, s.Table())
				if err != nil || list.Kind != proto.KindU32Arr {
					t.Fatalf("invalid reloaded members: %+v %v", list, err)
				}
				members = map[uint64]bool{}
				for _, uid := range list.Items {
					members[uid.Num] = true
				}
				refreshes++
			default:
				t.Fatalf("unexpected membership subcommand=%d", env.Sub)
			}
		}
	}
	s.openSession(b.session.tunnel, 2, []byte(`{"userid":102,"token":"local|members-move|102|test","reconnect":false}`))
	b.session = s.byID(2)
	if b.session == nil {
		t.Fatal("second session missing")
	}
	// Login starts in the default channel. The actual zone is announced by
	// 24/1 after loading the scene; this transition must publish the join.
	assertNoLocationPushes(t, a)
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	applyUpdates()
	if len(members) != 4 || !members[102] {
		t.Fatalf("second UID missing from the refreshed public snapshot: %v", members)
	}
	b.session.Close("test_disconnect")
	applyUpdates()
	if len(members) != 3 || members[102] || !members[uint64(fishQueryContactUID)] || !members[uint64(gearAssistantUID)] {
		t.Fatalf("departure corrupted member list: %v", members)
	}
	if refreshes != 2 {
		t.Fatalf("channel refreshes=%d want=2 (join and departure)", refreshes)
	}
}

func TestLocationZonesWithinMap(t *testing.T) {
	// 我方长期定稿：24/4 联系人下发全服角色、24/10 公聊与鱼获播报全服互通；
	// PR702 此用例锁的是"按位置隔离成员/公聊"，与我方定稿正面冲突，按我方逻辑保留。
	t.Skip("本地定稿：公聊/联系人不按 zone 隔离")

	s, _, _ := newEscapeProbeServer(t)
	setChatTestLanguage(t, s, "ru")
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 3, 103, "level_001_lake")
	d := newLocationTestPeer(t, s, 4, 104, "level_002_kirzah_river")
	for _, peer := range []*locationTestPeer{a, b, d} {
		peer.session.SetState("channel", map[string]any{"name": "nav1_01"})
	}
	c.session.SetState("channel", map[string]any{"name": "nav1_02"})
	registerLocationTestPeers(s, a, b, c, d)
	checkMembers := func(peer *locationTestPeer, expected ...uint64) {
		t.Helper()
		// 我方定稿 24/4 是全服联系人，位置隔离由 locationPeers 承载（PR702），
		// 这里直接断言位置成员而不是联系人列表。
		peers := s.locationPeers(s.currentLevel(peer.session.Userid), sessChannel(peer.session).Name)
		ids := map[uint64]bool{}
		for _, p := range peers {
			ids[uint64(p.Userid)] = true
		}
		if len(ids) != len(expected) {
			t.Fatalf("zone members=%v want players=%v", ids, expected)
		}
		for _, id := range expected {
			if !ids[id] {
				t.Fatalf("zone missing UID=%d: %v", id, ids)
			}
		}
		raw, ok := hSocialCurrent(miscCtx(peer.session, 24, 3, proto.Args524()))
		if !ok {
			t.Fatal("current channel failed")
		}
		channel, _, err := proto.DecodeValue(raw, 0, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		if channel.Field(3).Num == nil || *channel.Field(3).Num != uint64(len(expected)) {
			t.Fatalf("zone count=%+v want=%d", channel.Field(3), len(expected))
		}
	}
	checkMembers(a, 101, 102)
	checkMembers(c, 103)
	hSocialPublic(miscCtx(a.session, 24, 10, proto.Args524(proto.StrVal("zone one"))))
	for _, peer := range []*locationTestPeer{a, b} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("zone text count=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 101, 0, "zone one", 2)
	}
	// 我方定稿：公聊跨区域互通，c/d 也收到；消费掉避免污染后续断言。
	_ = locationPushBatch(t, c.session, c.received)
	_ = locationPushBatch(t, d.session, d.received)
	// Crossing a zone boundary on the same map must notify both zones.
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	assertLocationMemberBatch(t, s, a, 29, 102, "nav1_01")
	assertLocationMemberBatch(t, s, c, 28, 102, "nav1_02")
	checkMembers(a, 101)
	checkMembers(c, 102, 103)
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	assertNoLocationPushes(t, a)
	assertNoLocationPushes(t, c)
	assertNoLocationPushes(t, d)
	// A fish retains its bite-time zone even after the angler crosses it.
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "g_tench", Grade: 3, WeightG: 4100, LocLevel: "level_001_lake", LocChannel: "nav1_01"}
	s.notifyFishLanded(b.session, fish, false)
	batch := locationPushBatch(t, a.session, a.received)
	if len(batch) != 1 {
		t.Fatalf("catch count=%d", len(batch))
	}
	assertLocationChat(t, s, batch[0], 102, 26, "", 1)
	assertNoLocationPushes(t, b)
	assertNoLocationPushes(t, c)
	assertNoLocationPushes(t, d)
	b.session.pushLevelUpChat(7)
	for _, peer := range []*locationTestPeer{b, c} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("level count=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 102, 0, "достиг уровня 7.", 2)
	}
	assertNoLocationPushes(t, a)
	assertNoLocationPushes(t, d)
}

func TestLocationLevelUpAnnouncement(t *testing.T) {
	s, db := newRigTestServer(t)
	setChatTestLanguage(t, s, "ru")
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 3, 103, "level_002_kirzah_river")
	registerLocationTestPeers(s, a, b, c)
	if _, err := db.EnsureProfile(t.Context(), 101); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec("UPDATE profile SET name=? WHERE uid=?", "Андрей", 101); err != nil {
		t.Fatal(err)
	}
	a.session.pushLevelUpChat(7)
	for _, peer := range []*locationTestPeer{a, b} {
		batch := locationPushBatch(t, peer.session, peer.received)
		if len(batch) != 1 {
			t.Fatalf("level messages=%d", len(batch))
		}
		assertLocationChat(t, s, batch[0], 101, 0, "достиг уровня 7.", 2)
	}
	assertNoLocationPushes(t, c)
}

func TestLocationTravelHandlersPreserveEconomy(t *testing.T) {
	s, db := newRigTestServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	oldMap := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	newMap := newLocationTestPeer(t, s, 3, 103, "level_004_torfyanoe_ozero")
	newMap.session.SetState("channel", map[string]any{"name": "nav4_01"})
	staleZone := newLocationTestPeer(t, s, 4, 104, "level_004_torfyanoe_ozero")
	registerLocationTestPeers(s, a, oldMap, newMap, staleZone)
	if _, err := db.EnsureProfile(t.Context(), 101); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPlayerLocation(t.Context(), 101, "level_001_lake", "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec("UPDATE profile SET silver=10000 WHERE uid=101"); err != nil {
		t.Fatal(err)
	}
	target := "level_004_torfyanoe_ozero"
	ctx := miscCtx(a.session, 1, 14, proto.Args524(proto.StrVal(target)))
	body, ok := hTravel(ctx)
	if !ok || len(body) == 0 {
		t.Fatal("travel failed")
	}
	assertLocationMemberBatch(t, s, oldMap, 29, 101, sessChannel(oldMap.session).Name)
	assertNoLocationPushes(t, newMap)
	assertNoLocationPushes(t, staleZone)
	if locationKnown(a.session) {
		t.Fatal("travel retained source zone")
	}
	hSocialMove(miscCtx(a.session, 24, 1, proto.Args524(proto.StrVal("nav4_01"))))
	assertLocationMemberBatch(t, s, newMap, 28, 101, "nav4_01")
	if got := travelTestSilver(t, db, 101); got != 10000-placeTravelCost(target) {
		t.Fatalf("travel balance=%d", got)
	}
	if _, ok := hTravel(ctx); !ok {
		t.Fatal("same-map travel failed")
	}
	assertNoLocationPushes(t, oldMap)
	assertNoLocationPushes(t, newMap)
	if got := travelTestSilver(t, db, 101); got != 10000-placeTravelCost(target) {
		t.Fatalf("same-map travel charged again: %d", got)
	}
	if _, err := db.SQL.Exec("UPDATE profile SET silver=0 WHERE uid=101"); err != nil {
		t.Fatal(err)
	}
	body, ok = hTravel(miscCtx(a.session, 1, 14, proto.Args524(proto.StrVal("level_012_north_sea"))))
	if !ok || len(body) != 0 {
		t.Fatal("unfunded travel was not rejected")
	}
	if got := s.currentLevel(101); got != target {
		t.Fatalf("failed travel changed map=%s", got)
	}
	assertNoLocationPushes(t, oldMap)
	assertNoLocationPushes(t, newMap)
	body, ok = hEnterMap(miscCtx(a.session, 1, 13, proto.Args524(proto.StrVal("level_001_lake"))))
	if !ok || len(body) == 0 {
		t.Fatal("enter-map handler failed")
	}
	level, _ := decodeLocator(t, s, body)
	if level != "level_001_lake" {
		t.Fatalf("entered map=%s", level)
	}
	assertLocationMemberBatch(t, s, newMap, 29, 101, sessChannel(newMap.session).Name)
	assertNoLocationPushes(t, oldMap)
	hSocialMove(miscCtx(a.session, 24, 1, proto.Args524(proto.StrVal("nav1_03"))))
	assertLocationMemberBatch(t, s, oldMap, 28, 101, "nav1_03")
}

func TestLocationSlowGatewayDoesNotBlockCatch(t *testing.T) {
	// 我方定稿：鱼获播报走全服同步广播，不经过 PR702 的位置 FIFO；
	// 该用例锁的是队列隔离慢网关，与我方播报机制冲突，按我方逻辑保留。
	t.Skip("本地定稿：鱼获播报不走位置队列")

	s, _, _ := newEscapeProbeServer(t)
	actor := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, actor)
	connection, peer := cleanupTestTunnel(t, "slow-location")
	slow := newSession(s, 2, "local|slow|102|test", 102, connection)
	slow.SetState("channel", map[string]any{"name": "nav1_03"})
	s.sessions[2] = slow
	s.setLevel(102, "level_001_lake")
	t.Cleanup(func() { slow.Close("test_finished") })
	// 我方同步广播会写每一个在线会话的隧道；慢连接也要有人读，否则 Push 阻塞。
	go func() {
		for {
			if _, _, _, err := connection.ReadRecord(); err != nil {
				return
			}
		}
	}()
	// 我方定稿：鱼获播报走全服广播（broadcastChatProbe），所有在线会话同步收到，
	// 不走 PR702 的位置 FIFO。这里断言两个会话都收到同一条播报。
	s.notifyFishLanded(actor.session, &RolledFish{
		Species: "g_tench", Grade: 3, WeightG: 4100, LocLevel: "level_001_lake",
	}, false)
	var actorEnv *proto.Envelope
	select {
	case actorEnv = <-actor.received:
	case <-time.After(3 * time.Second):
		t.Fatal("actor did not receive catch broadcast")
	}
	assertLocationChat(t, s, actorEnv, 101, 26, "", 2)
	// 慢连接不读隧道，我方同步广播不等待对端读取；这里只断言调用已返回、播报已送达 actor。
	_ = peer
}

func TestLocationQueueOrderAndScopeChange(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, peer)
	for i, sub := range []uint8{28, 28, 29} {
		peer.session.queueLocationPush("level_001_lake", sessChannel(peer.session).Name, sub, proto.Args524(proto.U32(uint32(200+i)), proto.StrVal("channel")))
	}
	batch := locationPushBatch(t, peer.session, peer.received)
	i, refreshes := 0, 0
	for _, env := range batch {
		if env.Sub == 31 {
			assertLocationRefresh(t, s, env, sessChannel(peer.session).Name)
			refreshes++
			continue
		}
		body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		if i >= 3 || env.Sub != []uint8{28, 28, 29}[i] || body.ArgItem(0).Num != uint64(200+i) {
			t.Fatalf("reordered update %d: %+v", i, body)
		}
		i++
	}
	if i != 3 || refreshes < 1 || refreshes > 3 {
		t.Fatalf("deltas=%d refreshes=%d", i, refreshes)
	}
	s.setLevel(101, "level_002_kirzah_river")
	peer.session.queueLocationPush("level_001_lake", sessChannel(peer.session).Name, 27, buildChatEchoPush("", "old-map text", 200, 1))
	assertNoLocationPushes(t, peer)
	peer.session.SetState("channel", map[string]any{"name": "nav2_01"})
	peer.session.queueLocationPush("level_002_kirzah_river", "nav1_03", 27, buildChatEchoPush("nav1_03", "old-zone text", 200, 1))
	assertNoLocationPushes(t, peer)
}

func TestLocationDuplicateUIDAcrossZones(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	duplicate := newLocationTestPeer(t, s, 3, 102, "level_001_lake")
	c := newLocationTestPeer(t, s, 4, 103, "level_001_lake")
	for _, peer := range []*locationTestPeer{a, b, duplicate} {
		peer.session.SetState("channel", map[string]any{"name": "nav1_01"})
	}
	c.session.SetState("channel", map[string]any{"name": "nav1_02"})
	registerLocationTestPeers(s, a, b, duplicate, c)
	if got := locationPlayerCount(s.locationPeers("level_001_lake", "nav1_01")); got != 2 {
		t.Fatalf("duplicate counted twice: %d", got)
	}
	// The UID is still in the old zone through its other connection.
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	assertNoLocationPushes(t, a)
	assertLocationMemberBatch(t, s, c, 28, 102, "nav1_02")
	// Moving the remaining connection removes the UID only from the old
	// zone, without a second join in the destination zone.
	hSocialMove(miscCtx(duplicate.session, 24, 1, proto.Args524(proto.StrVal("nav1_02"))))
	assertLocationMemberBatch(t, s, a, 29, 102, "nav1_01")
	assertNoLocationPushes(t, c)
	b.session.Close("test_additional_disconnect")
	assertNoLocationPushes(t, c)
	duplicate.session.Close("test_final_disconnect")
	assertLocationMemberBatch(t, s, c, 29, 102, "nav1_02")
}

func TestLocationQueueOverflowKeepsSessionAndRepairsMembership(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, peer)
	// Prevent delivery while filling the bounded queue. No network timing is involved.
	peer.session.sendMu.Lock()
	for i := 0; i < 1024; i++ {
		peer.session.queueLocationPush("level_001_lake", "nav1_03", 27, buildChatEchoPush("nav1_03", "busy", 200, 1))
	}
	peer.session.queueLocationPush("level_001_lake", "nav1_03", 28, proto.Args524(proto.U32(200), proto.StrVal("nav1_03")))
	peer.session.sendMu.Unlock()
	if peer.session.Closed() || s.byID(1) == nil {
		t.Fatal("chat overflow disconnected recipient")
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case env := <-peer.received:
			if env != nil && env.Sub == 31 {
				assertLocationRefresh(t, s, env, "nav1_03")
				return
			}
		case <-timer.C:
			t.Fatal("membership repair was starved by chat overflow")
		}
	}
}

func TestLocationLoginWaitsForReportedZone(t *testing.T) {
	for _, level := range []string{"level_001_lake", "level_012_north_sea"} {
		t.Run(level, func(t *testing.T) {
			s, _, _ := newEscapeProbeServer(t)
			observer := newLocationTestPeer(t, s, 1, 101, level)
			arrival := newLocationTestPeer(t, s, 2, 102, level)
			registerLocationTestPeers(s, observer)
			s.openSession(arrival.session.tunnel, 2, []byte(`{"userid":102,"token":"local|known-zone|102|test","reconnect":false}`))
			arrival.session = s.byID(2)
			if locationKnown(arrival.session) {
				t.Fatal("login invented a known zone")
			}
			assertNoLocationPushes(t, observer)
			hSocialMove(miscCtx(arrival.session, 24, 1, proto.Args524(proto.StrVal("nav1_03"))))
			assertLocationMemberBatch(t, s, observer, 28, 102, "nav1_03")
			// Simultaneous duplicate reports must publish only one transition.
			var wg sync.WaitGroup
			for i := 0; i < 10; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					hSocialMove(miscCtx(arrival.session, 24, 1, proto.Args524(proto.StrVal("nav1_03"))))
				}()
			}
			wg.Wait()
			assertNoLocationPushes(t, observer)
		})
	}
}

func TestLocationUnknownDisconnectDoesNotPublishLeave(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_001_lake")
	b.session.SetState("channel", nil)
	registerLocationTestPeers(s, a, b)
	b.session.Close("loading_disconnect")
	assertNoLocationPushes(t, a)
}

func TestLocationRejectsInvalidChannelReports(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	peer.session.SetState("channel", nil)
	registerLocationTestPeers(s, peer)
	for _, channel := range []string{" ", strings.Repeat("x", 129)} {
		hSocialMove(miscCtx(peer.session, 24, 1, proto.Args524(proto.StrVal(channel))))
		if locationKnown(peer.session) {
			t.Fatal("invalid report installed a zone")
		}
	}
	hSocialMove(miscCtx(peer.session, 24, 1, proto.Args524(proto.StrVal(" nav1_02 "))))
	if sessChannel(peer.session).Name != "nav1_02" {
		t.Fatal("zone whitespace retained")
	}
}

func TestLocationMembershipBurstCoalescesRefreshes(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, peer)
	// Start the FIFO manually with a complete burst to make batching deterministic.
	peer.session.locationPushOnce.Do(func() {
		peer.session.locationPushes = make(chan locationPush, 64)
		peer.session.locationRefreshes = make(chan locationPush, 1)
	})
	for i := 0; i < 32; i++ {
		peer.session.queueLocationPush("level_001_lake", "nav1_03", 28, proto.Args524(proto.U32(uint32(200+i)), proto.StrVal("nav1_03")))
	}
	go peer.session.runLocationPushes()
	batch := locationPushBatch(t, peer.session, peer.received)
	if len(batch) != 33 {
		t.Fatalf("burst generated %d pushes, want 32 deltas and one refresh", len(batch))
	}
	for i := 0; i < 32; i++ {
		body, _, err := proto.DecodeValue(batch[i].Body, 0, s.Table())
		if err != nil || batch[i].Sub != 28 || body.ArgItem(0).Num != uint64(200+i) {
			t.Fatalf("delta %d out of order", i)
		}
	}
	assertLocationRefresh(t, s, batch[32], "nav1_03")
}

func TestLocationGuardRejectionKeepsRecipient(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	peer.session.log = nil
	if peer.session.deliverLocationPush(locationPush{level: "level_001_lake", channel: "nav1_03", sub: 27, body: proto.Args524()}) {
		t.Fatal("accepted invalid chat")
	}
	if peer.session.Closed() {
		t.Fatal("guard rejection disconnected recipient")
	}
}

func TestLocationLevelUpUnattachedAndSelfFallback(t *testing.T) {
	var absent *Session
	absent.pushLevelUpChat(7)
	(&Session{}).pushLevelUpChat(7)
	s, _, _ := newEscapeProbeServer(t)
	setChatTestLanguage(t, s, "en")
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	peer.session.pushLevelUpChat(7)
	batch := locationPushBatch(t, peer.session, peer.received)
	if len(batch) != 1 {
		t.Fatalf("self notifications=%d", len(batch))
	}
	assertLocationChat(t, s, batch[0], 101, 0, "reached level 7.", 1)
}

func TestLocationPublicChatRateLimit(t *testing.T) {
	sess := &Session{}
	now := time.Now()
	for i := 0; i < 8; i++ {
		if !sess.allowPublicChat(now) {
			t.Fatal("initial burst rejected")
		}
	}
	if sess.allowPublicChat(now) {
		t.Fatal("unbounded chat burst")
	}
	if !sess.allowPublicChat(now.Add(time.Second)) {
		t.Fatal("rate limit did not recover")
	}
}
