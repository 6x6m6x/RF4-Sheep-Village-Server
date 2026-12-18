# 路亚表水扑饵

Status: done

## Problem Statement

玩家提供的视频在约 27.3 至 27.8 秒显示狗鱼在假饵处破水、竿尖受力、鱼落水。原来的鱼种动作只区分搏鱼方式，没有区分咬中表水拟饵与水下拟饵的开场。另有一处冲突，眼点丽鱼的精确清单列出了三款犬步饵，动作条件却要求所有拟饵都出现 Jig 阶梯。查鱼助手也一律按半水阶梯推荐这三款饵。

## Solution

判中鱼后，根据实际钩饵、最近一次实测饵位和鱼种选择扑咬、短促翻水或贴水追咬。水下、已离水、位置不明以及只有渔获记录而缺少动作依据的组合保留原有行为。眼点丽鱼可以用表水硬饵正常收线进入原有评分，查鱼助手对淡水表水饵按相应水层和收法估算。

## User Stories

1. 使用波扒、犬步等表水饵时，狗鱼和哲罗鱼的第一口与深水咬口有区别。追咬的鱼仍可按本来的习性横切、翻滚或下潜。
2. 只对当前钩上的目标拟饵生效。换竿、重抛和装饰组件不能把上一次判定带给其他鱼。
3. 同一尾待确认的鱼重推时复用判定。已经中钩的鱼重连后不再额外演一次扑饵。
4. 在埃尔克湖查询眼点丽鱼，X-Walker 推荐表水收线，Finesse Micro Jig 仍推荐阶梯。

## Implementation Decisions

- [事实] 客户端 4.0.25034 将 100 至 105 与 300 系搏鱼动作分池。306 需近水面并满足客户端状态，行时长乘 0.01。310 至 312 不进入下发池。见[鱼类动作分析](../../../docs/analysis-fish-fight-physics-fish-ai-2026-11-07.md)。用工具按类核对 14/14 的 fgogccpglhb 和 oiikpeaajln。在现有 27.f21 中追加限次行，保留原始行及其张力比例，不改变协议。
- [事实] 14/7 的实测 f1 可在水面略为正值，名义水层无法区分浮饵和离水。见[实测水层分析](../../../docs/analysis-lure-depth-from-14-7-2026-12-07.md)。[假设] 用现有水面容差向下对称扩展至水下 15 厘米，并沿用 3 秒上报有效期。
- 用钩饵快照的品类 17 和类型 5（波扒、犬步等）或 10（鼠、松鼠等）判定。X-Walker 虽以 plug_w 开头，也按定义归类。缺类型时仅回退可识别的表水前缀，不能将 popper_ 开头的鼠饵当成普通波扒。饵身长度沿用判鱼读取的 hkgndoipdlc，不改资格任务的长度判据。
- 鱼种间只共享原有曲线基准。复制本种权重最高的 105，将速度下限收至该行上限的 90%。需要翻水时复制 306。两条新增行分别用优先级 100 和 101，均限用一次。常见狗鱼另复制一次优先级 99 的 104，供 105 运行时选择。保留原始行、体力及张力比例。诊断开关 fight_curves_fixture 仍优先。306 可能稍后才满足条件，也可能全程不触发。
- 当前竿的实测状态在重抛时清空。普通判鱼、指定鱼种和多钩使用同一时刻的表层状态，按各自钩饵决定动作。pending_json 保存可选的 surface_bite 与 small_topwater，旧档缺省关闭。已确认中钩的鱼用不含扑咬的副本恢复推送。无表结构或静态库变更，回退时旧版本忽略新标记。
- 仅眼点丽鱼的两份内置条件明确增加“或使用表水硬饵收线”。这条路径要求单一类型 5 拟饵、有效表层位置、0x400 收线且无入水回摆。动作上报缺失仍按原有中性规则处理。严格清单内容、后台覆盖、轮换、禁饵和权重公式都保留。查鱼仅在查询上下文中假设表层收线，不向玩家竿写入坐标。

### 鱼种和时长

[假设] 以下秒数用于区分手感。来源没有提供官服时长或起跳概率。所有 32 种都要先通过原有判鱼链路，22 种可优先翻水，10 种仅调整咬口。其余 221 种沿用原动作。

| 表现 | 105 咬口（秒） | 306 翻水（秒） | 鱼种 |
| --- | --- | --- | --- |
| 上冲扑咬 | 0.60–0.75 | 0.30–0.50 | 常见狗鱼 |
| 强烈扑咬 | 0.30–0.50 | 0.30–0.50 | 哲罗鱼、银鳟鱼、赤梢鱼 |
| 快速截击 | 0.20–0.40 | 0.14–0.25 | 大口黑鲈、小口黑鲈、斑点黑鲈、眼点丽鱼、条纹狼鲈、杂交条纹狼鲈、诸子鲦、鳟鱼、虹鳟、堪察加虹鳟 |
| 轻翻抢食 | 0.15–0.30 | 0.08–0.14 | 金眼狼鲈、蒙古红鲌、粉鲑、大麻哈鱼 |
| 小饵抢食 | 0.15–0.30 | 0.08–0.14 | 茴鱼、东西伯利亚茴鱼、北极茴鱼、马苏大麻哈鱼（onkor_mg） |
| 贴水追咬 | 0.35–0.65 | 沿用原池 | 鲈鱼、北极红点鲑、花羔红点斑鲑、白斑红点鲑、细鳞鲑、图们江细鳞鲑、斑点雀鳝、大西洋鲑 |
| 小饵轻啄 | 0.12–0.24 | 沿用原池 | 蓝鳃太阳鱼、圆腹雅罗鱼 |

- [假设] 小饵两组只用实长已知且不超过 4 厘米的类型 5，当前库包括 Orig Popper 4 和 UL Popper。其余类型 5 不限制尺寸。
- [假设] 类型 10 只给常见狗鱼、哲罗鱼、银鳟鱼、堪察加虹鳟、两种细鳞鲑、北极红点鲑、花羔红点斑鲑、白斑红点鲑、大麻哈鱼和粉鲑追加动作。它们各有该类型的游戏饵效记录。资料中的仿鼠飞蝇和游戏中不同尺寸的仿生硬饵不能一一对应。

### 资料核对与实机对照点

[事实] 本次只读检查 server_data/static.sqlite3。species_weight 中有 253 种鱼，153 款表水拟饵分为 132 款类型 5 和 21 款类型 10。companion_bait_fish 中 111 款饵关联到 86 种鱼，合计 1,750 对。再按商品名与 loc_bait_fish 精确匹配，另有隆头鳟，共 87 种。下列 SQL 可复查第一组统计。

```sql
WITH surface AS (
  SELECT item_id FROM item_def
  WHERE category = 17 AND json_extract(attrs_json, '$.mbemakijdeh') IN (5, 10)
)
SELECT COUNT(DISTINCT s.item_id), COUNT(DISTINCT f.bait_id),
       COUNT(DISTINCT f.fish_key), COUNT(f.fish_key)
FROM surface s LEFT JOIN companion_bait_fish f ON f.bait_id = s.item_id;
```

[推断] 这些关联说明该鱼和该类饵有记录，不能据此推算腾跃概率。32 种均有类型 5 关联，鼠饵组另有类型 10 关联。其余有记录的 55 种暂未追加动作。例如红大麻哈鱼、塞凡湖鳟、隆头鳟有推荐饵或渔获，缺少相符的攻击过程依据。单纯巡游露背、被钩后洗鳃和落水时的水花也不算扑饵证据。

以下为玩家记录或建议的对照组合。钓点会变动，未把坐标、收线速度或渔获率写入游戏。

| 地点 | 鱼种与验证方法 | 资料能证明什么 |
| --- | --- | --- |
| 下通古斯卡河 154:168 | 常见狗鱼、粉鲑，先试犬步收线，再换水下饵对照 | [RF4MAP 粉鲑记录](https://rf4map.ru/fish/26)列出表水饵及此点兼中狗鱼，玩家视频是狗鱼动作的直接依据 |
| 下通古斯卡河 158:141 | Orig Popper 4-F006，50 加 Shift，比较粉鲑和细鳞鲑 | [玩家原帖汇总](https://t.me/s/rf4map?before=66212)有具体饵、手法和鱼种，不能区分每尾的动作 |
| 白河 72:40 | Orig Popper 4-F005，朝水中石头尖端抛投，犬步收线 | [RF4MAP 诸子鲦记录](https://rf4map.ru/points/842)给出此点、饵型和手法 |
| 埃尔克湖 114:106 | 用 X-Walker F100-07 与 Finesse Micro Jig 1/8 oz 002 交叉检查 | [12 月 12 日的眼点丽鱼记录](https://rf4intel.com/spots/vk-rr4pepper--226684710_67659/)仅确认地点、鱼种和速度 50。两款饵来自本仓库精确清单 |
| 亚马河 | 马苏大麻哈鱼，比较 4 厘米与 7 厘米波扒 | [游戏鱼种资料](https://guodiao4.com/fish/onkor-mg/)列有 Orig Popper，[日本管理钓场实钓](https://tsuriasobi.net/lure/lure-3539/)记录山女鱼接近波扒和水面抢食。只将小饵反应用于陆封型 |

### 动作依据与限制

- 游戏内依据包括玩家狗鱼视频和[赤梢鱼社区攻略](https://rf4rybalka.ru/ryby/%D0%B6%D0%B5%D1%80%D0%B5%D1%85/)。后者分别提到攻击时转身溅水、跃出以及中鱼后的挣扎，也列出了 X-Walker 和 Orig Popper。[官方指南](https://rf4game.com/userguide/)没有给出各鱼种扑饵时长表。
- [哲罗鱼向导记录](https://fishmongolia.com/taimen/)和[银鳟表水实钓](https://alaskaflyfishinggoods.com/how-to/alaska-fish-a-fishing/the-coho-a-users-guide/)明确描述攻击时可整鱼出水。大口和小口黑鲈有[表水攻击影像说明](https://www.wired2fish.com/fishing-videos/bass-topwater-blowups-montage-largemouth-and-smallmouth-mix)，另参考[斑点黑鲈](https://www.bassmaster.com/how-to/news/sorting-out-spots/)、[佛州鱼类和野生动物保护委员会的眼点丽鱼用饵说明](https://myfwc.com/fishing/freshwater/fishing-tips/butterfly-peacock-bass/)、[俄克拉荷马州表水路亚资料](https://www.wildlifedepartment.com/fishing/resources/learn-fish/popular-lures/topwater)和[诸子鲦表层钓法](https://www.anglingtimes.co.uk/advice/tips/how-to-catch-chub-on-lures/)。
- [粉鲑、大麻哈鱼及花羔红点斑鲑扑波扒](https://www.hatchmag.com/blog/salmon-poppers/771776)、[鳟类追波扒](https://www.tu.org/magazine/video-spotlight/video-spotlight-once-you-pop-you-cant-stop/)、[褐鳟追鼠饵](https://midcurrent.com/techniques/here-comes-the-boom-how-to-fish-with-mouse-flies/)、[堪察加仿鼠饵实钓](https://news.orvis.com/fly-fishing/pro-tips-four-hot-ways-to-fish-a-mouse-pattern)、[白斑红点鲑及虹鳟](https://www.chavanga.com/post/2017/07/31/kamchatka-fishing-options)、[细鳞鲑](https://www.taimenlodge.com/river-guide/mongolian-lenok/)支持区分追咬和翻水。同属鱼种间的力度和节奏属于推断。
- [蒙古红鲌水面系钓法](https://www.diaoyur.com/yu/mengguhongqibai)、[北极茴鱼跃食昆虫](https://www.awc.adfg.alaska.gov/index.cfm?adfg=wildlifenews.view_article&articles_id=527)、[蓝鳃太阳鱼上冲咬小波扒再下潜](https://archives.outdoornebraska.gov/s/nebraskaland/item/1453)和[圆腹雅罗鱼表层取食](https://ipae.uran.ru/sites/default/files/publications/ipae/1328_1988_AndreyashkinEtAl.pdf#page=175)提供较轻动作的参考。另两种茴鱼类推，只用于小型拟饵。
- [河鲈与狗鱼的不同追饵表现](https://sfish.ru/uploads/_pages/1872/03-2019_ipad.pdf#page=14)、[北极红点鲑](https://ahrexhooks.com/2020/05/29/greenland/)、[斑点雀鳝](https://kayakanglermag.com/tactics-skills/tactics/spotted-gar/)和[大西洋鲑个例](https://www.fishmadman.com/archives/testimonial/30-lb-salmon-caught-on-high-viz-green-tube-bomber)只用于追咬参考。鱼中钩后才跳或偶发跃食，均不提升翻水优先级。

## Testing Decisions

用真实静态库名册构建并编解码 14/14，逐种对照表水和水下的原始动作、体力、张力及限次。另测 14/7 边界、实物挂载、重抛、钩饵归属、诊断模式和保存恢复。首次推送、未确认重推和中钩重连经测试隧道解码校验鱼与钩的 GUID。眼点丽鱼在修正前两种模式的三款犬步饵均被拒，查询回信错误显示“阶梯”。回退相应改动后测试应再次失败。

[事实] TestTopwaterStrikeLureCatalog 对 153 款饵逐一创建物品、解析挂载属性并往返存档，检查 253 种鱼共 38,709 个动作选择组合。其中有 13 款小饵、119 款其他表水硬饵、21 款大型仿生饵。TestTopwaterStrikesAcrossRoster 另对各鱼种编解码水面和水下两份消息。全组合检查不模拟渔获率。

实机仍需分别记录饵点第一次水花、竿尖受力及后续洗鳃的时序。服务端测试只证明动作参数被正确下发。

### 常见狗鱼的咬饵上冲

玩家实测 147 尾常见狗鱼使用表水拟饵，都没有看到整鱼腾空。旧开场 105 只有 0.30–0.50 秒，方向系数为 −0.5 至 0.5，允许鱼头向下。以下地址来自 [4.0.25034 同一哈希的客户端](../../../docs/analysis-client-fight-equipment-evidence-2026-12-05.md)，均为 GameAssembly.dll 的 RVA。

- [事实] `0xe27290` 只收 100 至 105，`0xe27180` 将 309 收进搏鱼池。105 在 `0xbccd4e` 判断采样时长，只有大于 0.5 秒才会继续。在 `0xbccd84` 读取当前池，`0xbcceda` 通过同一选择器调度子动作。提高 309 的优先级无法让 105 选到它。
- [事实] `0xff3f20` 依次读取动作行。105 在 `0xbcc95b`、104 在 `0x14a4a59` 取 f10、f11，按上下限采样并限制在 ±0.975，乘以 90° 后调用 `0xbeb750`。在水平朝前的模拟输入下，正值使方向向上。105 还在 `0xbcd3fb` 调用水层修正，104 在 `0x14a4e15` 传出向量。
- [调校] 仅限原先符合表水判据的常见狗鱼。开场 105 时长改为 0.60–0.75 秒，和新增的 104 一样将 f10、f11 设为 0.65、0.90，对应局部上仰 58.5°–81°。104 仅限一次，保留原池时长和力度，优先级低于开场 105。两者可以同时运行，时长不能相加。没有对应原行就不补造。其他鱼种和搏鱼池不变。
- [回归] `TestPikeTopwaterApproach` 检查普通表水饵、鼠饵、水下和其他鱼种，`TestTopwaterStrikePendingPush` 检查首次下发、未确认重推和已中钩重连。离线模拟使用本地测试隧道中的 14/14 数据，执行客户端选取、方向和计时逻辑。环境查询、虚方法绑定、Unity 回调及未提前结束的条件由模拟器提供。
- [模拟] 105 的 0.5 秒门槛检查启动时采样的总时长。符合条件时，首个计时步前就能收到 104 的向量。另有独立的选择条件，`0xc52a90` 处的权重因子为 `clamp01((输入8 - 0.5) * 2)`。其余输入固定时，输入 8 为 0.5 选到 100，为 0.50001 选到 105。内部输入 8 的物理含义待核对。改变钓组回调的类型值或标志 13 时，104 的输出仰角可能被限制在约 20° 或不超过 60°，不能把配置角度当作实际出水角度。
- [待验证] 实机记录鱼体离水、碰饵、竿尖受力和落水顺序。上仰向量无法单独证明鱼体破水，只有水花或中钩后才洗鳃均不算腾空扑饵。

## Out of Scope

除眼点丽鱼增加一条收线准入路径外，不更改鱼种准入、选鱼权重、扣饵、脱钩、渔获结算或客户端。查鱼中淡水表水饵的理论结果可能随模拟水层和手法变化。没有逐种官服动作参数，不能保证客户端触发腾空。
