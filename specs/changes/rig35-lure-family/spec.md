# 带毛汲钩（35）并入收索拟饵族

Status: done

<!-- 状态取值：draft | ready | in-progress | done | cancelled
     完成时原地改这里，不要归档、不要搬家、不要另开第二份。 -->

## Problem Statement

带毛汲钩（rig 35，`rig_HairyJigRig`）是汲钩族成品线组，可装纺车、枪柄与抽停竿，但服务端只把它算进汲钩族（任务判定用），没算进收索拟饵族。同一支钓组因此在几个维度互相矛盾：

- 技能：不算路亚，熟练度记进浮钓大类，浮钓技能书对它生效、纺车技能书对它无效；
- 咬钩节奏：不走路亚族的「饵分 × 动作」复合档位，而按静态等待处理；
- 窝料：不享「路亚不吃窝料过量惩罚」的豁免；
- 深度：不消费 `14/7` 的 f1/f10 实测深度；
- 整杆出鱼率：`lure_cast_hit_percent` 对它不生效；
- 任务：「人造拟饵」类任务（9502/10001/10101 等）不计数。

影响：玩家用带毛汲钩时，手感、熟练度成长方向与任务进度都和同族的 SimpleJig/Texas/Wacky 不一致，且没有任何提示说明差异来自哪里。

## Solution

把 35 并入 `rigTypeLureFamily` 这一处真源，上述维度一次性统一：熟练度归纺车大类，咬钩节奏与深度按路亚族口径，窝料过量惩罚豁免，整杆出鱼率与「人造拟饵」任务开始生效。老玩家已积累的浮钓大类进度保持不动，只有改后的新增进度记入纺车大类。

## User Stories

1. 作为玩家，我用带毛汲钩钓获时，熟练度记入纺车大类，与 SimpleJig 等汲钩族一致。
2. 作为玩家，整杆出鱼率开启时，带毛汲钩同样走「一杆一口」，掷空后收线重抛。
3. 作为玩家，窝料过量惩罚对带毛汲钩豁免，与同族钓组同口径。
4. 边界：海钓 50–60 与沉底、浮钓族的判定不受影响；`lureCastRate` 仍显式排除海钓族，因为它们有自己的水层开口率模型。
5. 边界：单值钓组任务（如 1201 要求 `rigTypeLure`）不被放宽，只有「人造拟饵」整族任务接受 35。
6. 边界：旧档与已积累熟练度不需要迁移，回滚只需把 35 从集合移除。

## Implementation Decisions

- 只改 `internal/gameserver/rigmeta.go` 的 `rigTypeLureFamily`，不新增并行集合、不改任何调用点，避免出现第二份真源。
- 技能大类由 `fishingSkillCatForRig` 自然返回 2（纺车），不需要在 `skills_ops.go` 另加特例。
- 任务口径：`qArtificialLure()` 覆盖的人造拟饵任务开始接受 35；`qRigIn(rigTypeLure)` 这类单值任务不受影响。
- `lureCastRate` 保持「排除 marine」的既有判断，35 属淡水，随族纳入。
- 数据与迁移：不改表结构、不改协议、不改静态库内容，无迁移。
- 兼容：客户端基线 `4.0.25034`；回滚方式为把 35 从 `rigTypeLureFamily` 移除。

## Testing Decisions

- 单元（纯逻辑）：`fishing_proficiency_test.go` 的 `TestFishingSkillCatForRig` 增 `{35, 2}` 用例，锁定技能大类。
- 单元（族判定）：`lure_one_cast_test.go` 的 `TestLureCastRateScopeExcludesOtherRigs` 把 35 从「非淡水索饵族」名单移入族内名单，断言整杆出鱼率为配置值。
- 既有回归：`groundbait_test.go` 遍历 `rigTypeLureFamily` 生成的窝料豁免用例、`bite_pace`、`fish_ecology`、`fish_query` 相关用例全部重跑。
- 期望值来源：族内身份由 `rigTypeLureFamily` 定义直接决定，出鱼率期望值取自 tunable 配置字面量，不用「跑一遍代码再抄结果」。
- 回滚后变红：上述两条用例会分别变红，用来证明改动确实作用在这两个口径上。

## Out of Scope

- 不改客户端本地渲染、不改协议与字段、不改表结构与迁移。
- 不为老玩家做熟练度迁移，也不补发任何补偿。
- 不调整 50–60 海钓族的模型与整杆出鱼率的排除规则。
- 不新增或改写任务定义本身。

## Further Notes

- `[事实]` 汲钩族 `jigRigTypes` 含 35，且 3103/5007 的汲钩族集合已含 35（见 `specs/changes/qualification-rig-list-parity/spec.md`）。
- `[事实]` 35 可用竿型为纺车(1)、枪柄(2)、抽停竿(12)，装配模板只声明引线槽 `{13,150}`，拟饵走挂饵路径。
- `[推断]` 汲钩是收索/抽动钓法，应与 SimpleJig 等共用动作对口节奏与深度消费口径。
- `[未验证]` 客户端是否为 35 上报 `14/7` f1/f10 与收线动作，需要一次实机抓包确认；若实测发现 35 不走上报动作，则咬钩节奏与深度两项应改为单独口径，而不是回退整体归类。

验证：`go build ./...`、`go vet ./...`、`go test ./... -count=1`、`go run ./tools/doccheck` 通过；`internal/gameserver` 全量用例绿。实机回归未做。
