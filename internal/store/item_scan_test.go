package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestItemReadMappingAndOrder(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := t.Context()
	const uid = 731
	full := Item{
		GUID: "A1111111-2222-4333-8444-555555555555", UID: uid,
		ItemID: "test_reel", NumericID: 9351, WireClass: "TestReel", TypeID: 81,
		Container: "backpack", Slot: 7, RigGUID: "B6666666-7777-4888-8999-AAAAAAAAAAAA",
		Qty: 13, BuyPrice: 247, FieldsJSON: `{ "label": "原样", "n": 3 }`,
		Durability: 0.375, Workmanship: 0.8125, CreatedTS: 1734567890.125,
	}
	if err := db.InsertItem(ctx, &full); err != nil {
		t.Fatal(err)
	}
	// 省略可空列，直接读数据库的 NULL，避免写入方法将其转换为零值。
	if _, err := db.SQL.Exec(`INSERT INTO item(guid,uid,container,slot,durability,created_ts) VALUES
		('first',731,'backpack',7,0.25,NULL),
		('other',731,'rig',2,1,1734567891),
		('low',731,'backpack',1,1,1734567891),
		('foreign',732,'backpack',0,0.1,NULL)`); err != nil {
		t.Fatal(err)
	}
	first := Item{GUID: "first", UID: uid, Container: "backpack", Slot: 7, Qty: 1, Durability: 0.25, Workmanship: 1}
	low := Item{GUID: "low", UID: uid, Container: "backpack", Slot: 1, Qty: 1, Durability: 1, Workmanship: 1, CreatedTS: 1734567891}
	other := Item{GUID: "other", UID: uid, Container: "rig", Slot: 2, Qty: 1, Durability: 1, Workmanship: 1, CreatedTS: 1734567891}
	for _, want := range []Item{full, first} {
		if got, err := db.GetItemByGUID(ctx, want.GUID); err != nil || got == nil || *got != want {
			t.Fatalf("GetItemByGUID = %+v, %v, want %+v", got, err, want)
		}
	}
	check := func(got []*Item, err error, want ...Item) {
		t.Helper()
		if err != nil || len(got) != len(want) || (got == nil) != (want == nil) {
			t.Fatalf("items = %#v, %v, want %#v", got, err, want)
		}
		for i, it := range got {
			if it == nil || *it != want[i] {
				t.Fatalf("item[%d] = %+v, want %+v", i, it, want[i])
			}
		}
	}
	got, err := db.ListItemsByContainer(ctx, uid, "backpack")
	check(got, err, low, first, full)
	got, err = db.ListItemsByContainers(ctx, uid, []string{"rig", "backpack"})
	check(got, err, first, full, low, other)
	got, err = db.ListWornItems(ctx, uid, 0.375)
	check(got, err, first)
	got, err = db.ListWornItems(ctx, uid, 0.5)
	check(got, err, first, full)
	got, err = db.ListRepairItems(ctx, uid)
	check(got, err, first, full, low, other)
	got, err = db.ListItemsByContainer(ctx, uid, "")
	check(got, err)
	got, err = db.ListItemsByContainers(ctx, uid, nil)
	check(got, err)
	got, err = db.ListWornItems(ctx, uid, 0)
	check(got, err)
	got, err = db.ListRepairItems(ctx, 0)
	check(got, err)
}

func TestItemReadErrors(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := t.Context()
	if got, err := db.GetItemByGUID(ctx, "missing"); got != nil || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing = %+v, %v", got, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := db.ListRepairItems(canceled, 1); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled list = %+v, %v", got, err)
	}
	if got, err := db.GetItemByGUID(canceled, "missing"); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled row = %+v, %v", got, err)
	}
	if got, err := ScanItem(db.SQL.QueryRow("SELECT 1")); got != nil || err == nil {
		t.Fatalf("short row = %+v, %v", got, err)
	}
	if _, err := db.SQL.Exec("INSERT INTO item(guid,uid,slot,numeric_id) VALUES ('ok',1,1,2),('bad',1,2,'invalid')"); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ListItemsByContainer(ctx, 1, "backpack"); got != nil || err == nil {
		t.Fatalf("invalid numeric_id = %+v, %v", got, err)
	}
}
