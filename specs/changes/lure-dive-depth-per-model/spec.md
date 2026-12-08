# 拟饵水层改用每型号设计潜深

Status: done

## Problem Statement

鱼形硬饵（拟饵类型 `mbemakijdeh=4`）在判鱼时被当成同一个泳层：服务端把整个族压成
常数 `0.62`（5m 名义刻度 ≈ 3.1m）。但这一族实际覆盖 0.3~8m，静态库 799 条有效定义里
只有 17% 落在 `0.62±0.10` 内，平均偏离 0.29 层。

玩家可见的后果：1m 的浅潜曲柄饵被当成 3.1m 中层饵——打底层鱼时按中层水层判定，
打上层鱼时又偏深；8m 深潜饵同样只算到 3.1m。同一枚饵在客户端标称的潜深与服务端
判鱼水层对不上。

## Solution

每枚拟饵按它自己的额定下潜深度换算水层；只有拿不到该数值时才用族均值兜底。
浅潜饵判在浅层、深潜饵判在深层，与客户端拟饵参数面板显示的下潜深度一致。

## User Stories

1. 作为路亚玩家，我希望 1m 的鱼形硬饵按浅层判鱼，以便用浅潜饵打上层鱼时不会被
   当成中层饵。
2. 作为路亚玩家，我希望 8m 深潜饵按深层判鱼，以便深水系/贴底拖钓有对应鱼口。
3. 边界：额定潜深超过 5m 名义满刻度的饵按满刻度（水底）处理，不外推到负水层以外。
4. 边界：没有额定潜深数据（空壳定义）的饵回退族均值，行为与改动前一致。

## Implementation Decisions

- 模块：`internal/gameserver` 的 `fish_bite_environment.go`（拟饵属性装载）与
  `fish_ecology.go`（`effectiveLureLayer`）。
- 字段：`item_def.attrs_json.iheafmcepej`（拟饵定义，float32 位型，单位米）作为
  每型号额定下潜深度。只读输入，不改任何命令响应形状、args code 或对外字段。
- 换算：`DiveDepth = clamp(额定潜深 / 5.0, 0, 1)`，与 `LureLayer` 的 0..1 名义
  刻度一致。`lureLayerFullScaleM = 5.0` 提为常量，替代散落的裸 `500`/`5`。
- 类型表退化为族均值兜底：`lureTypeBaseline` 只提供 DiveDepth/反射/振动基线，
  且 DiveDepth 仅在无每型号证据时写入。
- `lureAttributes` 不新增三态字段。`lureDesignDiveLayer` 用局部 `known` 返回值
  区分"有每型号证据"与"无证据"；`0`/缺失一律视为未知并回退族均值，
  未知类型无基线时仍由既有 `DiveDepth==0` + `effectiveLureLayer` 兜底中层 `.5`。
- 删除 `lureAttributes.DiveDepthM`：全仓无赋值点，其唯一消费分支
  `DiveDepthM / spotEnv.DepthM` 用路亚族的**哈希模拟水深**当除数，同一枚饵会
  因落点不同换算出不同泳层（评审 P2-1 基准错位）。`fishLureWeight` 两侧统一在
  0..1 名义刻度上比较。
- 数据：不改表结构、不改迁移、不改静态库内容；只改读取方式。鱼层基线 JSON 的
  重新生成走 `tools/regen_fish_layers.py`（本 PR 只同步生成器口径，不重发数据）。
- 兼容：客户端 4.0.25034 基线不变；旧档无影响；回滚只需撤回本 PR。

## Testing Decisions

- 单元（纯函数）：`lureDesignDiveLayer` 用静态库实测的 float32 位型字面量断言
  1m→0.20、2m→0.40、3.3m→0.66、4.5m→0.90、5.5m/8m→1.0；0 与缺字段返回未知。
- 单元（族均值兜底）：`lureTypeBaseline(4)` 仍为 `.62`，未知类型无基线。
- 端到端（真实 SQLite）：`loadLureAttributes` 从 `server_data/static.sqlite3`
  的 5 条真实定义读出 0.20/0.40/0.90/1.0，空壳 `hm_shad_60f_001_hq` 回退 `.62`。
- 行为接缝：`rigWaterLayer` 对 1m 与 5.5m 饵给出 .20 与 1.0；底栖鱼软匹配因子
  被浅潜饵压低（< 深潜饵的一半）——这是玩家可见的原始症状。
- 回归守卫：`fishLureWeight` 在落点模拟水深 2m 与 19m 下结果完全相同
  （证明基准错位已消除）；无 `DiveDepth` 证据时 `effectiveLureLayer` 兜底 `.5`。
- 期望值来源：静态库实测字面量 + 型号名里的额定米数（`Raptor 60-8`=8、
  `Invader 35-1`=1），不是用实现再算一遍。
- 回滚后变红：`lure_dive_depth_test.go` 全部用例失败。

## Out of Scope

- 不重发 v5 鱼层基线数据（`fish_ecology_defs.json`）：每型号潜深会移动部分鱼的
  证据中心（220 条鱼中 96 条移动，16 条 ≥0.03 层），属数据基线变更，需单独
  跑生成器 + 实机回归，另立 spec。
- 不改 `fishSpotEnvironmentFor` 的哈希模拟水深本身，也不把实测水深接入路亚族。
- 不改 14/7 的 f1/f10 实测深度链路（PR #700 的范围）。
- 不改资格判定所用的 `effectiveBaitDepthCMLocked` 换算（仍为层×5m）。

## Further Notes

- `[事实]` 静态库 853 条 `mbemakijdeh=4` 定义中，`iheafmcepej` 为正数的 799 条，
  其余 54 条是 `hm_shad_*` 空壳（size/weight 也是 0）；该字段在其它拟饵类型上恒为 0。
- `[事实]` 同型号全色该值一致（268 个型号族，0 个族内冲突）。
- `[事实]` 与型号名自带的额定米数一致：`Raptor 60-4/8`=4/8、`Invader 35-1`=1、
  `Terminator SD10/14`=6/8、`DeepRunner 12/15`=5/6.5。
- `[推断]` 该字段是米制额定下潜深度。未做客户端面板实机对位；补一次面板读数即可
  升级为 `[事实]` 并确定 5m 满刻度是否应改为按实测水深归一。
- `[推断]` 5m 满刻度与区域估算/逐点生产权重共用（`fish-water-layer-v4` PR-3），
  改成按落点实测水深归一会让同一枚饵跨图换算出不同水层，故本次保持 5m。
