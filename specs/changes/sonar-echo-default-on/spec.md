# 探鱼器回声出厂默认改为开

Status: done

## Problem Statement

船上探鱼器在挪威海（level_012_north_sea，loc12_*）显示空网格，玩家看到的是"探鱼器坏了"。
实际原因是运行参数 `sonar_echo` 出厂缺省为 0，所有水域的 1/10 响应都只回 15003 + 空 args(496)；
而声呐网格资产目前只有挪威海一张，其他水域即便打开也无网格可画。
玩家无法区分"这里没鱼"和"功能没开"，只能当故障上报（issue #581）。

## Solution

探鱼器出厂默认回真网格：新装库不需要任何配置，在有网格资产的水域上船就能看见鱼群回声。
想退回空网格（例如客户端解不开 15005 会反复断线）时，后台"规则"页与运行参数都能把 `sonar_echo` 置 0。

## User Stories

1. 作为玩家，我希望上船打开探鱼器就有回声，以便判断鱼群位置，而不是对着一片空白猜是不是坏了。
2. 作为运维，我希望在后台规则页一键关掉回声开关，以便遇到客户端解不开回波包时不用改库、不用重启。
3. 边界：没有网格资产的水域（挪威海以外）即使开着也回空网格——这是资产缺口，不是开关问题。
4. 边界：旧库里显式写过 `sonar_echo=0` 的实例保持关闭，升级不改变已有显式配置。

## Implementation Decisions

- `internal/gameserver/sonar`：`sonarResponse` 读取 `sonar_echo` 的缺省值由 0 改为 1。显式写库为 0 仍走空网格分支。
- `internal/admin`：`POST /api/tunables` 的 0/1 白名单加入 `sonar_echo`，非法值返回 400，写入后推送 `reload_tunables`。
- 管理端 SPA 规则页：`RULE_SWITCHES` 增加第 8 项"探鱼器回声"（bool 行，默认展示为开），相关计数文案由七项改为八项，五语言字典（zh/en/ru/ja/fr）同步。
- 协议形状不变：开=15003 + args(496) 真网格；关=15003 + 空 args(496)。不引入新 type_id。
- 数据与迁移：不改表结构；新库无 tunables 行时依赖代码缺省值，30 秒缓存内生效。
- 兼容与回滚：客户端基线 4.0.25034 已在实机验证回声不再触发断线；回滚方式是把 `sonar_echo` 置 0（后台开关或直接改库），无需回退二进制。

## Testing Decisions

- 协议层：`internal/gameserver` 用 `newRigTestServer` + `hDynamicSonar` 断言新库（无 tunables 行）直接回 522 格；522 由资产几何算出（宽 116/4 × 长 72/4），不是照抄实现取值路径。
- 协议层回滚断言：未知水域仍回空 args(496)，合同守卫不误拒。
- 协议层显式关闭：`TestSonarEchoExplicitlyOffReturnsEmptyGrid` 先往库里写 `sonar_echo=0` 再走 1/10，断言仍回空 args(496)——默认值只改「没有这一行」的语义，不改写已有显式配置（边界 4）。
- 接口层：`internal/admin` 对 `/api/tunables` 跑非法值 400 / 合法值 200 + `reload_tunables` + 回读一致。
- 行为层：管理端 SPA 规则页 Playwright 用例断言 8 个开关、回声默认勾选、取消勾选只写 `sonar_echo=0`。
- 回滚后变红的测试：默认值改回 0 时，协议层"新库回 522 格"与 UI"默认勾选"会红；接口层不受影响。

## Out of Scope

- 为挪威海以外的水域补声呐网格资产。
- 调整回声采样、鱼群合成或 15005 元素字段语义。
- 直接为绕过 launcher 启动的服务进程补文件日志落地（另开改动）。

## Further Notes

- [事实] 空网格根因与历史：`sonar_echo` 缺省 0 时 `sonarResponse` 首行直接返回 `makeEmptySonarResponse`；提交 980d13a 曾因客户端缺 15004 类型而默认关回声，后续 1fa22a0 补齐 15004→497 / 15005→498 协议码映射并把空响应改回 args(496) 空数组。
- [事实] 资产唯一性：`internal/fishmaps/assets/sonar_grids_4_0_24799.json` 全文件只含 level_012_north_sea。
- [事实] 实机验证：本机客户端 4.0.25034 打开回声后正常显示鱼群，隧道只在启动时拨号一次，无重连风暴。
- [事实] 完成验证：`go test ./...` 全绿（含 `internal/doccheck`）、`go vet ./...` 与 `go build ./...` 无输出、`python tools/gen_admin_i18n.py --check` 与源一致（1614 条 × 5 语言、70 条模板）、Playwright 规则页 5/5 与 i18n 10/10 通过（`RF4_TEST_BROWSER` 指向本机 Edge）。
- [推断] 其它水域玩家看到空网格仍会当故障——需要网格资产或界面提示，未在本次范围内。
