package gameserver

import (
	"time"

	"rf4server/internal/proto"
)

func (s *Session) allowPublicChat(now time.Time) bool {
	s.chatRateMu.Lock()
	defer s.chatRateMu.Unlock()
	if now.Sub(s.chatRateAt) >= time.Second {
		s.chatRateAt, s.chatRateCount = now, 0
	}
	if s.chatRateCount >= 8 {
		return false
	}
	s.chatRateCount++
	return true
}

// Only an explicitly reported (or inherited) zone participates in membership.
func locationKnown(s *Session) bool {
	if s == nil {
		return false
	}
	v, _ := s.GetState("channel")
	m, _ := v.(map[string]any)
	name, _ := m["name"].(string)
	return name != ""
}

type locationPush struct {
	level   string
	channel string
	sub     uint8
	body    *proto.Value
}

// Location broadcasts never wait on another gateway's socket. Chat is lossy
// under backpressure; membership has a separate coalesced snapshot-repair slot.
func (s *Session) queueLocationPush(level, channel string, sub uint8, body *proto.Value) {
	if s.Closed() || s.tunnel == nil {
		return
	}
	s.locationPushOnce.Do(func() {
		s.locationPushes = make(chan locationPush, 64)
		s.locationRefreshes = make(chan locationPush, 1)
		go s.runLocationPushes()
	})
	select {
	case <-s.Done():
	case s.locationPushes <- locationPush{level: level, channel: channel, sub: sub, body: body}:
	default:
		if sub == 28 || sub == 29 {
			// A full snapshot repairs dropped deltas. Keep the latest scope in a
			// separate slot so chat cannot starve membership synchronization.
			s.locationRefreshMu.Lock()
			select {
			case <-s.locationRefreshes:
			default:
			}
			s.locationRefreshes <- locationPush{level: level, channel: channel, sub: 31, body: proto.Args524(proto.StrVal(channel))}
			s.locationRefreshMu.Unlock()
		} else if s.log != nil {
			s.log.Debug("location_chat_dropped", "reason", "queue_full")
		}
	}
}

// runLocationPushes owns delivery order and coalesces queued membership deltas
// into one channel refresh before the next ordinary message or batch boundary.
func (s *Session) runLocationPushes() {
	var refresh *locationPush
	flush := func() {
		if refresh != nil {
			s.deliverLocationPush(*refresh)
			refresh = nil
		}
	}
	for {
		var push locationPush
		select {
		case <-s.Done():
			return
		case push = <-s.locationPushes:
		case push = <-s.locationRefreshes:
		}
		// Bound each drain to the queue capacity. Flush before ordinary chat,
		// preserving delta-before-refresh order and FIFO markers.
		for i := 0; ; i++ {
			if s.Closed() {
				return
			}
			if push.sub != 28 && push.sub != 29 {
				flush()
			}
			if s.deliverLocationPush(push) && (push.sub == 28 || push.sub == 29) {
				r := locationPush{level: push.level, channel: push.channel, sub: 31, body: proto.Args524(proto.StrVal(push.channel))}
				refresh = &r
			}
			if i >= 63 {
				break
			}
			select {
			case push = <-s.locationPushes:
				continue
			default:
			}
			break
		}
		flush()
	}
}

// locationChannelKey 让位置频道与公聊频道共用同一套主频道归一口径：
// nav1_03 与 nav19_01[CN] 是同一逻辑频道，必须落到同一个位置桶。
func locationChannelKey(channel string) string {
	return normalizeChatChannelName(channel)
}

func (s *Session) deliverLocationPush(push locationPush) bool {
	if s.Srv == nil || s.Closed() || s.Srv.currentLevel(s.Userid) != push.level ||
		locationChannelKey(sessChannel(s).Name) != locationChannelKey(push.channel) {
		return false
	}
	if push.body == nil || checkPushArgsStrict(24, push.sub, push.body) != "" {
		return false
	}
	// Push owns socket failure handling. A contract rejection drops only the
	// invalid message; it must not disconnect an otherwise healthy recipient.
	return s.Push(24, push.sub, push.body) != 0
}

// notifyLocationMember uses the client's 24/28 (join) and 24/29 (leave)
// handlers. Their arguments are UID, channel ID, in that order. Unlike
// 24/27, these handlers require an exact channel ID match.
func (s *Server) notifyLocationMember(uid int64, level, channel string, joined bool) {
	if uid <= 0 || channel == "" {
		return
	}
	peers := s.locationPeers(level, channel)
	connections := 0
	for _, peer := range peers {
		if peer.Userid == uid {
			connections++
		}
	}
	// Closing an old connection must not remove the replacement connection
	// from other clients' lists.
	if (joined && connections == 0) || (!joined && connections != 0) {
		s.log.Debug("location_chat_membership_skipped", "member_uid", uid, "level", level,
			"channel", channel, "joined", joined, "remaining_connections", connections)
		return
	}
	sub := uint8(29)
	if joined {
		sub = 28
	}
	recipients := 0
	for _, peer := range peers {
		if peer.Userid != uid {
			recipients++
			peer.queueLocationPush(level, channel, sub, proto.Args524(proto.U32(uint32(uid)), proto.StrVal(channel)))
		}
	}
	s.log.Debug("location_chat_membership_enqueued", "member_uid", uid, "level", level,
		"channel", channel, "cmd", cmdKey(24, sub), "recipient_count", recipients)
}

func (s *Server) joinLocationChannel(sess *Session, level, channel string) {
	connections := 0
	peers := s.locationPeers(level, channel)
	for _, peer := range peers {
		if peer.Userid == sess.Userid {
			connections++
		}
	}
	if connections != 1 {
		return
	}
	for _, peer := range peers {
		if peer.Userid != sess.Userid {
			peer.queueLocationPush(level, channel, 28, proto.Args524(proto.U32(uint32(sess.Userid)), proto.StrVal(channel)))
		}
	}
}

func (s *Server) moveLocationMember(uid int64, oldLevel, newLevel string) {
	s.locationMu.Lock()
	defer s.locationMu.Unlock()
	oldLevel = s.currentLevel(uid)
	if oldLevel == newLevel {
		return
	}
	channels := make(map[string]bool)
	s.mu.Lock()
	for _, peer := range s.sessions {
		if peer != nil && peer.Userid == uid && !peer.Closed() && locationKnown(peer) {
			channels[sessChannel(peer).Name] = true
			peer.SetState("channel", nil)
		}
	}
	s.mu.Unlock()
	s.setLevel(uid, newLevel)
	for channel := range channels {
		s.notifyLocationMember(uid, oldLevel, channel, false)
	}
}

func locationPlayerCount(peers []*Session) uint32 {
	seen := make(map[int64]bool, len(peers))
	for _, peer := range peers {
		seen[peer.Userid] = true
	}
	return uint32(len(seen))
}

// locationPeers snapshots live connections before resolving locations or sending.
func (s *Server) locationPeers(level, channel string) []*Session {
	s.mu.Lock()
	all := make([]*Session, 0, len(s.sessions))
	for _, peer := range s.sessions {
		all = append(all, peer)
	}
	s.mu.Unlock()
	peers := make([]*Session, 0, len(all))
	for _, peer := range all {
		if peer != nil && !peer.Closed() && peer.Userid > 0 && locationKnown(peer) && s.currentLevel(peer.Userid) == level &&
			locationChannelKey(sessChannel(peer).Name) == locationChannelKey(channel) {
			peers = append(peers, peer)
		}
	}
	return peers
}
