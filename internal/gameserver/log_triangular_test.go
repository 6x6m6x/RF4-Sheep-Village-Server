package gameserver

import (
	"math"
	"math/rand"
	"testing"
)

func TestSonarTriangularLogSequence(t *testing.T) {
	// 固定种子的旧版采样值允许数学库末位差异，后续随机数必须完全一致。
	for _, tc := range []struct {
		seed                int64
		first, second, next float64
	}{
		{37, 231.61016944738128, 649.17909949560294, 0.6504415304970057},
		{99, 156.75928554935862, 1331.9227075718122, 0.67182830102400615},
	} {
		rng := rand.New(rand.NewSource(tc.seed))
		first := sonarTriangularLogRand(rng, 75, 490, 225)
		skipped := sonarTriangularLogRand(rng, 0, 1, 0)
		second := sonarTriangularLogRand(rng, 510, 4900, 625)
		next := rng.Float64()
		if !(math.Abs(first-tc.first) < 1e-10 && skipped == 1 && math.Abs(second-tc.second) < 1e-10 && next == tc.next) {
			t.Errorf("seed %d: got (%g, %g, %g), next %g", tc.seed, first, skipped, second, next)
		}
	}
}

func TestSampleLogTriangular(t *testing.T) {
	// 旧版固定输入的结果。无效区间也要检查取样次数。
	for _, tc := range []struct {
		low, high, mode, u, want float64
		calls                    int
	}{
		{0, 1, 0, .5, 1, 0},
		{-2, .5, 0, .5, 1, 0},
		{2, 0, 1, .5, 2, 0},
		{2, -1, 1, .5, 2, 0},
		{2, 2, 1, .5, 2, 0},
		{2, 1, 1, .5, 2, 0},
		{0, 100, 0, .1, 2.8003582582811886, 1},
		{-2, 100, -1, .25, 5.0945611704512972, 1},
		{1, 100, 1, .25, 5.0945611704512972, 1},
		{1, 100, 100, .75, 19.628775993505567, 1},
		{1, 100, 101, .9, 35.709716677957609, 1},
		{1, 100, math.Nextafter(1, 2), .25, 1.8533147937493539, 1},
		{1, 100, math.Nextafter(100, 0), .75, 53.957374288096382, 1},
		{1, 100, 10, 0, 1, 1},
		{1, 100, 10, math.SmallestNonzeroFloat64, 1, 1},
		{1, 100, 10, math.Nextafter(.5, 0), 10, 1},
		{1, 100, 10, .5, 10, 1},
		{1, 100, 10, math.Nextafter(.5, 1), 10, 1},
		{1, 100, 10, math.Nextafter(1, 0), 99.999996568880974, 1},
		{100, 10000, 1000, .75, 1962.8775993505576, 1},
		{75, 490, 225, .25, 153.77218113686874, 1},
		{.01, .8, .5, .75, .36077080892372404, 1},
		{1, 1e9, 42, .9, 2650694.1632727268, 1},
		{1, math.NaN(), 3, .25, 3, 1},
	} {
		calls := 0
		got := sampleLogTriangular(tc.low, tc.high, tc.mode, func() float64 {
			calls++
			return tc.u
		})
		if calls != tc.calls || !(math.Abs(got-tc.want) <= 1e-13*tc.want) {
			t.Errorf("%+v: got %g, calls %d", tc, got, calls)
		}
	}
}

func TestSampleLogTriangularSplit(t *testing.T) {
	// 这组参数在分割点用左右公式计算会有舍入差异。等于分割点时走右侧。
	high, mode := math.Exp(9), math.Exp(3)
	h, m := math.Log(high), math.Log(mode)
	split := m / h
	got := sampleLogTriangular(1, high, mode, func() float64 { return split })
	want := math.Exp(h - math.Sqrt((1-split)*h*(h-m)))
	if got != want {
		t.Errorf("u=%g: got %g, want %g", split, got, want)
	}
}
