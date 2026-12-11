package main

import (
	"strings"
	"testing"
)

// TestPanelVersionCardIsBelowLogs 锁定我方版本卡片口径：
// 羊村服只显示自己的 RF4YC 版本号，不含上游 update 检测状态、发布页与下载入口。
func TestPanelVersionCardIsBelowLogs(t *testing.T) {
	html := string(panelHTML)
	logsAt := strings.Index(html, `id="logs"`)
	cardAt := strings.Index(html, `id="versionCard"`)
	if logsAt < 0 || cardAt < 0 || cardAt < logsAt {
		t.Fatalf("版本卡片必须位于实时日志之后: logs=%d card=%d", logsAt, cardAt)
	}
	for _, want := range []string{
		`id="currentVersion"`,
		`羊村服版本`,
		`本地版本，升级请覆盖安装服务端包。`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("面板缺少版本卡片要素 %q", want)
		}
	}
	// 去除上游检测更新组件：这些标志不得再出现在面板里。
	for _, gone := range []string{
		`id="latestVersion"`,
		`id="versionConnection"`,
		`id="updateBanner"`,
		`github.com/OpenFisherCommunity/rf4_server_simulator/releases`,
		`update_status`,
		`latest_version`,
	} {
		if strings.Contains(html, gone) {
			t.Fatalf("面板仍残留上游更新检测组件 %q", gone)
		}
	}
}
