package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 983：任务鱼表 f3/f4 按 float32 位型读取（千克/米），旧实现写整数
// （1234 克→1234、0.376 米→38）被当 float32 解出接近 0 的值，累计总重任务全废。
func TestQualificationFishMeasurementsFloat32(t *testing.T) {
	srv := &Server{}
	f := store.QualificationFish{
		GUID: "test-guid", Species: "perch", WeightG: 1234, LengthM: 0.376, Grade: 2,
	}
	obj := srv.qualificationFishObject(f)
	bitsW := uint32(*obj.Field(3).Num)
	bitsL := uint32(*obj.Field(4).Num)
	kg := math.Float32frombits(bitsW)
	m := math.Float32frombits(bitsL)
	if math.Abs(float64(kg)-1.234) > 1e-6 {
		t.Fatalf("f3 应解为 1.234 kg，实得 %.6f (bits=%d)", kg, bitsW)
	}
	if math.Abs(float64(m)-0.376) > 1e-6 {
		t.Fatalf("f4 应解为 0.376 m，实得 %.6f (bits=%d)", m, bitsL)
	}
	// 不能退回整数口径：整数 1234 当 float32 位型会变成极小值。
	if bitsW == proto.F32Bits(float32(1234)) {
		t.Fatal("f3 仍按整数克写入")
	}
}
