# 装备载荷与断损 / 高频陷阱清单

> 用法：改轮子泄力、线载、断线扣米、搏鱼磨损、耐久与修理时对照本页。
> 机制入口见 `docs/mechanism-map.md`；断竿/跑鱼的终态清理见 `settlement-and-idempotency.md`。

## 1. 量纲：牛进、公斤比

- ✅ 客户端上报的鱼拉力是**牛**，服务端换算成公斤力后再与泄力、锁轮承力比较；
  这条边界由 `TestFightReelWearBoundaryUsesKgfNotNewton` 锁定。
  - ❌ 把牛数直接当公斤灌进磨损账 → 任何 ≥ 约 0.3kg 的鱼都判超限，全程打滑或全程过载
    （`specs/changes/reel-wear-pull-unit` 的实测根因）。
- ✅ f8 有统一上下限：下限 `fishPullFloorN = 0.05N` 只防浮点归零，上界
  `fishPullCeilingNPerKg = 40×g ≈ 392N/kg` 兜住 Force 残留与 tunable 误配；
  官方分支与 legacy 分支都必须过 `fishPullFinalize` 收尾，由
  `TestSmallFishPullStaysPhysical`、`TestSmallFishPullClampsAbsurdForce`、
  `TestLegacyModelClampsAbsurdForce` 锁定。
  - ❌ 固定 0.5N 下限 → 几十克小鱼被抬回大鱼量级（PR #516、PR #645 连踩两次）。
  - ❌ 只在官方分支钳制、legacy 分支提前 return → `fight_legacy_model=1` 时异常 f8 直接下发。

## 2. 断线按实际放线量扣

- ✅ 断主线、剪线都扣**实际放出米数**，扣线与终态清在同一次事务里
  （`breakLineOrRodWithLineOut`、`lineLossTx`、`cutLineTx`）。
  - ❌ 按线杯容量或配置上限扣 → 只放了 5m 却掉 100m（`specs/changes/line-break-loss-m`）。
- ✅ 断竿也只扣 17/9 上报的放线米数，扣剩的线与渔轮一样留在断竿上
  （`breakRodTx`，`specs/changes/rod-break-line-out-loss`）；未上报时主线一米不扣。
  - ❌ 断竿把整卷主线一起销毁 → 断的是竿梢，杯上的线没断，惩罚与事实不符。

## 3. 14/8 负载仍只观测

- ✅ 搏鱼期的 14/8 负载只做字段观测（`reel_load_probe.go`），不参与磨损与结算；
  关掉开关只是少几个诊断字段。
  - ❌ 拿字段语义尚未定案的负载去调结算 → 一次观测误差直接变成经济结果。

## 4. 轮体耐久是零件汇总

- ✅ 轮体耐久由零件寿命汇总（`reelPartWearFor` → `recalcReelBodyDurability`），修理按零件计价。
  - ❌ 直接加减轮体耐久 → 与零件表对不上，修理后出现"已修好但寿命仍坏"。

## 5. 磨损只按受力时间扣（官服抓包口径）

- ✅ 零件磨损唯一来源是搏鱼受力秒数（14/8 真实间隔，`fightReelWear.StressSecs`）；
  空竿、抛竿、等待、收线零磨损（官服 92s 空竿收线全零件零磨损是直接反例）。
  打滑是叠加通道：拉力 > 泄力×1.05（门槛 tunable `reel_slip_deadband_ratio`，官服
  1.04× 零磨损样本）才磨摩擦片，速率对齐官服实测 0.01%/41.7s。
  - ❌ 加回"每抛一竿扣一笔"的基准 → 轮油比官服快 ~90×（`specs/changes/wear-fight-time`）。
  - ❌ 恢复锁轮烧穿曲线 / 泡水 / 断件冲击磨损 → 全部无官服数据，已删（2026-11-11 裁定）。

## 6. 搏鱼中下发的形状是裸部件子树

- ✅ 搏鱼中每 ~2s 中途落库 + `Push4_22Trees` 发**裸部件子树**（官服搏鱼 4/22 帧逐帧
  验证的形状，客户端按 GUID 原位更新）；竿侧子件耐久靠 `applyRodStressWear` 物化
  落库 + `rebuildRod` 按子件 GUID 合并耐久。
  - ❌ 走全量 4/22（竿+线全树）→ 重建鱼实体，打断冲刺与体力阶段。
  - ❌ 改 `rebuildRod` 时丢掉耐久合并 → 每次快照把竿侧磨损抹回满值。

## 7. 满红不爆只挡断件

- ✅ 钓具助手开关只影响断件判定，不改变磨损累积、跑鱼判定与结算口径
  （见 `specs/changes/gear-assistant-protection`）。
  - ❌ 顺手接成"免磨损" → 玩家可以无限钓不修。

## 8. 断件强度与承力上限

- ✅ 断竿按手柄（f1）耐久计算，炸轮按轴承耐久计算；整体耐久只表达综合磨损。
  - ❌ 把其他部件磨损摊入断竿/炸轮强度 → 非关键部件磨损会改变断件门槛。
- ✅ 竿、主线、前导、轮各自的承力上限取最小值（`gearWeightCapKg`、`gearWeightCapForRig`、`fishWeightCapKg`）。
  - ❌ 只按竿或只按线算 → 换轮后爆线阈值不变，或反之。

## 提交前快速自检

- [ ] 新数值走公斤力口径，没有把牛直接当公斤
- [ ] 断线/剪线的扣米数与实际放线量一致，且与终态清在同一事务
- [ ] 改耐久只改零件汇总，没有单点写轮体
- [ ] 磨损通道只加在受力秒上，没有按抛竿次数/事件扣
- [ ] 搏鱼中下发走裸部件子树，没有全量 4/22
- [ ] 满红不爆改动没有牵连磨损与跑鱼
