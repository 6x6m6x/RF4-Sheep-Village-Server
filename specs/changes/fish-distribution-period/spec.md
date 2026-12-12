# 鱼群重排周期热调

Status: done

## Problem Statement

管理端仍提示每四个游戏小时重排，实际周期为十二个现实小时，管理员无法调整。

## Solution

玩法规则页按现实小时配置，默认不改变既有钓点。说明昼夜活跃度独立变化。

## User Stories

1. 管理员可调整全服鱼群聚散与饵效抖动周期，无需重启；错误输入不覆盖旧值。
2. 未配置的服务器保留原刷新边界，查鱼助手和派鱼使用相同周期。

## Implementation Decisions

- 复用管理端 POST /api/tunables 的审计和热更新。fish_distribution_period_real_hours 取有限数 0.5–168，按十进制精确换算后四舍五入到秒（float64 乘法会把 0.53375 小时算成 1921.4999999999998），缺省或无效回退 12 小时。
- gameserver 沿用世界历元，修改周期可能在下次判鱼立即改变分布。设回 12 即恢复原算法。
- 不改权限、客户端协议、表结构、静态库或旧档。

## Testing Decisions

测试接缝沿用仓库既有夹具，不新增测试基建：

- `internal/gameserver/fish_distribution_period_test.go`：真实 SQLite 夹具 + 真实 tunables，对比默认 12 小时、0.5、168、0.53375（半秒进位）与非法值回退的边界；同一采样点同时校验 `applyFishDistribution`、`fishQueryRegions.distributionFactors` 和 `filterFishBaitSet`，并经过 `fishQueryMaps` 覆盖区域传参。
- `internal/admin/fish_distribution_period_test.go`：走 `handleTunableSet`，验证 0.5/168/1.25 可保存并推 `reload_tunables`，0.49/168.1/NaN/+Inf/1abc/空值被拒且不覆盖上一个有效值。

回滚检验（已实测）：删掉 `fish_query_catalog.go` 里的 `loc.regions.distributionSeconds = c.distributionSeconds`，`TestFishDistributionPeriodQueryMap` 立刻变红（query weight=1.41499, want 0.676）；恢复后转绿。恢复固定 12 小时常量会让 0.5 与 0.53375 两条断言变红，去掉后台校验会让非法值断言变红。

## Out of Scope

不调整昼夜曲线、稀有度、鱼种名册或分布开关默认值。
