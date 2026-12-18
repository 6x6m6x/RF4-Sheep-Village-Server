package gameserver

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"rf4server/internal/proto"
)

// 通过正式装配入口生成投影、父引用和从来源堆拆出的饵料。
func seedSnapshotRig(t testing.TB, s *Server) {
	t.Helper()
	const uid = 1000001
	ctx := t.Context()
	rod, err := s.CreateItem(ctx, uid, "feeder_10126_FD390", "backpack", 1)
	if err != nil || !s.rigSetType(ctx, uid, rod.GUID, 12) {
		t.Fatalf("创建钓组失败: %v", err)
	}
	for _, part := range []struct {
		id    string
		extra int64
	}{
		{"spin_5184", 0}, {"mono_15097", 0}, {"c_hook_20712", 250}, {"worm_01", 350},
	} {
		row, err := s.CreateItem(ctx, uid, part.id, "backpack", 3)
		if err != nil {
			t.Fatal(err)
		}
		r := s.rigSetComponent(ctx, uid, rod.GUID, 0, row.GUID, part.extra, rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: part.id == "worm_01"})
		if r.Rejected || r.MountedGUID == "" {
			t.Fatalf("装配 %s 失败: %+v", part.id, r)
		}
	}
}

func BenchmarkInventorySnapshot(b *testing.B) {
	for _, tc := range []struct {
		name  string
		count int
	}{
		{"backpack", 100}, {"rig", 100}, {"split", 100}, {"full", 100}, {"details", 100}, {"complex", 0}, {"backpack", 1000}, {"backpack", 5000},
	} {
		b.Run(fmt.Sprintf("%s/%d", tc.name, tc.count), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "inventory.db")
			seedTestDBFile(b, path, testDBRigStatic)
			s, db := preparedRigServer(openStaticDBAtPath(b, path), "rig")
			ctx := dynamicTestCtx(s, nil)
			ids := make([]string, tc.count)
			for i := range ids {
				container := "backpack"
				if tc.name == "rig" || (tc.name != "backpack" && i%2 == 1) {
					container = "rig"
				}
				id := fmt.Sprintf("%032x", i+1)
				row, err := s.prepareNewItem(b.Context(), ctx.Sess.Userid, "worm_01", container, 3, id)
				if err != nil {
					b.Fatal(err)
				}
				if err := db.InsertItem(b.Context(), row); err != nil {
					b.Fatal(err)
				}
				ids[i] = id
			}
			var run Handler = hRigSyncBackpack
			switch tc.name {
			case "rig":
				run = hRigSyncRig
			case "complex", "full":
				if tc.name == "complex" {
					seedSnapshotRig(b, s)
				}
				run = hDynamicRigSnapshot
			case "details":
				ctx = nativeInventoryCtx(s, containerBackpack, proto.GuidArr(ids))
				run = hItemDetails
			}
			body, ok := run(ctx)
			v, n, err := proto.DecodeValue(body, 0, s.Table())
			if !ok || err != nil || n != len(body) {
				b.Fatalf("快照无效: %v", err)
			}
			count := v.ArgCount()
			if tc.name != "details" {
				if v.TypeID != 800 {
					b.Fatalf("快照类型=%d", v.TypeID)
				}
				count = rigSeg(v, 0).ArgCount() + rigSeg(v, 1).ArgCount()
			}
			if tc.name == "complex" {
				if count != 6 {
					b.Fatalf("装配件缺失: %d", count)
				}
			} else if count != tc.count {
				b.Fatalf("返回 %d 件，期望 %d", count, tc.count)
			}
			before := db.SQL.Stats().WaitCount
			for b.Loop() {
				got, ok := run(ctx)
				if !ok || len(got) != len(body) {
					b.Fatalf("快照长度变化 %d → %d", len(body), len(got))
				}
			}
			b.ReportMetric(float64(db.SQL.Stats().WaitCount-before)/float64(b.N), "waits/op")
		})
	}
}

// 两份独立的玩家库从同一个已关闭的 WAL 库复制。参考实现只走旧的逐件读取。
func TestInventorySnapshotBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.db")
	seedTestDBFile(t, path, testDBRigStatic)
	source, db := preparedRigServer(openStaticDBAtPath(t, path), "rig")
	const uid = 1000001
	seedSnapshotRig(t, source)
	for _, id := range []string{"distiller", "feedcompleted", "feeder_10126_FD390"} {
		economyTestItem(t, source, uid, id, "backpack", 2)
	}
	splitExec(t, db, "UPDATE item SET slot=1, created_ts=2 WHERE uid=?", uid)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	clone := func() *Server {
		p := filepath.Join(t.TempDir(), "copy.db")
		if err := copyTestDBFile(path, p); err != nil {
			t.Fatal(err)
		}
		s, _ := preparedRigServer(openStaticDBAtPath(t, p), "rig")
		return s
	}
	ref, s := clone(), clone()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	old := func(names ...string) (*proto.Value, []string) {
		ids, err := ref.DB.ItemGUIDsByContainers(ctx, uid, names)
		if err != nil {
			t.Fatal(err)
		}
		list := proto.Args(proto.S("61"))
		for _, id := range ids {
			it := mustItem(t, ref.DB, id)
			tree, err := ref.ItemToTree(ctx, it)
			if err != nil {
				t.Fatalf("参考实例 %s: %v", it.ItemID, err)
			}
			list.Items = append(list.Items, tree)
		}
		return list, ids
	}
	encode := func(v *proto.Value) []byte {
		b, err := proto.EncodeValue(v, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	bp, _ := old("backpack")
	rig, ids := old("rig")
	all, _ := old("backpack", "rig")
	removed := &rigDetachResult{DeletedGUID: "1234567890abcdef1234567890abcdef"}
	before := splitState(t, s.DB)
	c := dynamicTestCtx(s, nil)
	stats := s.DB.SQL.Stats()
	for range 3 {
		for _, tc := range []struct {
			name string
			run  Handler
			want *proto.Value
		}{
			{"3/30", hRigSyncBackpack, build800(bp, rig, proto.Null())},
			{"25/1", hWorldSnapshot, build800(bp, rig, proto.Null())},
			{"3/31", hRigSyncRig, build800(proto.Null(), rig, proto.GuidArr(ids))},
			{"13/6", hDynamicRigSnapshot, build800(all, proto.Null(), proto.Null())},
		} {
			got, ok := tc.run(c)
			if !ok || !bytes.Equal(got, encode(tc.want)) {
				t.Fatalf("%s 快照与逐件读取不符", tc.name)
			}
		}
		want := build800(all, proto.Args(proto.S("61")), proto.GuidArr([]string{removed.DeletedGUID}))
		if !bytes.Equal(encode(s.buildRigSnapshotFull(ctx, uid, removed)), encode(want)) {
			t.Fatal("拆卸后的联合快照变化")
		}
	}
	if after := s.DB.SQL.Stats(); ctx.Err() != nil || after.MaxOpenConnections != 1 || after.InUse != 0 || after.WaitCount != stats.WaitCount {
		t.Fatalf("单连接刷新异常: %+v, %v", after, ctx.Err())
	}
	if splitState(t, s.DB) != before {
		t.Fatal("快照改变了物品或装配")
	}
}

func TestInventoryUnknownWireClass(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	c := dynamicTestCtx(s, nil)
	row := economyTestItem(t, s, c.Sess.Userid, "worm_01", "rig", 1)
	splitExec(t, db, "UPDATE item SET wire_class='unknown' WHERE guid=?", row.GUID)
	if !bytes.Equal(s.rigFullSnapshotBody(c), emptyArgsBody()) || !bytes.Equal(s.rigSnapshot800(c), emptyArgsBody()) {
		t.Fatal("未知类含非空字段时，快照编码应失败并回空 args")
	}
	for _, h := range []Handler{hRigSyncBackpack, hRigSyncRig, hItemDetails} {
		body, ok := h(nativeInventoryCtx(s, containerBackpack, proto.GuidArr([]string{row.GUID})))
		if ok || body != nil {
			t.Fatal("未知类编码失败应返回 nil, false")
		}
	}
}

func TestInventoryDetailsOrder(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	const uid = 1000001
	a := economyTestItem(t, s, uid, "worm_01", "backpack", 3).GUID
	b := economyTestItem(t, s, uid, "distiller", "rig", 1).GUID
	bad := economyTestItem(t, s, uid, "worm_01", "rig", 2).GUID
	splitExec(t, db, "UPDATE item SET numeric_id='bad' WHERE guid=?", bad)
	house := economyTestItem(t, s, uid, "worm_01", "house", 1).GUID
	other := economyTestItem(t, s, uid+1, "worm_01", "rig", 1).GUID
	ids := []string{b, house, bad, other, a, b}
	for len(ids) < 1000 {
		ids = append(ids, zeroGUID)
	}
	ids = append(ids, a)
	for _, tc := range []struct{ ids, want []string }{{nil, nil}, {ids, []string{b, a, b, a}}} {
		body, ok := hItemDetails(nativeInventoryCtx(s, containerBackpack, proto.GuidArr(tc.ids)))
		v, n, err := proto.DecodeValue(body, 0, s.Table())
		if err != nil || !ok || n != len(body) {
			t.Fatalf("4/5: %v", err)
		}
		checkContainerItems(t, s, v, tc.want)
	}
}

// 多个会话与写入共用单连接。联合快照对移动中的物品只能看到一份。
func TestInventorySnapshotConcurrent(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	const uid = 1000001
	moving := economyTestItem(t, s, uid, "mono_15097", "backpack", 1)
	other := economyTestItem(t, s, uid+1, "mono_15097", "rig", 1)
	extra, err := s.prepareNewItem(t.Context(), uid, "worm_01", "backpack", 2, NewItemGUID())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, player := range []int64{uid, uid, uid + 1} {
		wg.Go(func() {
			c := dynamicTestCtx(s, nil)
			c.Sess.ID = uint64(i + 1)
			c.Sess.Userid = player
			<-start
			for range 16 {
				body, ok := hDynamicRigSnapshot(c)
				snap, n, err := proto.DecodeValue(body, 0, s.Table())
				if !ok || err != nil || n != len(body) || snap.TypeID != 800 {
					t.Errorf("联合快照异常: %v", err)
					return
				}
				var seen int
				for _, tree := range rigSeg(snap, 0).Items {
					id := treeRootGUID(tree)
					switch {
					case player == uid && id == extra.GUID:
						continue
					case player == uid && id == moving.GUID, player == uid+1 && id == other.GUID:
						seen++
					default:
						t.Errorf("玩家 %d 的快照混入 %s", player, id)
						return
					}
				}
				if seen != 1 {
					t.Errorf("玩家 %d 的常驻物品出现 %d 次", player, seen)
					return
				}
			}
		})
	}
	close(start)
	for range 12 {
		if err := db.InsertItem(ctx, extra); err != nil {
			t.Error(err)
			break
		}
		if _, err := db.SQL.ExecContext(ctx, `UPDATE item SET container=CASE container WHEN 'backpack' THEN 'rig' ELSE 'backpack' END,
            durability=1.5-durability WHERE guid=?`, moving.GUID); err != nil {
			t.Error(err)
			break
		}
		if _, err := db.SQL.ExecContext(ctx, "DELETE FROM item WHERE guid=?", extra.GUID); err != nil {
			t.Error(err)
			break
		}
	}
	wg.Wait()
	if err := db.SQL.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
}
