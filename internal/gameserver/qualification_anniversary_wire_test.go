package gameserver

import (
	"encoding/hex"
	"math"
	"testing"
)

// 981：九周年 11 条 5007 面板规则应下发真实条件（水域/鱼种/重量），不再是缺口占位。
func TestAnniversaryWireRulesPopulated(t *testing.T) {
	for id, want := range map[uint64]struct {
		f1, f3 uint32
		minKG  float64
		water  string
	}{
		19101: {4, 10, 0, evLocKomarino},
		19103: {0, 1, 1, evLocOstrog},
		19202: {4, 9, 0, evLocElk},
		19301: {0, 1, 0.6, evLocOstrog},
		19603: {0, 1, 5, evLocVolkhov},
		20002: {0, 1, 5, evLocBelaya},
		20101: {0, 1, 2, evLocBelaya},
		20102: {0, 1, 3, evLocBelaya},
		20104: {4, 8, 1.5, evLocKuori},
		20203: {0, 1, 0, evLocElk},
		20401: {4, 4, 0, evLocLadoga},
	} {
		v := qualificationRule(id)
		if v == nil {
			t.Fatalf("规则 %d 未生成 5007", id)
		}
		if got := u32Of(v.Fields[1].Num); got != want.f1 {
			t.Errorf("规则 %d F1=%d want %d", id, got, want.f1)
		}
		if got := u32Of(v.Fields[3].Num); got != want.f3 {
			t.Errorf("规则 %d F3=%d want %d", id, got, want.f3)
		}
		if want.minKG > 0 {
			if got := math.Float32frombits(u32Of(v.Fields[14].Num)); math.Abs(float64(got)-want.minKG) > 1e-6 {
				t.Errorf("规则 %d 最小重量=%.3f want %.3f", id, got, want.minKG)
			}
		}
		wantHex := hex.EncodeToString([]byte(want.water))
		found := false
		for _, w := range v.Fields[17].Val.Items {
			if w.Hex == wantHex {
				found = true
			}
		}
		if !found {
			t.Errorf("规则 %d 水域未含 %s", id, want.water)
		}
	}
	// 这些规则不应再被当成缺口跳过。
	for id := range anniversaryConditions {
		if eventGapRuleIDs[id] {
			t.Errorf("规则 %d 已补齐，不应仍在缺口表", id)
		}
	}
}
