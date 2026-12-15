package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestKeepnetTxParity(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first := KeepnetEntry{EchoGUID: "first", UID: 1, Species: "fish", NameZh: "鱼", WeightG: 250,
		LengthM: 0.3, Cat: 2, KeepLoc: "loc", KeepSpot: 3, KeepBait: "bait", KeepLevel: "level", TS: 1.5}
	last := KeepnetEntry{EchoGUID: "last", UID: 1, TS: 2}
	for _, e := range []KeepnetEntry{last, first} {
		if err := db.KeepnetInsert(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.KeepnetList(ctx, 1)
	if err != nil || len(list) != 2 || *list[0] != first || *list[1] != last {
		t.Fatalf("KeepnetList = %v, %v", list, err)
	}
	if got, err := db.KeepnetGet(ctx, 1, "first"); err != nil || got == nil || *got != first {
		t.Fatalf("KeepnetGet = %+v, %v", got, err)
	}
	if got, err := db.KeepnetGet(ctx, 2, "first"); got != nil || err != sql.ErrNoRows {
		t.Fatalf("foreign KeepnetGet = %+v, %v", got, err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if got, err := db.KeepnetListTx(ctx, tx, 1); err != nil || len(got) != 2 || *got[0] != first || *got[1] != last {
		t.Fatalf("KeepnetListTx = %v, %v", got, err)
	}
	if got, err := db.KeepnetGetTx(ctx, tx, 1, "first"); err != nil || got == nil || *got != first {
		t.Fatalf("KeepnetGetTx = %+v, %v", got, err)
	}
	if got, err := db.KeepnetGetTx(ctx, tx, 2, "first"); got != nil || err != sql.ErrNoRows {
		t.Fatalf("foreign KeepnetGetTx = %+v, %v", got, err)
	}
	if got, err := db.KeepnetListTx(ctx, tx, 2); got != nil || err != nil {
		t.Fatalf("empty KeepnetListTx = %v, %v", got, err)
	}
}

func TestItemTxParityAndRollback(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const guid = "item"
	if err := db.InsertItem(ctx, &Item{GUID: guid, UID: 1, Container: "backpack", Qty: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateItemFields(ctx, guid, "{}", 3, 0.5, 0.7, "rig"); err != nil {
		t.Fatal(err)
	}
	before, err := db.GetItemByGUID(ctx, guid)
	if err != nil || before.FieldsJSON != "{}" || before.Qty != 3 || before.Durability != 0.5 || before.Workmanship != 0.7 || before.RigGUID != "rig" {
		t.Fatalf("GetItemByGUID = %+v, %v", before, err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if got, err := db.GetItemByGUIDTx(ctx, tx, guid); err != nil || *got != *before {
		t.Fatalf("GetItemByGUIDTx = %+v, %v", got, err)
	}
	if err := db.UpdateItemFieldsTx(ctx, tx, guid, "[]", 4, 0.6, 0.8, ""); err != nil {
		t.Fatal(err)
	}
	want := *before
	want.FieldsJSON, want.Qty, want.Durability, want.Workmanship, want.RigGUID = "[]", 4, 0.6, 0.8, ""
	if got, err := db.GetItemByGUIDTx(ctx, tx, guid); err != nil || *got != want {
		t.Fatalf("updated item = %+v, %v", got, err)
	}
	var rig sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT rig_guid FROM item WHERE guid=?", guid).Scan(&rig); err != nil || rig.Valid {
		t.Fatalf("rig_guid = %v, %v", rig, err)
	}
	if err := db.DeleteItemCascadeTx(ctx, tx, guid); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetItemByGUIDTx(ctx, tx, guid); got != nil || err != sql.ErrNoRows {
		t.Fatalf("deleted item = %+v, %v", got, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetItemByGUID(ctx, guid); err != nil || *got != *before {
		t.Fatalf("rolled back item = %+v, %v", got, err)
	}
	if err := db.DeleteItemCascade(ctx, guid); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetItemByGUID(ctx, guid); got != nil || err != sql.ErrNoRows {
		t.Fatalf("deleted item = %+v, %v", got, err)
	}
}

func TestKeepnetDeleteRollsBackBatch(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := t.Context()
	for _, guid := range []string{"first", "last"} {
		if err := db.KeepnetInsert(ctx, &KeepnetEntry{UID: 1, EchoGUID: guid}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_last BEFORE DELETE ON keepnet_items
		WHEN OLD.echo_guid='last' BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.KeepnetDelete(ctx, 1, []string{"first", "last"}); err == nil {
		t.Fatal("expected delete failure")
	}
	assertCount(t, db, "SELECT COUNT(*) FROM keepnet_items WHERE uid=1", 2)
	if err := db.KeepnetDelete(ctx, 1, []string{"first"}); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, "SELECT COUNT(*) FROM keepnet_items WHERE uid=1", 1)
}

func TestWithTxBoundaries(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := db.withTx(canceled, func(*sql.Tx) error {
		t.Fatal("callback ran after BeginTx failed")
		return nil
	}); err != context.Canceled {
		t.Fatalf("begin error = %v", err)
	}

	// 提前结束事务，使随后 Commit 返回可辨认的原始错误。
	if err := db.withTx(ctx, func(tx *sql.Tx) error { return tx.Rollback() }); err != sql.ErrTxDone {
		t.Fatalf("commit error = %v", err)
	}

	write := func(tx *sql.Tx) error {
		if err := db.QueuePushTx(ctx, tx, "{}"); err != nil {
			return err
		}
		return db.AuditLogWriteTx(ctx, tx, "admin", "test", "1", "detail")
	}
	if err := db.withTx(ctx, write); err != nil {
		t.Fatal(err)
	}
	fail := errors.New("abort")
	if err := db.withTx(ctx, func(tx *sql.Tx) error {
		if err := write(tx); err != nil {
			return err
		}
		return fail
	}); err != fail {
		t.Fatalf("callback error = %v", err)
	}
	func() {
		defer func() {
			if got := recover(); got != fail {
				t.Fatalf("panic = %v", got)
			}
		}()
		_ = db.withTx(ctx, func(tx *sql.Tx) error {
			if err := write(tx); err != nil {
				return err
			}
			panic(fail)
		})
	}()
	assertCount(t, db, "SELECT COUNT(*) FROM admin_queue WHERE payload='{}'", 1)
	assertCount(t, db, "SELECT COUNT(*) FROM audit_log WHERE action='test'", 1)
}
