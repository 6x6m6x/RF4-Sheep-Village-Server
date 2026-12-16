package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

type tunableSnapshot struct {
	value, by string
	ts        float64
}

func readTunableSnapshot(t *testing.T, db *DB, key string) tunableSnapshot {
	t.Helper()
	var row tunableSnapshot
	if err := db.SQL.QueryRow(`SELECT value, updated_by, updated_ts FROM tunables WHERE key=?`, key).
		Scan(&row.value, &row.by, &row.ts); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return row
}

func TestTunableSetInsertAndConflict(t *testing.T) {
	db := openIntegrityTestDB(t)
	for _, key := range []string{"test_single", "", "skill_gain_mode"} {
		mustExec(t, db, "DELETE FROM tunables WHERE key=?", key)
		for _, value := range []string{"first", "second"} {
			start := time.Now().Unix()
			if err := db.TunableSet(t.Context(), key, value, "by-"+value); err != nil {
				t.Fatal(err)
			}
			got := readTunableSnapshot(t, db, key)
			if got.value != value || got.by != "by-"+value || got.ts < float64(start) || got.ts > float64(time.Now().Unix()) || got.ts != float64(int64(got.ts)) {
				t.Fatalf("key %q, value %q: %+v", key, value, got)
			}
		}
	}
}

func TestTunableModeWritesAndRollback(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := t.Context()
	// BEFORE INSERT 同时记录首次插入和触发冲突更新的写入顺序。
	mustExec(t, db, "CREATE TEMP TABLE writes(k TEXT)")
	mustExec(t, db, `CREATE TEMP TRIGGER record_write BEFORE INSERT ON tunables
		BEGIN INSERT INTO writes VALUES(NEW.key); END`)
	for _, tc := range []struct {
		name, initial, next string
		set                 func(context.Context, string, string) error
		keys, values        []string
	}{
		{"spawn", "grade_ratio", "two_stage", db.SpawnModeSet,
			[]string{"grade_ratio_enabled", "fish_hunt_enabled", "two_stage_hunt_enabled"},
			[]string{"0", "0", "1"}},
		{"skill", "native", "fixed100", db.SkillGainModeSet,
			[]string{"skill_gain_pct_1", "skill_gain_pct_2", "skill_gain_pct_3", "skill_gain_pct_11",
				"skill_gain_pct_4", "skill_gain_pct_6", "skill_gain_pct_5", "skill_gain_pct_8", "skill_gain_mode"},
			[]string{"100", "100", "100", "100", "100", "100", "100", "100", "fixed100"}},
		{"bite", "legacy", "realistic", db.BiteModeSet,
			[]string{"bite_gate_enabled", "fish_ecology_enabled", "fish_weather_enabled",
				"fish_bait_rules_enabled", "fish_distribution_enabled", "marine_layer_enabled"},
			[]string{"1", "1", "1", "1", "1", "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.set(ctx, tc.initial, "initial"); err != nil {
				t.Fatal(err)
			}
			before := make(map[string]tunableSnapshot)
			for _, key := range tc.keys {
				before[key] = readTunableSnapshot(t, db, key)
			}
			mustExec(t, db, "DELETE FROM writes")
			// 最后一行失败时，前面的行值、更新人和时间都必须回滚。
			mustExec(t, db, `CREATE TEMP TRIGGER fail_last BEFORE INSERT ON tunables
				WHEN NEW.key IN ('two_stage_hunt_enabled','skill_gain_mode','marine_layer_enabled')
				BEGIN SELECT RAISE(ABORT, 'blocked last key'); END`)
			if err := tc.set(ctx, tc.next, "blocked"); err == nil || !strings.Contains(err.Error(), "blocked last key") {
				t.Fatalf("last write error = %v", err)
			}
			mustExec(t, db, "DROP TRIGGER fail_last")
			for key, want := range before {
				if got := readTunableSnapshot(t, db, key); got != want {
					t.Fatalf("%s after rollback = %+v, want %+v", key, got, want)
				}
			}
			assertCount(t, db, "SELECT COUNT(*) FROM writes", 0)

			start := time.Now().Unix()
			if err := tc.set(ctx, tc.next, "updated"); err != nil {
				t.Fatal(err)
			}
			var order string
			if err := db.SQL.QueryRow("SELECT group_concat(k, ',') FROM (SELECT k FROM writes ORDER BY rowid)").Scan(&order); err != nil || order != strings.Join(tc.keys, ",") {
				t.Fatalf("write order = %q, err = %v", order, err)
			}
			ts := readTunableSnapshot(t, db, tc.keys[0]).ts
			if ts < float64(start) || ts > float64(time.Now().Unix()) || ts != float64(int64(ts)) {
				t.Fatalf("batch timestamp = %v", ts)
			}
			for i, key := range tc.keys {
				want := tunableSnapshot{tc.values[i], "updated", ts}
				if got := readTunableSnapshot(t, db, key); got != want {
					t.Fatalf("%s = %+v, want %+v", key, got, want)
				}
			}
		})
	}
}

func TestTunableCustomModePreservesPercentages(t *testing.T) {
	db := openIntegrityTestDB(t)
	mustExec(t, db, "DELETE FROM tunables WHERE key='skill_gain_mode'")
	if err := db.TunableSet(t.Context(), "skill_gain_pct_2", "37", "manual"); err != nil {
		t.Fatal(err)
	}
	before := readTunableSnapshot(t, db, "skill_gain_pct_2")
	if err := db.SkillGainModeSet(t.Context(), "custom", "customizer"); err != nil {
		t.Fatal(err)
	}
	if got := readTunableSnapshot(t, db, "skill_gain_pct_2"); got != before {
		t.Fatalf("percentage = %+v, want %+v", got, before)
	}
	if got := readTunableSnapshot(t, db, "skill_gain_mode"); got.value != "custom" || got.by != "customizer" || got.ts <= 0 {
		t.Fatalf("mode = %+v", got)
	}
	assertCount(t, db, "SELECT COUNT(*) FROM tunables WHERE updated_by='customizer'", 1)
}

// 用不同的时间模拟两次取时跨秒，分别检查插入和冲突更新使用的参数。
func TestTunableUpsertDistinctTimestamps(t *testing.T) {
	db := openIntegrityTestDB(t)
	key := "test_cross_second"
	for _, want := range []float64{101, 102} {
		if err := tunableUpsert(t.Context(), db.SQL, tunableSingleSQL, &key, "value", "admin", 101, 102); err != nil {
			t.Fatal(err)
		}
		if got := readTunableSnapshot(t, db, key); got.ts != want {
			t.Fatalf("timestamp = %v, want %v", got.ts, want)
		}
	}
}
