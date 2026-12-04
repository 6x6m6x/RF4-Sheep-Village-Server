package baitfirst

import (
	"math"
	"testing"
)

func TestClusterRedistributeZeroSum(t *testing.T) {
	// 活动区 4 格，每格权重 10，共 40；热点 1 格权重 10，强度 4。
	// 期望热点 ×4 = 40，其余 3 格合计 0，总和仍 40。
	w := []float64{10, 10, 10, 10}
	hot := []bool{true, false, false, false}
	hf, cf, ok := ClusterRedistribute(w, hot, 4)
	if !ok || math.Abs(hf-4) > 1e-9 || math.Abs(cf-(0)) > 1e-9 {
		t.Fatalf("cluster=%v %v active=%v want 4/0", hf, cf, ok)
	}
	got := w[0]*hf + w[1]*cf + w[2]*cf + w[3]*cf
	if math.Abs(got-40) > 1e-9 {
		t.Fatalf("total=%v want 40 (strict zero-sum)", got)
	}
}

func TestClusterRedistributeMild(t *testing.T) {
	// 10 格 ×10 = 100，热点 2 格 = 20，强度 2：热点 ×2=40，其余 80×(60/80)=60，总 100。
	w := make([]float64, 10)
	for i := range w {
		w[i] = 10
	}
	hot := make([]bool, 10)
	hot[0], hot[1] = true, true
	hf, cf, ok := ClusterRedistribute(w, hot, 2)
	if !ok || math.Abs(hf-2) > 1e-9 || math.Abs(cf-0.75) > 1e-9 {
		t.Fatalf("cluster=%v %v active=%v want 2/0.75", hf, cf, ok)
	}
	var total float64
	for i := range w {
		if hot[i] {
			total += w[i] * hf
		} else {
			total += w[i] * cf
		}
	}
	if math.Abs(total-100) > 1e-9 {
		t.Fatalf("total=%v want 100", total)
	}
}

func TestClusterRedistributeFullCoverageInactive(t *testing.T) {
	// 热点覆盖整个活动区 → 没有剩余格 → 聚团不生效。
	w := []float64{10, 10}
	hot := []bool{true, true}
	if _, _, ok := ClusterRedistribute(w, hot, 4); ok {
		t.Fatal("full coverage must be inactive")
	}
}

func TestClusterRedistributeClampBoost(t *testing.T) {
	// S=20，Sh=15，boost=4 → 热点最多拿走 20，b 夹到 S/Sh=1.33… → round2=1.33，
	// 其余 5 格权重被压到 0，总和仍 20。
	hf, cf, ok := ClusterRedistributeFromSums(20, 15, 4)
	if !ok || math.Abs(hf-1.33) > 1e-9 || cf > 0.01+1e-9 {
		t.Fatalf("clamp=%v %v active=%v want 1.33/~0", hf, cf, ok)
	}
	total := 15*hf + 5*cf
	if math.Abs(total-20) > 0.01 {
		t.Fatalf("total=%v want ~20", total)
	}
}

func TestClusterFloorKeepsColdCellAtLeastOne(t *testing.T) {
	// 10 格×10=100，热点 1 格=10。旧上限 S/Sh=10 会把其余格压到 0；
	// 新约束要求其余格 ≥1，故 maxBoost=(100-0.1*90)/10=9.1。
	hf, cf, ok := ClusterRedistributeWithFloor(100, 10, 10, 12)
	if !ok || math.Abs(hf-9.1) > 1e-9 || math.Abs(cf-0.1) > 1e-9 {
		t.Fatalf("floor cluster=%v %v active=%v want 9.1/0.1", hf, cf, ok)
	}
	if got := 10 * cf; got < ClusterMinCellWeight-1e-9 {
		t.Fatalf("cold cell weight=%v below floor", got)
	}
	total := 10*hf + 90*cf
	if math.Abs(total-100) > 0.01 {
		t.Fatalf("total=%v want ~100", total)
	}
}

func TestClusterFloorBlocksWhenColdWeightIsOne(t *testing.T) {
	// 非热点格基础权重就是 1：任何聚团都会把它压到 1 以下，直接不聚团。
	if capBoost := ClusterMaxBoost(10, 1, 1); capBoost != 1 {
		t.Fatalf("cap=%v want 1", capBoost)
	}
	if hf, cf, ok := ClusterRedistributeWithFloor(10, 1, 1, 12); ok || hf != 1 || cf != 1 {
		t.Fatalf("want inactive: %v %v %v", hf, cf, ok)
	}
}

func TestClusterRedistributeDisabled(t *testing.T) {
	w := []float64{10, 10, 10}
	hot := []bool{true, false, false}
	if hf, cf, ok := ClusterRedistribute(w, hot, 1); ok || hf != 1 || cf != 1 {
		t.Fatalf("boost<=1 must be inactive: %v %v %v", hf, cf, ok)
	}
	if _, _, ok := ClusterRedistribute(w, []bool{true, false}, 4); ok {
		t.Fatal("length mismatch must be inactive")
	}
}

func TestClusterRedistributeEmptyHotspot(t *testing.T) {
	if hf, cf, ok := ClusterRedistributeFromSums(100, 0, 4); ok || hf != 1 || cf != 1 {
		t.Fatalf("empty hotspot sums = %v/%v active=%v, want 1/1/false", hf, cf, ok)
	}
	w := []float64{10, 10, 10}
	hot := []bool{false, false, false}
	if hf, cf, ok := ClusterRedistribute(w, hot, 4); ok || hf != 1 || cf != 1 {
		t.Fatalf("empty hotspot mask = %v/%v active=%v, want 1/1/false", hf, cf, ok)
	}
}
