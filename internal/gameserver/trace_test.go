package gameserver

import "testing"

// traceCommand 是 TRACE 行的唯一判定入口：入站请求（dispatch.go）、出站推送
// （session.go）与回执重放（request_receipts.go）都走它。
//
// 这里锁住两件事：
//  1. 高频命令即使总开关开着也不打 TRACE 行——出站侧曾只看总开关，
//     导致 2/2 世界时钟每 5 秒刷一行 hex，日志涨到每天 5MB 量级；
//  2. 总开关关闭时一律不打，避免调试开关被误开后长期留量。
func TestTraceCommandSkipsHighFrequencyCommands(t *testing.T) {
	orig := traceCmds
	defer func() { traceCmds = orig }()

	traceCmds = true
	if traceCommand(cmdKey(2, 2)) {
		t.Fatal("2/2 世界时钟推送属于高频命令，不应输出 TRACE 行")
	}
	if traceCommand("14/7") {
		t.Fatal("14/7 属于高频命令，不应输出 TRACE 行")
	}
	if traceCommand("2/1") || traceCommand("24/1") {
		t.Fatal("2/1、24/1 属于高频命令，不应输出 TRACE 行")
	}
	if !traceCommand(cmdKey(3, 9)) {
		t.Fatal("3/9 不属于高频命令，开着 TRACE 时应当输出")
	}

	traceCmds = false
	if traceCommand(cmdKey(3, 9)) {
		t.Fatal("总开关关闭时任何命令都不应输出 TRACE 行")
	}
}
