package gameserver

import "testing"

// 993：严格夜行鱼在晨/昼/昏三段（dielHalf=="day"）都受 0.05 上限，
// 不能只压 bit==2（正午）那一段；夜间曲线不变。
func TestStrictNocturnalCappedAcrossWholeDay(t *testing.T) {
	p := fishEcologyProfile{FishKey: "eel", DielCurve: "[1,0.8,0.9,0.85]", DielMask: 0b1111}
	for _, hour := range []int64{6, 12, 18} { // 晨/昼/昏
		if got := fishDielWeight(p, hour); got > fishDielNocturnalDayCap+1e-9 {
			t.Fatalf("夜行鱼 hour=%d 应受白天上限 %.2f，实得 %.4f", hour, fishDielNocturnalDayCap, got)
		}
	}
	if got := fishDielWeight(p, 23); got < 0.99 {
		t.Fatalf("夜行鱼夜间权重不应被压低，实得 %.4f", got)
	}
	// 普通昼夜鱼不受该上限影响。
	q := fishEcologyProfile{FishKey: "perch", DielCurve: "[1,0.8,0.9,0.85]", DielMask: 0b1111}
	if got := fishDielWeight(q, 12); got < 0.85 {
		t.Fatalf("普通鱼昼段不应受夜行上限，实得 %.4f", got)
	}
}
