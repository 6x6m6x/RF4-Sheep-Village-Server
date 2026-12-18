package gameserver

import (
	"strconv"

	"rf4server/internal/proto"
)

// ---------------------------------------------------------------------------
// 顶层参数读取辅助
// ---------------------------------------------------------------------------

// argFirstStr 返回顶层首个非空字符串，同时接受裸字符串树。
func argFirstStr(v *proto.Value) string {
	for _, s := range argStringsTop(v) {
		if s != "" {
			return s
		}
	}
	return ""
}

// argStringsTop 返回顶层字符串参数，只扫描 args 或裸节点，不递归子对象。
func argStringsTop(v *proto.Value) []string {
	var out []string
	if v == nil {
		return out
	}
	if v.Kind == proto.KindStr {
		if v.Str != nil {
			out = append(out, *v.Str)
		}
		return out
	}
	if v.Kind == proto.KindArgs || v.Kind == proto.KindValList {
		for _, it := range v.Items {
			if it != nil && it.Kind == proto.KindStr && it.Str != nil {
				out = append(out, *it.Str)
			}
		}
	}
	return out
}

// argFirstStrOrInt 按顺序返回首个非空字符串或整数，整数包括 0。
// 返回值和是否命中的标志。
func argFirstStrOrInt(v *proto.Value) (string, bool) {
	if v == nil {
		return "", false
	}
	if v.Kind != proto.KindArgs && v.Kind != proto.KindValList {
		return "", false
	}
	for _, it := range v.Items {
		if it == nil {
			continue
		}
		switch it.Kind {
		case proto.KindStr:
			if it.Str != nil && *it.Str != "" {
				return *it.Str, true
			}
		case proto.KindU32, proto.KindU64:
			return strconv.FormatUint(it.Num, 10), true
		}
	}
	return "", false
}
