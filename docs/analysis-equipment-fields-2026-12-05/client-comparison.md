# 先找谁取值，再判断字段是什么意思

对照 RF4 Windows 4.0.25034 与社区提交 [82b99b2](https://github.com/OpenFisherCommunity/rf4_server_simulator/tree/82b99b2e9420a516dcf684c4035b4f0c734e344b)。`静态` 指沿指令查到取值、分支或换算；`离线实测` 指用合成输入执行原版函数。沿用的离线记录另标。社区代码和测试只说明模拟器的行为。

下文的地址是原版模块内的相对地址（RVA）。按[复验页](verification.md)核对版本、哈希和输入。`f0` 指从零起算的第一个传输槽；换了类型，同一个槽号就要重新查。

<a name="a"></a>

## A · 竿型和弯曲

**竿型、调性、额定承力和竿身弯曲，分开查。**

[事实 · 客户端静态] 竿定义类型 12046，实例类型 157。中列列出原版读取点。右列的分组、指数和弯曲作用来自此前的原版离线对照，本轮重核了地址。

| 查什么 | 读哪里 | 看什么变化 |
|---|---|---|
| 有轮还是无轮 | 定义 f0 `fopbhlmkcpe`，`0xe645b3`；在 `0xe6517b` 进入选钓组的调用 | 在竿型 1 至 16 之间逐个试。3、6 选无轮钓组；其余选带轮钓组。带轮竿没装轮也保留这一类型。 |
| 各节怎么分担弯曲 | 定义 f8 `bmmpdijcjdf`，`0xe64243` | 调性从 1 到 4，主弯曲指数依次为 1.6、2.2、2.8、3.4。 |
| 弯曲上限和竿尖加权区间 | 定义 f12 `gfljbilknnn`，`0xe64503`；f14 `hkgndoipdlc`，`0xe64453` | 前者乘运行时比例后参与上限和除数；后者用于划定靠近竿尖的区间。 |
| 局部弯曲权重 | 实例 f7 `ddebfbbjppk`，`0x8796f8` | 社区另把定义同名键读作灵敏度。该实例读取点只说明弯曲权重。 |

[事实 · 模拟器] [竿加成](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/effective_fishing_effects.go#L101) 先读 `dmcgapifbdm[]` 内部的 `fopbhlmkcpe`。这里它选加成类型，和顶层竿型分开。类型 3 把 `oalocpjcokm` 解成单精度数，加到熟练度；类型 4 按整数加技能等级。表里按分支拆行。类型 6、9 虽然也在库里，这段代码没有给出它们的加成算法。

<a name="b"></a>

## B · 竿重和换杯

**同名重量键 `dhlkahnodoo`：竿要除以 1000，轮换杯要做加减。**

[事实 · 原版离线实测] 取已绑定物品的控制器作唯一业务参数，读单精度返回值。竿入口 `0x87c140` 在 `0x87c188` 除以 1000。轮入口 `0x954ec0`，`0xee8933` 扣掉原配线杯重，`0xee8994` 加回已装线杯重。两只杯都有定义。用以下人工输入复验：

| 竿 | 轮 | 原配杯 | 当前杯 | 竿返回 | 轮返回 |
|---:|---:|---:|---:|---:|---:|
| 250 | 0.25 | 0.03 | 0.03 | 0.25 | 0.25 |
| 250 | 0.25 | 0.03 | 0.08 | 0.25 | 0.30 |
| 500 | 0.25 | 0.03 | 0.08 | 0.50 | 0.30 |
| 250 | 0.50 | 0.03 | 0.08 | 0.25 | 0.55 |
| 250 | 0.25 | 0.05 | 0.08 | 0.25 | 0.28 |

[推断] 结合社区[竿](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/wiregen/tables.go#L3004)、[轮](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/wiregen/tables.go#L5046)、[线杯](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/wiregen/tables.go#L1720)的单位说明，竿按克，轮和杯按千克。数值对照证明的是倍率和换杯顺序。用类别 6 定义的 `dlfjnokncfl` 查原配杯；当前杯另查轮实例 f2。

<a name="c"></a>

## C · 泄力和电机

**轮有两条门槛。电机也有两个输入。**

[事实 · 客户端静态] 看普通档，先从 `6:mlfjkaoicdn.omghfmdfjpc` 查额定值。装配在 `0x18781ba` 取类别 9 的定义值，复制到摩擦片实例 `ppibbfgiffa`。轮实例 f3 指向这份配置，`0x954e68` 读的是已绑定的值。

档位在 `0x955e40` 换算，界面 30 对应内部 29。末档写最大有限单精度数。普通档在 `0xa7b670` 取热修正。轮体超载另读轮实例 f0 `nlmnpekipjc`（`0x9557dc`）。

[事实 · 已有原版离线对照] 用比例 10，摩擦片输入给 30、20、0，普通满档基值依次是 300、200、1。热状态从 0 到 1，基值 300 的门槛从 300 降到 285。设轮体门槛 240，其他条件允许时，载荷 240 不提交，241 才提交。详见[社区搏鱼对照](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/docs/analysis-client-fight-equipment-evidence-2026-12-05.md#L20)。

[事实 · 模拟器] [摩擦片](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/reel_performance.go#L271)要区分缺值与磨到零。[轮体强度](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L769)先按已有规格乘轴承耐久；找不到规格时才逐级回退，可能用到泄力。两个数相等，可能是回退造成的。**这不能证明官服也用这个磨损公式。**

[事实 · 模拟器] 社区[按电机类型补别名](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L1125)。表中第一列是这段代码的赋值关系。

[事实 · 客户端静态] 电机装在轮实例 f14。右两列是原版对实例值的处理。装上电机也可以手摇，电动收线还要检查模式和启动状态。

| 类别 81 定义 → 实例 | 客户端读取 | 能确定的用法 |
|---|---|---|
| `afmboidbbaj` → f0 `npnlhobgfen` | `0x952a3e` | 乘 9.8，参与负载减速 |
| `fgkfkgimfgo` → f1 `mbbdpnidheg` | `0xa7febc` | 除以 60，给出速度基数 |

[事实 · 已有原版离线对照] 给长度 12 米、每转收 2 米、满杯、锁轮，上次转速 2、步长参数 0.01、负载系数 1，出线速率清零。f1 固定 120，f0 从 10 改为 5。空载时两组都收 20 毫米；线载 50 时从 10.83 毫米变成零。只试空载查不出 f0 的问题。原始单位【待补】。

<a name="d"></a>

## D · 线组承力

**定义里的额定值、当前实例的强度和真正的断件候选，要分开查。**

[事实 · 静态库] 下表查顶层 `kngaaefkpka`。唯一例外是轮，查 `mlfjkaoicdn.omghfmdfjpc`，它是额定泄力，用于对照缺值。数字都是定义条数。[查询](verification.md#承力)

| 类别 | 定义数 | 没取到这个数 | 数字零 | 正数 |
|---|---:|---:|---:|---:|
| 3 竿 | 1,043 | 0 | 215 | 828 |
| 6 轮：额定泄力 | 720 | 143 | 0 | 577 |
| 11 主线 | 1,044 | 0 | 0 | 1,044 |
| 12 钩 | 1,141 | 0 | 0 | 1,141 |
| 13 成品前导 | 181 | 181 | 0 | 0 |
| 14 连接件 | 42 | 0 | 1 | 41 |
| 15 前导材料 | 193 | 0 | 39 | 154 |
| 57 铅芯线 | 83 | 0 | 0 | 83 |
| 69 飞钓线 | 279 | 0 | 279 | 0 |
| 70 飞钓前导 | 112 | 0 | 112 | 0 |

143 条轮定义的摩擦片对象为 null。181 条成品前导都缺顶层强度键，其中 121 条同时有材料和连接件，8 条只有材料，52 条两者都为空。

[事实 · 模拟器] [成品前导](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/gear_physics.go#L238)先读 `mbnambppbom.kngaaefkpka`；它为正时，才比较 `lbadjgllglo.kngaaefkpka`，连接件为正且更弱才取连接件。自制前导另看[制作时选的材料](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/gear_physics.go#L260)。钩先找[实际挂载的钩及耐久](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/gear_physics.go#L675)，不一定是拟饵原配钩。铅芯线额外两列的来源见[社区测试](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items_leadcore_test.go#L15)：记录过手工补值，断言只查正数。

[事实 · 客户端静态] 要查当前承力，沿实例 `nlmnpekipjc` 找读取点：

| 类别 | 实例类型、槽 | 读取点 | 复查时要分开的情况 |
|---|---|---|---|
| 3 竿 | 157 f6 | `0x87d6dd` | 还乘夹角系数和运行时比例 |
| 11 主线 | 140 f1 | `0x131acd1` | 降额标志单独控制 |
| 12 钩 | 131 f0 | `0x7f2b5c` | 超载检查从 `0x7f2690` 进入 |
| 13 成品前导 | 137 f0 | `0x14acd2c` | 同版本更新可能仍读旧配置 |
| 69 飞钓线 | 12702 f1 | `0xf54f11` | 已核的装配路径上，候选回调直接返回 |
| 70 飞钓前导 | 12703 f1 | `0x5188fc` | 另一个控制器，不能套用类别 69 的回调 |

类别 69、70 的定义列全是零，但两个读取点都从实例取数。要判断某件装备实际能承受多少，还缺它当时绑定的值。类别 69 的结论也不能套到类别 15。

[事实 · 已有原版离线对照] 见[社区版本复验](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/docs/analysis-client-fight-equipment-evidence-2026-12-05.md#L102)：成品前导 12 改 6，同版本仍读 12；版本加一才读 6。

<a name="e"></a>

## E · 拟饵尺寸

**类别 17：拟饵有两列，换列会改变“小拟饵”的筛选结果。**

[事实 · 静态库] 3,178 条拟饵定义，顶层没有 `fopbhlmkcpe`。`gpoaffnjbdo[].fopbhlmkcpe` 属于子钩。2,411 条定义带 `gpoaffnjbdo` 数组，其中 2,099 条含钩对象，共 3,299 个钩。

[事实 · 模拟器] [拟饵类型](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/fish_bite_environment.go#L225)读顶层 `mbemakijdeh`。下文 f5、f9 是拟饵定义类型 12025 的槽号，模拟器按键读取 JSON。[咬口](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/fish_bite_environment.go#L237)取 f5 `hkgndoipdlc`，正值限在 2 到 45，否则保留名称推算值。[资格判定](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_rules.go#L680)取 f9 `bbhhojphpfa`，记入挂饵快照，再传给[渔获事件](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_rules.go#L622)。[任务 3102、3301、3402](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_rules.go#L294) 都用到[长度大于 0 且不超过 4](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_classify.go#L216)这个条件。

[事实 · 原版离线实测] 给同一个拟饵控制器绑定定义，分别调用两个取值函数。有意给 f9 零和负数，检查下限。

| f5 | f9 | `0xffcf20` 返回 | `0xffcff0` 返回 |
|---:|---:|---:|---:|
| 10 | 2 | 0.10 | 2 |
| 20 | 2 | 0.20 | 2 |
| 20 | 4 | 0.20 | 4 |
| 20 | 0 | 0.20 | 1 |
| 20 | −1 | 0.20 | 1 |

[事实 · 客户端静态] 在 `0xffcf68` 核 f5 的除数：100。场景拟饵的 `0x85cb7e` 也用 100。社区[槽表](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/wiregen/tables.go#L1397) 对该项写的是 1000。f9 在 `0xffd0ad` 与 1 取较大值。**这只能说明两个函数用法不同。f9 的物理含义、官服任务的判据仍待核。**

[事实 · 静态库复算] 两列在 3,015 条定义上数值不同。分别把两列原值代入同一个长度条件，结果如下：

| 当前用 f9 | 假设改用 f5 | 定义数 |
|---|---|---:|
| 通过 | 通过 | 327 |
| 通过 | 不通过 | 2,422 |
| 不通过 | 通过 | 1 |
| 不通过 | 不通过 | 428 |

**2,423 条定义会改变这一个条件的结果。** 这里没有套用咬口的限幅、其他任务条件或玩家的挂饵记录；这个数不能当成错判的任务数。

[推断] 先核对面板明确标注尺寸的拟饵，尤其是两列落在门槛两侧的型号。若要改资格逻辑，还要区分新挂饵与已保存的快照。[复算与五组社区函数对照](verification.md#拟饵)

<a name="f"></a>

## F · 线径和终端配件

**同一个长度键，先分物品类别，再分定义和实例。**

[事实 · 客户端静态] 下表给出 `hkgndoipdlc` 的具体处理点。沿取值往后查除法，再看后面有没有偏移或另一个分支。除数可以直接核，物理单位要另找依据。

| 类别 | 从哪取 | 这条路怎么用 |
|---|---|---|
| 3 竿 | 定义 | `0xe64453` 取竿长，参与竿尖加权；社区按米读 |
| 13 成品前导 | 定义 | `0x14ad498` 除以 100；浮漂钓组在 `0x720c14` 除完另加偏移 |
| 17 拟饵 | 定义 | `0xffcf68` 除以 100，见 E |
| 27 鱼饵 | **实例** | `0xf7b996` 除以 1000 |
| 28 漂 | 定义 | `0xa2fe08` 除以 100 |
| 29 坠 | 定义 | `0x67ffc7` 除以 1000；有分支跳过这步 |
| 38 打窝火箭 | 定义 | `0x5a34c8` 除以 100 |
| 44 助投漂 | 定义 | `0x13e8598` 除以 100 |
| 70 飞钓前导 | 定义 | `0x518988` 除以 100 |

[事实 · 原版离线实测] 类别 27 的控制器在 `0xf7b98e` 读实例。固定实例为 25，把定义从 10 改为 50，两次都返回 0.025。保持定义为 50，只把实例改为 40，结果变为 0.040。

[事实 · 模拟器] [资格模块](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_rules.go#L688)则从定义取毫米数。两处是否相等，要看实例怎么填。

[事实 · 客户端静态] 以下计算都出现除以 1000，但输入不同：

| 类别 | 字段 | 处理点与限制 |
|---|---|---|
| 11 主线、69 飞钓线 | 定义 `ciichedlnjh` | 主线绘制 `0x139b738`；飞钓线 `0xf54fc3` 另有下限 |
| 12 钩 | 定义 `najajfakhdo`、`ijbjficbhog` | 钩长 `0x7f2528` 后还有系数；钩重 `0x7f2343` 后有下限 |
| 17 拟饵 | 定义 `dhlkahnodoo` | `0xffc24b` 先与另一项相加再换算 |
| 27 鱼饵 | 实例 `ijbjficbhog` | `0xf7b876` 后有下限，原始单位待核 |
| 28 漂 | 定义 `jpaemlfkohn` | `0xa2f808`；社区用作抛重，不能据此推吃铅量 |
| 29 坠、44 助投漂 | 定义 `dhlkahnodoo` | `0x6804f1`、`0x13e85f8` |
| 31 食笼、38 打窝火箭 | 定义 `ijbjficbhog` | `0x146ed58`、`0x864328`；装料后的总重另算 |

[推断] 要给界面标单位，先对照同类的面板或带单位的消费代码。只见到除法的项，保留除数就够了。鱼饵旧字段名 `Flavor`、主线的 `lgjeahdobch` 和线杯容量系数，也都应先看具体用法。
