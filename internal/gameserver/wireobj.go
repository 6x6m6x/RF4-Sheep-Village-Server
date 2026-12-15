package gameserver

import (
	"math"

	"rf4server/internal/proto"
)

// wireObjBuilder 只负责按 CS 名写字段，定义属性与实例值的覆盖顺序由调用方决定。
type wireObjBuilder struct {
	class string
	obj   *proto.Value
}

// 子件和拟饵钩只写范围内的具名字段，不按位置补 GUID。
func (b wireObjBuilder) setHexByCS(cs, v string) {
	if idx := fieldIdxByCS(b.class, cs); idx >= 0 && idx < len(b.obj.Fields) {
		b.obj.Fields[idx].Hex = v
	}
}

func (b wireObjBuilder) setNumIfInRange(cs string, v uint64) {
	if idx := fieldIdxByCS(b.class, cs); idx >= 0 && idx < len(b.obj.Fields) {
		b.obj.Fields[idx].Num = ptrU64(v)
	}
}

// 出厂件和工坊换件信任字段索引，缺少 GUID 名时才回退到 f0。
func (b wireObjBuilder) setGUID(guid string) {
	if idx := fieldIdxByCS(b.class, csGUID); idx >= 0 {
		b.obj.Fields[idx].Hex = guid
	} else if fieldOpAt(b.class, 0) == "GUID16" {
		b.obj.Fields[0].Hex = guid
	}
}

func (b wireObjBuilder) setNumByCS(cs string, v uint64) {
	if idx := fieldIdxByCS(b.class, cs); idx >= 0 {
		b.obj.Fields[idx].Num = ptrU64(v)
	}
}

func (b wireObjBuilder) setFloatByCS(cs string, v float64) {
	idx := fieldIdxByCS(b.class, cs)
	if idx < 0 {
		return
	}
	if fieldIsFloat(b.class, idx) {
		b.obj.Fields[idx].Float = v
		return
	}
	if fieldOpAt(b.class, idx) == "U32" {
		b.obj.Fields[idx].Num = ptrU64(uint64(math.Float32bits(float32(v))))
	}
}
