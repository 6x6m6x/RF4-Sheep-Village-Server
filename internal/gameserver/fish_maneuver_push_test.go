package gameserver

import (
	"testing"
	"time"
)

// 从指定鱼咬钩一直走到隧道对端，确认本杆鳗鱼的翻滚没有在推送时丢失。
func TestFishManeuversBitePush(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	conn, peer := cleanupTestTunnel(t, "fight-maneuvers")
	sess := registerBiteTestSession(t, s, 801, conn)
	received := receiveTestPush(peer, 14, 14)
	const rod = "11111111111111111111111111111111"
	want := RolledFish{FishGUID: newFishGUID(), HookGUID: "22222222222222222222222222222222",
		Species: "eel", Grade: 2, WeightG: 1275, LengthM: .81}
	fish := want
	st := s.stateFor(sess.Userid)
	st.mu.Lock()
	st.GearGuid, st.CastActive, st.InWater = rod, true, true
	st.CastTs, st.Armed = time.Now().Add(-time.Minute), &fish
	st.mu.Unlock()

	s.onBiteTimer(sess.Userid)
	st.mu.Lock()
	sent := st.PushSent && st.Pending == &fish && fish.GearGUID == rod
	st.cancelBiteTimerLocked()
	st.cancelPendingTimerLocked()
	st.mu.Unlock()
	if !sent {
		t.Fatal("未推送本杆指定的鳗鱼")
	}

	var body []byte
	select {
	case env := <-received:
		if env == nil {
			t.Fatal("隧道未收到 14/14")
		}
		body = env.Body
	case <-time.After(time.Second):
		t.Fatal("等待 14/14 超时")
	}
	args := decodeTreeValue(t, s, body)
	if args.ArgCodeStr() != "524" || args.ArgCount() != 2 || args.ArgItem(0) == nil || args.ArgItem(0).Hex != rod {
		t.Fatal("14/14 钓组或参数错误")
	}
	obj := args.ArgItem(1)
	weight, species := obj.Field(4), obj.Field(1)
	if obj.Field(0).Hex != want.FishGUID || obj.Field(23).Hex != want.HookGUID ||
		species.StrOr() != want.Species || weight.U32() != uint32(want.WeightG) {
		t.Fatal("14/14 鱼实例、鱼钩、鱼种或重量与本杆不符")
	}
	curves := obj.Field(21).Val
	if curves.ArgCodeStr() != "27" {
		t.Fatal("14/14 缺少搏鱼动作表")
	}
	var opening int
	var roll, dash float64
	for _, row := range curves.Items {
		id, priority, limit := row.Field(0), row.Field(15), row.Field(16)
		if id.U32() == 305 && priority.U32() == 100 && limit.U32() == 1 && f32At(row, 1) > 0 {
			opening++
		}
		if priority.U32() == 0 && limit.U32() == 0 {
			switch id.U32() {
			case 304:
				dash += f32At(row, 1)
			case 305:
				roll += f32At(row, 1)
			}
		}
	}
	if opening != 1 || dash <= 0 || roll <= dash {
		t.Fatalf("鳗鱼应以一次翻滚开场，常规翻滚多于横切，开场=%d 翻滚=%g 横切=%g", opening, roll, dash)
	}
}
