package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNamedFishLegacyLvlPrefix(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, p := range []string{"lvl9_20", "lvl2_03", "loc16_25"} {
		if err := db.StarResidentInsert(ctx, &StarResident{
			FishID: "fish_" + p, Species: "chan_m", Name: "test", Place: p, WeightG: 100,
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		place string
		want  int
	}{
		{"level_009_ahtuba", 1}, {"level_002_kirzah_river", 1}, {"level_016_yama", 1},
	} {
		rows, err := db.NamedFishList(ctx, tc.place)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != tc.want {
			t.Errorf("%s: 得到 %d 条，期望 %d", tc.place, len(rows), tc.want)
		}
	}
}
