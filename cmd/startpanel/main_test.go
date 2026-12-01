package main

import "testing"

func TestProbeItems(t *testing.T) {
	// 用一个临时空目录探测：应返回 6 项，且明确标记为失败（seed.exe 缺失等）。
	it := probe(t.TempDir())
	if len(it) != 6 {
		t.Fatalf("期望 6 项状态，得到 %d", len(it))
	}
	want := []string{"服务器总览", "gameserver.exe", "gateway.exe", "launcher.exe", "seed.exe（工具）", "远程服务 9500"}
	for i, n := range want {
		if it[i].name != n {
			t.Errorf("第 %d 项名称=%q，期望 %q", i, it[i].name, n)
		}
	}
	if it[0].ok {
		t.Error("空目录不应判定服务器总览为成功")
	}
}

func TestColorRef(t *testing.T) {
	// #10b981 -> COLORREF 0x81B910
	if got := colorRef(16, 185, 129); got != 0x81B910 {
		t.Fatalf("colorRef=%#x", got)
	}
}
