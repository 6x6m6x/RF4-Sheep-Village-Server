# 装备字段路径清单 + 已核社区用法 + 客户端对照

RF4 Windows 4.0.25034 · 社区代码与静态库固定在 [82b99b2](https://github.com/OpenFisherCommunity/rf4_server_simulator/tree/82b99b2e9420a516dcf684c4035b4f0c734e344b)。

**78 个类别行；其中 77 个在 `item_def` 里有定义，类别 2 只有实例映射。** 本版列全了社区静态库的字段路径。要知道某条路径有没有读法，看 `reader`；要知道客户端实际取了什么值，看[客户端对照](client-comparison.md)。

## 社区已经有什么

[事实] [#153 的维护者答复](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues/153#issuecomment-6651299373) 提醒，同名键可能换了含义，也可能换了单位。[静态库](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/server_data/static.sqlite3) 已有物品定义；[seed](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/seed/seed.go#L78) 负责导入；[store](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/store/repos2.go#L495) 能按物品编号、名称和类别查。社区还维护了[按传输类型分的槽表](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/wiregen/tables.go)和[搏鱼与装备说明](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/docs/analysis-client-fight-equipment-evidence-2026-12-05.md)。

这份对照补两件事：从完整 JSON 路径找到社区代码的用法；对容易混淆的读法，用客户端做对照。这里没有要导入的物品数据。

## 清单有多全，用法核到哪

| 范围 | 路径数 | 占清单 | 怎么读 |
|---|---:|---:|---|
| 第一层：字段路径清单 | 1,185 | 100% | 16,434 条定义，按类别数有 825 条顶层路径、360 条嵌套路径。 |
| 第二层：找到社区用法或测试依据 | 160 | 13.50% | `simulator=158`，其中 66 条指向同一段状态位代码；`tests_only=2`，只检查铅芯线补列是否为正。 |
| 第三层：社区读法待核 | 1,025 | 86.50% | `pending=1025`，全部写 `use=unknown`。 |

第二、三层合起来就是第一层。**`use=unknown` 有 1,025 条；`unit=unknown` 有 1,042 条（87.93%）。** 有社区依据的 160 条里，还有 17 条没定单位。其余 143 条也包括“编号”“位集”“不适用”，不能都算作已知物理单位。

`reader` 只统计社区代码和测试。能匹配独立部件、能找到客户端读取点，都不自动计入这 160 条。类别 2 的 `definitions=0`、`paths=0`，只出现在类别表。

[类别表](categories.csv) · [字段路径表](attrs.csv) · [部件表](parts.csv) · [列说明](schema.md) · [仍待核清单](pending.md)

## 按问题查

| 想核什么 | 类别 | 去哪里看 |
|---|---|---|
| 竿型、调性、局部弯曲、技能加成 | 3 | [A · 竿](client-comparison.md#a) |
| 竿和轮的重量为什么差一千倍，换杯怎么算 | 3、6、8 | [B · 自重](client-comparison.md#b) |
| 普通泄力、锁轮、轮体超载、电机与磨损 | 6–10、52、81 | [C · 轮和部件](client-comparison.md#c) |
| 竿、主线、钩、前导、铅芯线和飞钓线从哪取承力 | 3、11–15、57、69、70 | [D · 线组](client-comparison.md#d) |
| 拟饵尺寸和“小拟饵”任务为什么可能分歧 | 17 | [E · 拟饵](client-comparison.md#e) |
| 线径、钩长、鱼饵、漂、坠、食笼、打窝火箭、助投漂的换算 | 11–13、17、27–29、31、38、44、69、70 | [F · 尺寸与重量](client-comparison.md#f) |
| 原配件怎么查，哪些状态位不能直接覆盖 | 3、6、13、17、63 | [部件表](parts.csv)和[复验](verification.md#部件) |

饵料、服装、竿架、报警器、船用部件、礼包、票据、卡片等也在类别表里。比如查 19、20、45、58 的数量，或 55 的内含物，直接筛类别。只有名称或声明的字段留在待核列。

## 从定义转查已装装备

先按类别找 `instance_type`，点 `instance_slots` 看社区槽表。链接空白表示这里没有对应的公开槽表项。查同一把竿上装了什么，先看[竿实例的线和轮引用](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/csnames.go#L22)。额定强度在物品定义里；当前强度要查已绑定的那个实例。

社区[按实际类型查槽后填工艺和耐久](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L577)。`hjilekjlgbk` 与 `nmidlgejlcp` 分开写。恢复物品时，还会[分别处理创建标记、更新标记和状态位](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L1368)。如果数值已下发而手感没变，先核新实例是否替换了旧配置，再查公式。

## 怎么核对

[复验步骤](verification.md)给出静态库哈希、只读查询、预期结果和社区测试。客户端证据分别标出静态读取、本轮离线实测和已有离线记录。推断另标；官服任务判据和磨损下发规则仍待核。

想了解怎么选证据，可以看[公开的逆向方法论](https://github.com/PrivateLiang/rf4-reverse-engineering-methodology)。

这不是全量语义还原，而是一份按类别拆分的字段路径底表，标出已有社区读法和待核缺口，供后续按需补证。
