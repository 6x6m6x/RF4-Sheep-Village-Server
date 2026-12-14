# 文档索引

仓库根目录的 [README](../README.md) 是项目入口，本文档目录汇总部署、实现、玩法和开发资料。

文档中心以本仓库 `docs/` 目录为准。

## 使用与部署

- [部署指南](deploy.md)：构建、配置、初始化、启动、客户端接入与安全约束。
- [Docker Compose 部署](../docker/README.md)：多服务容器、本地与局域网接入、存档和更新。
- [Docker 单容器部署](../DOCKER.md)：单镜像构建、必需配置与数据卷。
- [客户端兼容性检查清单](client-checklist.md)：登录、会话、玩家状态、钓鱼、物品与经济等回归项。
- [管理控制台](admin-console.md)：launcher 内嵌 Control Deck 的功能与 API。
- [静态数据隔离](static_runtime_isolation.md)：可写玩家库与只读静态目录的运行时隔离模型。

- [奖赏奖杯与卡牌发放使用手册](reward-trophies.md)：后台按中文名/ID 搜索并发放奖杯、
  卡牌副本规则、幂等与审计说明。

## 架构与实现

- [架构与实现概览](architecture.md)：组件关系、当前主链路、目录结构与已知边界。
- [机制代码索引](mechanism-map.md)：机制 → 入口文件、入口函数与测试；只给指针，不复制规则。
- [钓鱼机制](gameplay.md)：鱼群分布、吃饵偏好、天气鱼口、饵料消耗和实现边界。
- [游戏内查鱼：坐标](fish-query-coordinates.md)：查鱼回复里坐标口径与地图落点换算。
- [游戏内查鱼：水域](fish-query-water.md)：查鱼回复里水域/深度口径与工具用法。

- [Chat localization](chat-localization.md): language selection, localized notifications and gear assistant commands.

## 机制专题

单个机制的实现边界与验收口径。新增一份，必须回到本文登记（归属规则见
[领域文档约定](agents/domain.md)）；玩法总纲仍在 `gameplay.md`，这里不复制。

- [钓获结算事务](catch-settlement.md)：鱼 GUID 回执、同事务提交范围与失败重试。
- [钓鱼状态恢复](fishing-state-recovery.md)：快照、重连与未结算鱼的恢复路径。
- [护网与钓获记录同步](keepnet-synchronization.md)：入护、记录与库存一致性。
- [当前装备的技能加成](equipped-fishing-skills.md)：装备加成如何进入判定。
- [官方投距技能效果对照表](cast-skill-official-effects.md)：skill_cast_effect_def
  的官方文案提取方法与逐节点对照。
- [欢乐时光](happy-hour.md)：计时口径、加成数值与资格持久化。
- [战利品箱](loot-box.md)：开箱产出与发放口径。
- [弹弓投掷视觉](slingshot-throw-visual.md)：投掷外观与服务端校验的边界。

## 内容与经济

- [商店目录](shop_catalog.md)：货架解析顺序、覆盖规则与支持范围。
- [个人中心](portal.md)：角色资料、余额、会员购买与身份边界。
- [咖啡厅订单](cafe_orders.md)：订单生成、后台悬赏覆盖、交单事务与迁移兼容说明。

## 开发与协议

- [调试工作流](debugging-workflow.md)：本地调试、日志和协议排查流程。
- [官方协议工作坊](official-protocol-workshop.md)：协议观察、记录和整理资料。
- [钓鱼全链路分析（2026-11-07）](analysis-fishing-chain-2026-11-07.md)：一次性排查快照，
  含历史事故过程与行号，会过期；结论以代码与能力契约为准。
- [实测博鱼过程对装备磨损的影响分析（2026-11-11）](实测博鱼过程对装备磨损的影响分析.md)：
  一次性分析快照，官服抓包对拍磨损口径的证据源；结论已正式化为
  specs/changes/wear-fight-time/spec.md。
- [鱼的作用力对拍：官服抓包 vs 模拟器（2026-11-11）](根据实测包的鱼拉力修改后续建议.md)；
  后续方案见 [鱼拉力 P3 方案（存档，未开工）](鱼拉力P3方案-未测种覆盖与模型精化.md)。
- [14/7 路亚深度字段实证分析与口径修正（2026-12-07）](analysis-lure-depth-from-14-7-2026-12-07.md)：
  三份回环抓包确认 f1/f10 语义，区分相对水层与绝对饵深；结论落到
  specs/changes/lure-depth-from-14-7/spec.md。
- [浮水型鱼形硬饵收线不下沉分析（2026-12-08）](analysis-floating-lure-retrieve-sink-2026-12-08.md)：
  一次性逆向/实测快照，解释 wire f1 作为下沉系数的消费链；结论落到
  specs/changes/lure-retrieve-sink-f1/spec.md。

- [右侧小地图缩放持久化分析（2026-12-11）](analysis-minimap-zoom-persistence-2026-12-11.md)：
  一次性抓包/逆向快照，确认缩放走 4/10 上报、纸地图 wire field0 下发；结论落到
  specs/changes/minimap-zoom-persistence/spec.md。

### 搏鱼物理与发鱼分析快照

一次性分析快照，会过期；结论以代码与能力契约为准。

- [搏鱼物理：总览与问题清单（2026-11-07）](analysis-fish-fight-physics-2026-11-07.md)：
  上鱼→轨迹→拉力→双方耐力四篇的入口篇。
- [搏鱼物理 1/4：鱼的运动轨迹（客户端 Fish AI）](analysis-fish-fight-physics-fish-ai-2026-11-07.md)。
- [搏鱼物理 2/4：动作拉力与线物理](analysis-fish-fight-physics-pull-line-2026-11-07.md)。
- [搏鱼物理 3/4：鱼的耐力（stamina）机制](analysis-fish-fight-physics-fish-stamina-2026-11-07.md)。
- [搏鱼物理 4/4：玩家耐力/体力条（308.f0）](analysis-fish-fight-physics-player-energy-2026-11-07.md)。
- [客户端搏鱼与装备计算证据（2026-12-05）](analysis-client-fight-equipment-evidence-2026-12-05.md)：
  客户端 4.0.25034 的泄力曲线、装备版本刷新与断件选择证据补充，关联 #402。
- [装备损耗显示一致性排查（2026-12-14）](analysis-reel-rod-wear-display-2026-12-14.md)：
  四份解密抓包 + 实测库定位组件页不随磨损刷新的根因（子件版本戳恒 0），
  澄清顶层/子件口径与一位小数精度；结论落到
  specs/changes/reel-rod-wear-live-update/spec.md。
- [PR#285 合并后发鱼分布分析（2026-11-08）](analysis-pr285-fish-hunt-distribution-2026-11-08.md)：
  钩型嘬饵/四阶段大鱼狩猎/蓝冠天命。
- [PR#304/#305 合并后发鱼逻辑分析（2026-11-09）](analysis-pr304-pr305-fish-hunt-spawn-2026-11-09.md)：
  钩型确认修复 + 海图声呐狩猎。
- [rf4almanac 重量数据整理与可用性分析（2026-11-08）](analysis-rf4almanac-weight-2026-11-08.md)；
  抓取与许可声明见该文「抓取与许可声明」一节。
- [鱼口配置叠加/覆盖关系调查（2026-11-10）](后台配置对发鱼流程影响的调查.md)。
- [路亚秒脱钩归因分析（2026-11-12）](路亚秒脱钩归因分析-2026-11-12.md)：模拟器脱钩
  间隔双峰签名 × 官方 lure2 抓包运行位对照的证据源；结论已正式化为
  specs/changes/lure-fight-mount-flags/spec.md。
- [升级礼物卡片机制（完整还原）](LEVEL_UP_GIFT_CARDS.md)。
- [咬钩→搏鱼→断线全链机制与模拟器差异分析（2026-11-12）](analysis-bite-hook-fight-line-break-2026-11-12.md)。
- [客户端"脱钩/断线"本地判定机制专项调研（2026-11-12）](analysis-client-line-break-detection-2026-11-12.md)。
- [四类钓法状态门与路亚线杯状态排查（2026-11-12）](analysis-fishing-method-state-gates-2026-11-12.md)。
- [浮钓顺水漂流不发鱼排查（2026-11-12）](analysis-float-drift-fish-spawn-2026-11-12.md)。
- [鱼脱钩（跑鱼）客户端/服务端判定机制分析（2026-11-12）](客户端结算脱钩逻辑分析.md)。
- [入水证据官方报文核验与浮钓顺流修复方案（2026-11-13）](analysis-inwater-evidence-packet-verification-2026-11-13.md)：
  六份官方 pcap 全量解码 14/7 f5 位序；浮钓顺流/下沉与 14/3 入水证据修复
  （P1/P2/P3）的依据与方案存档。
- [搏鱼脱钩根因与修复整体方案（2026-11-13）](搏鱼脱钩根因与修复整体方案-2026-11-13.md)：
  海鱼静态参数缺口的根因定量与落表方案；结论已正式化为
  specs/changes/fight-statics-official-tables/spec.md。
- [路亚脱钩率归因收敛：咬饵≠咬钩（2026-11-16）](路亚脱钩率分析-2026-11-16.md)：
  客户端两阶段模型（f0=1 叼住吐出 / f0=2 真脱钩）；结论已正式化为
  specs/changes/lure-f0-1-silent-spit-out/spec.md。
