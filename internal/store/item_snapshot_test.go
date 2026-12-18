package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func seedSnapshotItems(t testing.TB, db *DB, n int) {
	t.Helper()
	// 倒序插入，保留 slot、created_ts 同值与较大的 fields_json。
	if _, err := db.SQL.ExecContext(t.Context(), `WITH RECURSIVE ids(i) AS (
        SELECT ? WHERE ? > 0 UNION ALL SELECT i-1 FROM ids WHERE i>1
    ) INSERT INTO item(guid,uid,container,slot,created_ts,wire_class,fields_json)
    SELECT printf('%032x',i),731,'backpack',i%4,i%7,
        CASE i%2 WHEN 0 THEN 'kbnbcppjkaf' ELSE 'cnolibojkao' END,
        CASE i%10 WHEN 0 THEN ? ELSE '[]' END FROM ids`, n, n, `["`+strings.Repeat("x", 8192)+`"]`); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkContainerItems(b *testing.B) {
	for _, n := range []int{0, 1, 10, 100, 500, 1000, 5000} {
		db := openMigratedTestDB(b)
		seedSnapshotItems(b, db, n)
		containers := []string{"backpack"}
		b.Run(fmt.Sprintf("legacy/%d", n), func(b *testing.B) {
			ctx := b.Context()
			for b.Loop() {
				ids, err := db.ItemGUIDsByContainers(ctx, 731, containers)
				if err != nil || len(ids) != n {
					b.Fatalf("guids=%d, err=%v", len(ids), err)
				}
				for _, id := range ids {
					if _, err := db.GetItemByGUID(ctx, id); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
		b.Run(fmt.Sprintf("batch/%d", n), func(b *testing.B) {
			ctx := b.Context()
			for b.Loop() {
				items, ids, err := db.ListSnapshotItems(ctx, 731, containers)
				if err != nil || len(items) != n || len(ids) != n {
					b.Fatalf("items=%d guids=%d err=%v", len(items), len(ids), err)
				}
			}
		})
	}
}
func TestSnapshotItemsMatchPointReads(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	const uid = 731
	check := func(n int, names ...string) {
		t.Helper()
		want, err := db.ItemGUIDsByContainers(ctx, uid, names)
		if err != nil || len(want) != n {
			t.Fatalf("GUID 列表长度=%d，期望 %d: %v", len(want), n, err)
		}
		rows, ids, err := db.ListSnapshotItems(ctx, uid, names)
		if err != nil || !slices.Equal(ids, want) || len(rows) != n {
			t.Fatalf("容器 %v 顺序或数量不符: %d/%d, %v", names, len(rows), n, err)
		}
		for i, id := range want {
			row, err := db.GetItemByGUID(ctx, id)
			if err != nil || *row != *rows[i] {
				t.Fatalf("%v 第 %d 行与单查不符: %v", names, i, err)
			}
		}
	}
	check(0)
	check(0, "backpack")
	item := Item{
		GUID: "z", UID: uid, ItemID: "reel", NumericID: 71, WireClass: "reel", TypeID: 149,
		Container: "rig", Slot: 2, RigGUID: "parent", Qty: 4, BuyPrice: 99, FieldsJSON: "[]",
		Durability: 0.25, Workmanship: 0.875, CreatedTS: 0.125,
	}
	if err := db.InsertItem(ctx, &item); err != nil {
		t.Fatal(err)
	}
	check(1, "rig")
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO item(guid,uid,container,slot,created_ts,item_id) VALUES
        ('b',731,'backpack',2,0.125,'reel'),('a',731,'rig',2,0.125,'reel'),
        ('null',731,'backpack',2,NULL,NULL),('negative',731,'rig',2,-1,NULL),
        ('first',731,'rig',0,9,NULL),('other',732,'rig',2,0.125,'reel'),('house',731,'house',0,0,'reel')`); err != nil {
		t.Fatal(err)
	}
	check(6, "backpack", "rig")
	_, ids, err := db.ListSnapshotItems(ctx, uid, []string{"rig", "backpack"})
	if err != nil || !slices.Equal(ids, []string{"first", "null", "negative", "a", "b", "z"}) {
		t.Fatalf("跨容器排序=%v, %v", ids, err)
	}
	seedSnapshotItems(t, db, 1000)
	check(1002, "backpack")
	ids, err = db.ItemGUIDsByContainers(ctx, uid, []string{"backpack", "rig"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.ItemsByGUIDs(ctx, uid, append(ids, "z", "other", "missing"))
	if err != nil || len(got) != len(ids) || got["other"] != nil || got["missing"] != nil || got["z"] == nil || *got["z"] != item {
		t.Fatalf("分批读取异常: %d, %v", len(got), err)
	}
}

func TestSnapshotItemErrors(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	names := []string{"backpack"}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO item(guid,uid,slot,numeric_id) VALUES ('a',1,1,1),('b',1,2,'bad'),('c',1,3,3)`); err != nil {
		t.Fatal(err)
	}
	rows, ids, err := db.ListSnapshotItems(ctx, 1, names)
	if err == nil || !slices.Equal(ids, []string{"a", "b", "c"}) || len(rows) != 2 || rows[0].GUID != "a" || rows[1].GUID != "c" {
		t.Fatalf("坏行应只跳过实例: %+v %v %v", rows, ids, err)
	}
	got, err := db.ItemsByGUIDs(ctx, 1, ids)
	if err == nil || len(got) != 2 || got["b"] != nil {
		t.Fatalf("坏行处理错误: %v %v", got, err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, _, err := db.ListSnapshotItems(canceled, 1, names); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := db.ItemsByGUIDs(canceled, 1, ids); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// SQLite 在推进到第二行时溢出，必须返回 Rows.Err 和已读的第一行。
	q := "SELECT " + ItemCols + " FROM item WHERE guid='a' UNION ALL SELECT " + ItemCols + " FROM item WHERE guid='c' AND abs(-9223372036854775808)"
	if rows, _, err := readSnapshotItems(ctx, db.SQL, q, nil); err == nil || len(rows) != 1 {
		t.Fatalf("游标错误: %d %v", len(rows), err)
	}
	if _, err := db.SQL.ExecContext(ctx, "INSERT INTO item(guid,uid) VALUES(NULL,1)"); err != nil {
		t.Fatal(err)
	}
	if rows, ids, err := db.ListSnapshotItems(ctx, 1, names); err == nil || rows != nil || ids != nil {
		t.Fatal("无法读取 GUID 应与列表查询一样失败")
	}
	if err := db.SQL.PingContext(ctx); err != nil || db.SQL.Stats().InUse != 0 {
		t.Fatalf("连接未释放: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ListSnapshotItems(ctx, 1, names); err == nil {
		t.Fatal("关闭后查询未报错")
	}
	if _, err := db.ItemsByGUIDs(ctx, 1, ids); err == nil {
		t.Fatal("关闭后按 GUID 查询未报错")
	}
}
