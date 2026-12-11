# 用 14/7 垂直坐标修正路亚实时深度

Status: done

## Problem Statement

玩家从高处向外抛投、或用勺子等拟饵时，客户端在 14/7 里持续上报钩体的真实垂直位置和当前水域水深，但服务端只按动画位推导路亚水层。高点抛投抓包中 f5 以收线位 `0x400` 为主，推导结果停在上一帧逐步累加/名义泳层，与实际钩深不符；判鱼用的饵深因此偏离玩家真实操作（勺子已沉到约 3.95m，服务端仍按旧值算）。

## Solution

14/7 带上可解释的垂直坐标时，路亚饵深直接以该坐标为准；没有该证据时才回退到现有按动画位推导的口径。玩家看到的是：路亚沉到多深、就按多深判鱼，高点抛投收回水面（f1 转为正值）后按表层哨兵处理、**不再沿用上一次的深水层**。

"不沿用旧水层"仅针对**收到有效 f1 的证据帧**（水下按实测水层、离水按表层哨兵，均覆盖旧值）。f1 缺失/非有限/异常帧回退 `lureLayerFromMotion` 时，仍以 `st.LureLayer`（上一帧水层）为运动位推导起点——这是本 PR 未改动的既有口径，不属于"不沿用"的保证范围（见 Further Notes）。

## User Stories

1. 作为路亚玩家，我希望高处抛投后拟饵真实下沉/回升的深度被判鱼采用，以便咬口与水层匹配。
2. 作为路亚玩家，我希望勺子沉到接近水底时按底层鱼口判定，而不是按名义泳层或上一帧水层。
3. 边界：14/7 的垂直坐标在水面以上（或表水饵微小正值）时按表层哨兵处理、不沿用旧深水层；垂直坐标缺失/非有限或实测超过当前水域水深时，回退既有运动位推导（以旧水层为起点）并清绝对饵深；非路亚钓组不受影响。

## Implementation Decisions

- 模块：`internal/gameserver` 的 14/7 处理器（`hFishingStep`）与路亚水层纯函数。
- 字段：14/7 请求对象 `lobemkloehp` 的 f1（客户端位置 Y，`[事实]` 经海图/河流/浅河三张地图实测以水面 Y=0 为基准）、f10（当前钩位水深）作为只读输入；不改任何命令响应形状、args code 或对外字段。
- 计算：有效 f1（字段存在且有限）且 `y <= 0` 时，水层取 `max(clamp(-f1 / f10, 0, 1), 0.01)`，表层哨兵避免 `LureLayer=0` 被当成未知态；f10 无效（缺失/非正/非有限/≤0.05m）时**回退运动位推导**，不再用 5m 固定分母——5m 分母会把下沉 5m 的海钓铁板钳成 `LureLayer=1.0`（贴底），与 100m+ 真实水层不符（P1-1）。不再套用运动位推导的 `dive + 0.15` 名义泳层钳制，因为 f1/f10 都是实测值。
- 离水与回退边界：`0 < y <= 0.15m` 是表水饵正常浮态（`lureSurfaceBandM`，白河表水饵实测 0.006~0.105m），写表层哨兵 `LureLayer=0.01`、`LureDepthCM=0` 且不打日志；`y > 0.15m`（如高点收回 +3.19m）才是真正离水态，同样写表层哨兵但打诊断日志。f1 缺失/非有限/异常帧走 `lureLayerFromMotion`（以旧水层为起点）并清 `LureDepthCM`；**f10 无效但 f1 有效时，仅相对水层按既有 1.5 秒节流回退运动位、绝对饵深仍按 f1 每帧保留**（P1-1 归一化与绝对饵深解耦），避免海钓 100m+ 铁板被 5m 分母钳成贴底。无效 f10 帧不得刷新 `LureLayerAt`，否则高频无效帧会永久阻塞回退。有效 f1 算出的绝对饵深不被动画位或 1.5 秒节流覆盖。
- 绝对饵深：14/7 处理器当场算 `LureDepthCM = round(-f1 × 100)` 并存入 `FishState`，**不按模型 5m 上限封顶**（旧稿曾约定超 5m 按上限处理，该表述已作废；现只受 P1-2 的 f10 穿模钳制与 500m 全局上限约束）；`effectiveBaitDepthCMLocked` 的路亚分支直接消费该值，无 f1 证据时才退旧 5m 口径。f10 只用于同帧相对水层换算，**不作为状态保存**——它是钩位局部且逐帧变化的水深，不是整杆/整片水域常量。
- 判鱼水层口径（P2-1，已按用户口径修正）：`fishLureWeight` 的 `targetLayer` **直接取 `effectiveLureLayer(c)`**（14/7 的 f1/f10 实测相对水层，0=水面/1=贴底；无证据退运动位/名义泳层/中层），与 `DiveDepth` 同为 0~1 相对泳层比例、同量纲可直接比较。"5m 满刻度"只是这个比例的刻度约定（比例 1.0 对应 5m），**不是可跨水域直接比较的米数**；`DiveDepth` 由 `loadLureAttributes` 按拟饵类型硬编码（spinner .34 / spoon .48 / crank .62 / popper .10 / pilker .76），本就是相对泳层偏好而非绝对潜深。
  - 撤销曾用 `c.depthCM/500` 覆盖 `targetLayer` 的实现：路亚路径 `c.depthCM` 恒 >0（最小 `LureLayer×500=250cm`、有 f1 时是真实绝对深度 cm），无条件覆盖会让 `effectiveLureLayer` 在判鱼权重里形同虚设，本 PR 的 14/7 实测证据被作废；且真实绝对深度/500 在 215m 深水时恒钳到 1.0，所有深水饵水层无法区分。
  - `LureLayer==0` 仍唯一表示"无证据"（14/1 主动清零）；所有证据路径钳到 `>= lureSurfaceLayer(0.01)`，不被 `effectiveLureLayer` 回退。
  - 海钓分支 `c.marineLayerKnown` 仍优先用海钓状态机的 `marineLayer`，不走本口径。
  - **[暂缓·待澄清]** `depthMatch` 的基准对比公式（`depthDistance = |targetLayer - diveDepth|`）本轮不改：`DiveDepth` 由 `loadLureAttributes` 按拟饵 `TypeId` 查表得到（经验泳深偏好），而 `targetLayer` 现在是 14/7 实测相对水层；部分拟饵实际达不到其 `TypeId` 对应的 `DiveDepth`，两者基准不可直接等同。保留当前"实测水层直接与查表 DiveDepth 比较"的口径，待后续明确 `DiveDepth` 是否需按实测水层重新标定后再处理；本 PR 不动该公式与 `DiveDepth` 来源。
- `LureLayer==0` 语义（P2-1）：0 唯一表示"无证据"（14/1 主动清零）。`lureLayerFromMotion` 的上升分支 `previous-.08` 在 previous 是表层哨兵 `.01` 时会产出 0，被 `effectiveLureLayer` 当成未知回退名义泳层/中层；修复后钳到 `lureSurfaceLayer`，与 `lureLayerFromDepth` 一致，保证所有证据路径严格 >0。
- 溢出/穿模保护（P1-2）：`lureDepthCMFromY` 在换算前做三层钳制——f10 有效（有限且 >0.05m）时先按 `f10×1.05+0.10m` 钳制穿模下坠；再套 500m（50000cm）全局上限，防止客户端极端负值（如 -1e30）在 float64→int64 时溢出成负数/极值而污染 >=120m 深水资格；最后做 int64 边界检查。正常深水帧（挪威海 -215.238/f10=214.798）不受影响。
- 统一清理（P1-2）：`resetLureRuntimeLocked` 一次性清零 `LureDepthCM/LureLayer/LureDive/LureMotionMask/LureAction/LureType/LurePulse*/LureToggle*/LureStateAt/LureLayerAt`；14/1 抛竿准备、14/4 收竿、`item_remove.go` 装备移除、`trip_equip.go` 回收四条路径统一调用，避免上一杆残留饵深被判鱼/声呐上下文读到。`LureWorkAt/LureVoid/LureTickAt` 仍由 `resetCast` 单独管理。
- 合理性校验：`-f1 > f10 × 1.05 + 0.10m` 视为 f1 零点异常/帧异常，拒绝本帧深度证据、回退运动位并清 `LureDepthCM`，同时打诊断日志；`f1 > 0` 也打日志供跨地图抓包核对。这是防御，不替代跨地图实证。
- 锁与并发（P1-3）：`hFishingStep` 在 `st.mu.Unlock()` 前把日志/分支所需字段（`GearGuid/CastActive/Resolved/LureVoid/RigType/LureStateAt/LureAction/LureLayer/effectiveBaitDepthCMLocked/MarineState/MarineLayer/ReelSetting`）全部快照进局部变量，解锁后只读快照。原先解锁后直接读 `st.effectiveBaitDepthCMLocked` 等字段违反其 `Locked` 持锁约定，在 14/7 逐帧并发、定时器回调与 14/1 并行下会触发 data race。
- 海钓口径（P1-1，已按海图实证修正）：挪威海 215 坑抓包证实海钓 14/7 的 f1/f10 口径成立——f10 在 214.78~215.93m 稳定、触底帧 `-f1/f10=1.002`、226 帧 0 异常。因此海钓路亚（`rigType` 50–54 等同时属 `rigTypeLureFamily` 与 `marineRigType` 的钓组）与淡水路亚统一消费 f1/f10，不再用 `!marineRigType` 排除。评审原本担心的“f10 缺失时 5m 分母把 100m+ 铁板钳成贴底”改由**归一化分母本身**解决：f10 无效时 `lureLayerFromDepth` 返回 `false`、回退运动位，不伪造水层。绝对饵深只依赖 f1（含 500m 上限），与归一化基准解耦，海钓深水资格判定（8401/8503 等）取真实 `LureDepthCM`。
- 数据：不改表、不改迁移、不改静态库；只改进程内 `FishState.LureDepthCM`，14/1 新一杆清零。
- 兼容：客户端 4.0.25034 基线不变；旧档无影响；回滚只需撤回这两个函数/调用点。

## Testing Decisions

- 单元：纯函数测试 `lureLayerFromDepth`：实测比值（-0.81/3.983≈0.203、-3.95/3.967≈0.996、-10.4/10.43≈0.997）、跨地图触底（-215.238/214.798→1、-11.557/11.571≈.999、-1.339/1.351≈.991）、f10 缺失/负值/过浅返回 `false`（回退运动位）、水面以上/0/缺失返回不可用。
- 行为接缝：14/7 处理器测试，构造带 f1=-3.95、f10=3.967 的对象，确认 `LureLayer` 取接近水底的 .996、`LureDepthCM=395`，而不是上一帧 .9 或固定 5m 分母的 .79；显式把 `LureLayerAt` 推进超过 1.5s 并切换 anim=0x400，确认深度证据不被运动位覆盖；f1=+1.58 与 y=0 分别确认离水态/表层哨兵且 `LureDepthCM=0`；白河表水饵 f1=0.009/0.046/0.105 配 anim=0x500 均取表层哨兵、不打离水日志。
- 绝对深度接缝：14/7 处理器测试确认 f1=-3.95 当场写入 `LureDepthCM=395`；`effectiveBaitDepthCMLocked` 直接返回该值，无值时才退旧 5m 得 498cm。
- 溢出/清理接缝：`lureDepthCMFromY` 覆盖正常/穿模/深水/极端负值/NaN/Inf；处理器测试用 f1=-1e30、f10 缺失确认钳到 50000cm，随后 14/4 收竿确认拟饵运行态清零。
- 并发接缝：`TestFishingStepLogUsesSnapshotsNoRace` 用两 goroutine 并发发 14/7 帧与持锁改写日志字段，普通模式验证逻辑；`go test -race` 下修复前会报 data race、修复后无竞争。
- 判鱼水层接缝：`TestFishLureWeightUsesEffectiveLureLayer`（10.4m 水、DiveDepth .4）断言相对水层 .4 权重高于偏离 .192，且相同 lureLayer 在 416cm 与 21524cm 深水下权重一致（临时回退 `c.depthCM/500` 覆盖后测试倒挂失败：.801 < .988，证明测试能捕获旧 bug）；`TestLureLayerFromMotionNeverZero` 断言上升分支不产出 0、表层证据不被回退到中层。
- 合理性接缝：`lureDepthAnomalous(-3.95,3.967)=false`、`(-12,3)=true`；跨地图三杆最深帧均判为正常，处理器收到异常帧时回退运动位并把 `LureDepthCM` 清零。
- 海钓接缝（P1-1，海图实证后放开）：14/7 处理器测试用 rigType 50、f1=-3.95、f10=3.967、anim=0x400，确认按实测得 `LureLayer≈.996`、`LureDepthCM=395`，`effectiveBaitDepthCMLocked=395`；再把 f10 置 0 复测，确认相对水层回退运动位 `.53` 而绝对饵深仍保留 `395cm`（不被 5m 分母钳成贴底 1.0）。
- 假帧协议一致性（P2-3）：所有 14/7 假帧按 `internal/wiregen/tables.go` 的 `lobemkloehp` 字段表构造——f0/f1/f2=U32、f3=STR 地点、f4~f10=U32（f6 是 U32 浮点、不是地点）。地点字符串统一从 `fields[6]` 移到 `fields[3]`；`treeStrsDeep` 虽能扫到任意位置的 STR，但构造须与真实报文同构。
- 边界覆盖（P2-3）：`TestFishingStepLureLayerPrefersDepthOverMotion` 补 f1>0 在超过 1.5s 且 anim 变化后仍写表层哨兵/0cm（P0-1 回归，临时回退验证会得 .9957/395cm 而失败）、`-0.05<=f1<=0` 浅负窗口按 f1/f10 实测归一、14/1 抛竿准备清零上一杆 `LureDepthCM`；新增 `TestFishingStepDepthNonFiniteFields` 覆盖处理器级 f1=NaN/+Inf/-Inf（回退运动位/0cm）与 f10 为负/NaN（相对水层回退、绝对饵深保留 395cm）。
- 期望值来源：抓包字节（见 Further Notes），不是用实现再算一遍。
- 回滚后变红：新增三个测试都失败；现有 `lureLayerFromMotion` 测试保持通过。

## Out of Scope

- 不改 14/3 的入水判据，也不改 `rigAnimInWater` / `rigAnimInWaterMask`。
- 不改 14/7 的 f5 动画位上报口径（那是客户端行为）。
- 不改判鱼概率、鱼种权重、装备属性与结算链路。

## Further Notes

- `[事实]` `深度测试.pcapng` 第 1、2 杆 f5 以 0x0/0x80000 为主，f1 从约 -0.76 沉到 -10.42/-10.74，f10 稳定在约 10.4~10.8（同钓点水深）。
- `[事实]` `高点抛投.pcapng` 14/2@14:29:13.687 抛距 50m；16 条 14/7 的 f5 为 `0x400`×12/`0x0`×3/`0x20`×1（早期脚本误按 float32 解成全 0，已更正）；f1 -0.10→-1.50→+3.19，f9 50.29→4.52，f10 3.88→6.41→1.94；无 14/3。
- `[事实]` `高点勺子抛投.pcapng` 14/2@14:36:32.925 抛距 50m；25 条 14/7 的 f5 以 `0x400`×15 为主，另有 `0x80020`/`0x20` 等；f1 -0.81→-3.95→+1.58，f10 3.98→7.07→1.11；14/3@14:36:38.449 出现在 f1 最深附近。
- `[事实]` 用户确认 f10 代表当前水域深度；抓包中它随钩位变化（勺子 3.98→7.07→1.11，深水杆稳定 10.4~10.8），与“当前位置水深”一致。
- `[事实]` `1_挪威海215-2_阿赫图巴15-3_白河.pcapng` 三杆覆盖海图深坑 215m、阿赫图巴河 11.6m、白河 1.35m；触底帧 `-f1/f10` 分别为 1.002/0.999/0.991，确认 f1 以当前钩位水面为 0 基准，f10 是当前钩位水深。二者都由 14/7 的 U32 载荷以 float32 位型承载。
- `[推断]` LureLayer 语义是水面 0 / 水底 1（`rigWaterLayer` 直接取该值），故用实测 f1/f10 归一化；f10 缺失时回退运动位，不伪造固定分母（P1-1 修正）。
- `[已验证]` f1 的 Y=0 基准：跨地图三杆触底时 `-f1 ≈ f10`（1.002/0.999/0.991），海图、河流、浅河三类量级均成立；IDA 仍只能确认客户端有独立水面 Y 查询 `deghjmihlcf.eioinjodlag()`，未建立 14/7 载荷构造链，但抓包已从数据流侧闭环。更极端地图（多层落差/瀑布）未覆盖。
- `[已验证]` `白河表水饵.pcapng`：24 条 14/7 的 f1 全是微小正值 0.006~0.105（表水饵正常浮态），f5 以 `0x500`（收线+犬步）为主，无 14/3 但有 14/14 推狗鱼；证明“f1 略大于 0 ≠ 离水”，且入水门由 f5 的 `0x400` 即可开启。已用 `lureSurfaceBandM=0.15m` 区分表层浮态与离水态。
