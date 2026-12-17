package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestItemReadTxSingleConnection(t *testing.T) {
	db := openMigratedTestDB(t)
	db.SQL.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	want := store.Item{
		GUID: "C1234567-89AB-4CDE-8123-456789ABCDEF", UID: 431, ItemID: "test_rod",
		NumericID: 8002, WireClass: "TestRod", TypeID: 33, Container: "backpack",
		Slot: 9, Qty: 4, BuyPrice: 259, FieldsJSON: `{"x": 1}`,
		Durability: 0.625, Workmanship: 0.875, CreatedTS: 1734567890.375,
	}
	if err := insertItemTx(ctx, tx, &want); err != nil {
		t.Fatal(err)
	}
	if got, err := getItemTx(ctx, tx, want.GUID); err != nil || got == nil || *got != want {
		t.Fatalf("uncommitted = %+v, %v, want %+v", got, err, want)
	}
	if got, err := getOwnedItemTx(ctx, tx, want.UID+1, want.GUID); got != nil || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong owner = %+v, %v", got, err)
	}
	want.FieldsJSON, want.Qty, want.Durability, want.Workmanship = `{"x": 2}`, 7, 0.25, 0.75
	want.RigGUID = "D1234567-89AB-4CDE-8123-456789ABCDEF"
	if err := db.UpdateItemFieldsTx(ctx, tx, want.GUID, want.FieldsJSON, want.Qty, want.Durability, want.Workmanship, want.RigGUID); err != nil {
		t.Fatal(err)
	}
	if got, err := getOwnedItemTx(ctx, tx, want.UID, want.GUID); err != nil || got == nil || *got != want {
		t.Fatalf("updated = %+v, %v, want %+v", got, err, want)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO item(guid,uid,container,created_ts) VALUES ('earlier',?,'rig',1)", want.UID); err != nil {
		t.Fatal(err)
	}
	items, err := listItemsTx(ctx, tx, want.UID, nil)
	if err != nil || len(items) != 2 || items[0].GUID != "earlier" || items[0] == items[1] || *items[1] != want {
		t.Fatalf("default containers = %+v, %v, want earlier then %+v", items, err, want)
	}
	if got, err := listItemsTx(ctx, tx, want.UID, []string{"house"}); got != nil || err != nil {
		t.Fatalf("empty house = %#v, %v", got, err)
	}
	if got, err := tradingInventory(ctx, tx, want.UID); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty trading inventory = %#v, %v", got, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ListRepairItems(ctx, want.UID); got != nil || err != nil {
		t.Fatalf("after rollback = %#v, %v", got, err)
	}
}
