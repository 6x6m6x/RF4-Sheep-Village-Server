package gameserver

import "math"

// sampleLogTriangular 在对数空间按三角分布采样。无效区间不推进调用方的随机序列。
func sampleLogTriangular(low, high, mode float64, next func() float64) float64 {
	if low <= 0 {
		low = 1
	}
	if high <= low {
		return low
	}
	if mode <= low || mode >= high {
		mode = math.Sqrt(low * high)
	}
	lowLog, highLog, modeLog := math.Log(low), math.Log(high), math.Log(mode)
	u := next()
	split := (modeLog - lowLog) / (highLog - lowLog)
	switch {
	case u < split && modeLog > lowLog:
		return math.Exp(lowLog + math.Sqrt(u*(highLog-lowLog)*(modeLog-lowLog)))
	case highLog > modeLog:
		return math.Exp(highLog - math.Sqrt((1-u)*(highLog-lowLog)*(highLog-modeLog)))
	default:
		return mode
	}
}
