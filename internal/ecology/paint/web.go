package paint

import (
	"embed"
	"io/fs"
)

//go:embed all:web
var webRoot embed.FS

// WebFS 返回画笔编辑器前端资源根（web/），原生后台用 fs.MergeFS 合并到自己的前端树。
// 由于 go:embed 不能跨模块/跨 .. 目录，前端源码必须放在本 mod 包内。
func WebFS() fs.FS {
	sub, err := fs.Sub(webRoot, "web")
	if err != nil {
		return webRoot
	}
	return sub
}
