package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestRodSwapRefreshesReturnedStack(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	for _, tc := range []struct {
		old, next string
		slot      int64
	}{
		{"crn_cb_bfc", "worm_01", 350},
		{"dip_op_s", "dip_op_c", 450},
		{"crn_cb_bfc", "crn_cb_bfc", 350},
	} {
		t.Run(tc.old+"-"+tc.next, func(t *testing.T) {
			rod := baitTestRod(t, s)
			if tc.next == "worm_01" {
				if !s.rigSetType(ctx, 1000001, rod, 26) {
					t.Fatal("切换浮饵钓组失败")
				}
				saveMountTypeForTest(t, s, rod, 1024) // 双颗人造玉米
			}
			mountHookForBaitTest(t, s, rod, 0)
			src, child := baitTestMount(t, s, rod, tc.old, 288, tc.slot)
			if tc.next == "worm_01" {
				if mounted, err := db.GetItemByGUID(ctx, child); err != nil || mounted == nil || mounted.Qty != 2 {
					t.Fatal("应拆出两颗人造玉米")
				}
			}
			next := src
			want := int64(288)
			if tc.old != tc.next {
				item, err := s.CreateItem(ctx, 1000001, tc.next, "backpack", 100)
				if err != nil {
					t.Fatal(err)
				}
				s.setStackCount(ctx, item, 100)
				next = item.GUID
			} else {
				want--
			}
			sess, gc := newTunnelProbe(t, s)
			sess.Userid = 1000001
			req := proto.Args524(proto.U32(0), proto.Guid(rod), proto.U32(0), proto.Guid(next), proto.U32(uint32(tc.slot)))
			c := &Ctx{Sess: sess, Main: 17, Sub: 2, Tree: rigRequestTree(t, req), ExpectResponse: true, Log: logging.Discard()}
			body, ok := hRodSetComp(c)
			if !ok {
				t.Fatal("换饵失败")
			}
			snap, _, err := proto.DecodeValue(body, 0, s.Table())
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, tree := range snap.Fields[1].Val.Items {
				if treeRootGUID(tree) == src {
					count++
					if qty := int64(u64Of(tree.Fields[stackQtyFieldIdx(tree.Class)].Num)); qty != want {
						t.Fatalf("换饵快照数量 = %d，期望 %d", qty, want)
					}
				}
			}
			if count != 1 {
				t.Fatalf("换饵快照中来源堆出现 %d 次", count)
			}
			row, err := db.GetItemByGUID(ctx, src)
			if err != nil || row == nil || row.Qty != want {
				t.Fatalf("来源堆应剩 %d，实得 %+v，err=%v", want, row, err)
			}
			if old, _ := db.GetItemByGUID(ctx, child); old != nil {
				t.Fatal("旧挂载仍存在")
			}
			seen := false
			for _, send := range c.afterResponse {
				send()
				remove := awaitPushEnvelope(t, gc)
				add := awaitPushEnvelope(t, gc)
				if remove.Main != 4 || remove.Sub != 21 || add.Main != 4 || add.Sub != 22 {
					t.Fatal("预期 4/21、4/22 刷新来源堆")
				}
				trees, _, err := proto.DecodeValue(add.Body, 0, s.Table())
				if err != nil {
					t.Fatal(err)
				}
				for _, tree := range trees.Items {
					if treeRootGUID(tree) != src {
						continue
					}
					qty := int64(u64Of(tree.Fields[stackQtyFieldIdx(tree.Class)].Num))
					if seen || qty != want {
						t.Fatalf("来源堆重复刷新或数量错误，got=%d want=%d", qty, want)
					}
					seen = true
				}
			}
			if !seen {
				t.Fatal("未刷新旧饵来源堆")
			}
		})
	}
}
