package gameserver

import (
	"testing"

	"rf4server/internal/store"
)

func checkGrantStack(t *testing.T, db *store.DB, row *store.Item, want int64) {
	t.Helper()
	got, err := db.GetItemByGUID(t.Context(), row.GUID)
	if err != nil || got == nil || *got != *row || got.Qty != want {
		t.Fatalf("发放结果与库存不符，返回 %d，期望 %d，err=%v", row.Qty, want, err)
	}
	fields, err := FieldsFromJSON(got.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{stackQtyFieldIdx(got.WireClass), itemQtyFieldIdx(got.WireClass), qtyMirrorIdx(got.WireClass)} {
		if idx >= 0 && (idx >= len(fields) || u64Of(fields[idx].Num) != uint64(want)) {
			t.Fatalf("%s 数量槽 f%d 未同步到 %d", got.ItemID, idx, want)
		}
	}
}
