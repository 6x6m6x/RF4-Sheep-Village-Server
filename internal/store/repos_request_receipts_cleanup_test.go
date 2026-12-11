package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupRequestReceiptsBatch(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	old := float64(time.Now().Add(-2*24*time.Hour).UnixMilli()) / 1000
	fresh := float64(time.Now().Add(-1*time.Hour).UnixMilli()) / 1000
	for i := 0; i < 3; i++ {
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO request_receipts
			(token_hash,main,sub,call_id,body_sha256,expect_response,status,created_at,updated_at)
			VALUES(?,4,8,?, ?,1,'completed',?,?)`,
			fmtHash("old", i), i, fmtHash("sha", i), old, old); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO request_receipts
			(token_hash,main,sub,call_id,body_sha256,expect_response,status,created_at,updated_at)
			VALUES(?,4,8,?, ?,1,'completed',?,?)`,
			fmtHash("new", i), i+10, fmtHash("sha2", i), fresh, fresh); err != nil {
			t.Fatal(err)
		}
	}
	var before int
	db.SQL.QueryRow(`SELECT COUNT(*) FROM request_receipts`).Scan(&before)
	n, err := db.CleanupRequestReceipts(ctx, time.Now().Add(-24*time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	var after int
	db.SQL.QueryRow(`SELECT COUNT(*) FROM request_receipts`).Scan(&after)
	t.Logf("before=%d removed=%d after=%d", before, n, after)
	if before != 6 || n != 3 || after != 3 {
		t.Fatalf("分批清理结果不符: before=%d removed=%d after=%d", before, n, after)
	}
	var oldLeft int
	db.SQL.QueryRow(`SELECT COUNT(*) FROM request_receipts WHERE created_at < ?`, old+1).Scan(&oldLeft)
	if oldLeft != 0 {
		t.Fatalf("旧回执未删净: %d", oldLeft)
	}
}

func fmtHash(prefix string, i int) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 64)
	for k := range b {
		b[k] = hex[(k+len(prefix)+i)%16]
	}
	return string(b)
}
