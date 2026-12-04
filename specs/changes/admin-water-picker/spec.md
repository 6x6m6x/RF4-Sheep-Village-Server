# 管理后台水域选择器

Status: ready

## Problem Statement

生态编辑器当前使用原生 `<select>` 切换水域。系统下拉会整块覆盖地图和编辑面板，无法添加遮罩、搜索或可靠的键盘焦点管理；在窄屏和矮视口下尤其打断编辑。

## Solution

用受控 `waterPicker` 替换生态编辑器里的原生水域下拉：

- 桌面端贴着触发按钮弹出，空间不足时向上翻，宽度和位置始终限制在视口内。
- 宽度不超过 640px 时改为底部抽屉。
- 提供遮罩、搜索、当前项高亮、Esc/遮罩关闭、方向键/Home/End/Enter/空格选择。
- 关闭后焦点返回触发按钮。

## Scope

- 仅修改管理后台前端：`waters.js`、`theme-aerial.css`、五语言 locale 与生成物。
- 不恢复已屏蔽的旧“鱼群区域”页签，不修改 `zones.js`，不改表、协议或接口。

## Testing Decisions

- 浏览器测试直接导出并挂载 `waterPicker`，验证打开、搜索、选择、Esc 关闭和小屏抽屉模式。
- 保留现有后台 CJS 全套回归，确认动态加载生态编辑器不受影响。
- 运行 `go test ./...`、`go vet ./...`、`go build ./...` 与 i18n 生成检查。

## Out of Scope

- Firefox/Safari 的浏览器兼容性实机验证。
- 旧鱼群区域工作台的布局和保存逻辑。
