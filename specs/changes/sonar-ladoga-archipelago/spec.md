# 拉多加群岛 1/10 声呐空回波

Status: done

## Problem Statement

玩家在拉多加湖群岛（`level_011_ladoga_02`）上船后打开探鱼器，客户端按 `loc11_NN` 发起 1/10，但服务端只回 15003 + 空 `args(496)`，屏幕上没有鱼群和鱼头回波；同一会话在挪威海 1/10 能正常返回 15004/15005 回波。

## Solution

拉多加群岛的声呐网格进入内嵌资产，1/10 对 `loc11_NN` 生成与北海同一套 `15003 → args(496) → 15004 → args(497) → 15005` 回波。群岛仍按内陆图处理，不参与海图区号、海图狩猎和查鱼区号换算。

## User Stories

1. 作为在拉多加湖群岛开船的玩家，我希望探鱼器显示当前水域的鱼群位置、深度和大小级别，以便调整放线深度。
2. 边界：同一张图的海图逻辑（`sonarChartLevel`、`sonarZoneForPoint`、海图狩猎）不得因新增网格而把内陆图误判成海图。
3. 边界：未知 `locNN_NN` 仍返回可解析的空 `args(496)`，不得断线。

## Implementation Decisions

- `internal/fishmaps`：新增 `sonar_grids_ladoga_4_0_25034.json`，来源为客户端 4.0.25034 `level22` 中 `loc11_01..loc11_266` 的 `[topLeftX, topLeftZ, width, length, cellSize]`；`source_sha256` 记录该 MonoBehaviour 原始字节哈希。北海资产保持不变。
- `internal/fishmaps`：新增 `ArchipelagoSonarGridsJSON`，与 `SonarGridsJSON` 分开取用。
- `internal/gameserver/sonar.go`：`loadSonarGrids` 保持「只含海图网格」的既有语义，新增 `loadArchipelagoSonarGrids` 与 `loadAllSonarGrids`；只有 1/10 回波生成和静态回退使用合并网格。
- `internal/gameserver/sonar.go`：`rosterSonarSchools` 的 `chartKnown` 改为按 `sonarChartLevel(grid.level)` 判定；群岛 `loc11_NN` 不写入 `zone/zoneKnown`，避免海图狩猎分支。
- 协议不变：1/10、15003、15004、15005、496、497 的类与 args code 不变；不改表结构、不改迁移。

## Testing Decisions

- 资产层：断言群岛资产 `map_id`、266 个网格、`loc11_99` 几何为 `692/1110/72/76/4`，以及 `loc11_01` 的 `480/2400/230/160/10`。
- 回波层：`synthesizeSonar("loc11_99")` 必须返回 `18×19=342` 格且至少一格有 15004/15005；线缆往返后仍能解码。
- 协议层：`hDynamicSonar` 对 `loc11_99` 返回非空 `args(496)`；合同守卫不拒绝。
- 海图隔离：`sonarChartLevel("level_011_ladoga_02")` 仍为 false，`sonarZoneForPoint("level_011_ladoga_02", …)` 仍不可用；挪威海既有 273 个网格和 `loc12_01` 522 格测试保持不变。
- 回滚：移除群岛资产与 `loadAllSonarGrids` 的合并后，新增的 `loc11_99` 测试会变红；北海用例不受影响。

## Out of Scope

- 不为拉多加湖（`level_006_ladoga`）或其他内陆图补声呐网格。
- 不新增/修改声呐协议字段，不实现增益、量程、频率等客户端设置的服务端模拟。
- 不改变海图区号、海图狩猎和查鱼逻辑。

## Further Notes

- `[事实]` 实机日志：玩家切到 `level_011_ladoga_02`、上船后 1/10 请求 `loc11_99`，响应是 24/25 字节空网格，f1 为 0 项 `args(496)`；`loc11_116/131/132/147/162/148/174` 同样为空。
- `[事实]` 同一日志的 `loc12_10/14/19/16/20/23/24/33/35/36/37/41` 均返回非空回波并打印“声呐鱼群”，说明 `sonar_echo=1`、连接、15004/15005 编码均正常。
- `[事实]` 客户端 `level22` 的声呐网格记录含 266 条 `loc11_*`，每条为对齐字符串 + 5 个网格 float + 4 个附加 float；北海 `level24` 同一布局的 `loc12_01` 与现有资产 `268/1148/116/72/4` 完全一致。
- `[推断]` 附加 4 个 float 不参与网格矩形，当前实现不使用；若后续要细化深度/密度档案，再单独取证。
- `[事实]` 用真实 `server_data/static.sqlite3` 跑 `loc11_99`：名册解析为“拉多加湖群岛”，生成 `bream@4.4m`、`a_salmon@3.3m`、`l_salmon@3.3m` 三组鱼群；不是只走随机回退。
- `[事实]` 门禁：`go test ./... -count=1`、`go vet ./...`、`go build ./...` 全部通过（2026-12-06）。
