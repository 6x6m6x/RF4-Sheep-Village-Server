# 浮水型鱼形硬饵“收线不下沉”问题分析

- 日期：2026-12-08
- 对象：`lureType=4` 浮水型鱼形硬饵（代表：F95，`item_id=plug_s_2360`，`numeric_id=10818`）
- 现象：同一客户端、同一饵，连官服收线会下沉；连当前模拟服务端时静止浮水正常，但收线不下沉。
- 排除项：`iheafmcepej=3.5` 是最大下潜深度/工作水层，不是收线下沉力，本文不把它作为原因。
- 证据来源：当前 IDA 连接反编译（`GameAssembly.dll`，md5 `9f95ebfe4447a0049cef1543a34ab937`）、`ref/dump/dump.cs`、Frida 动态 hook、服务端源码与真机 A/B 实测。

> 本文是一次性分析快照，部分行号与中间方案会过期；结论以 `specs/changes/lure-retrieve-sink-f1/spec.md` 和当前代码为准。

> 证据标记：`[IDA]` 当前 IDA 反编译；`[DUMP]` dump.cs 字段/方法归属；`[FRIDA]` 动态 hook；`[AB]` 用户真机对照；`[SRC]` 服务端源码；`[INFER]` 基于实证的推断。

---

## 1. 结论摘要

1. **根因是服务端拟饵 wire 的 f1 字段被语义冲突占用。**
   服务端历史逻辑把 `ioombppcnlh` 的 `fields[1]`（`nkogmkobfng`，f1）当作“活动钩下标”使用，默认下发 `0`。客户端对 `lureType=4` 的硬饵会把这个 f1 直接写入 `Body.amhomkhedfp`（对象 `+0x30`），作为收线下沉力的核心系数。`f1=0` 时下沉力被压到 0，因此表现为“静止浮、收线不沉”。`[IDA][DUMP][SRC][AB]`

2. **f1 是唯一参与该链路的 wire 物理 float。**
   拟饵 wire class `ioombppcnlh` 共 15 个槽，只有 f1 是物理 float；不存在 f2/f3 等其他服务端物理字段。不同饵之间的沉速差异来自客户端本地 `lures*` AssetBundle 定义表里的 8 个物理属性，而不是服务端多发字段。`[DUMP][SRC]`

3. **f1 不是 Rigidbody.mass，也不是本地密度公式算出的 579.5。**
   `579.5` 来自客户端本地定义对象 `annldpcofdn+0x80` 的密度换算；该值写入的是另一个对象/用途，不能等同 wire f1。真机把 579.5 写进 wire f1 后“能沉但太快”，说明它是量级错误的输入。`[IDA][FRIDA][AB]`

4. **最终修复：活动钩下标迁到独立从表 `lure_state`，wire f1 回归物理参数。**
   启动迁移 00104 把旧 f1 下标回填到 `lure_state(guid,uid,active_ordinal)`，再把 DB 里的 f1 归位到真机标定值 `1.0f`；新建拟饵在创建时直接写物理 f1。`ItemToTree` 不再改写 wire；钩下标与物理参数从此不再共用一个字段。`1.0f` 由真机标定：579.5 太快，2.0 约快 1.41 倍，1.0 接近官服手感；部分饵仍偏快，属于“统一值无法适配全部本地定义表属性”的残留问题。`[SRC][AB]`

5. **f1 的消费公式已拿到，不再是“完全静态不可见”。**
   `Body.gbedjhpgkpe @0x180E46A60` 明文读 `+0x30`，经 `sqrt(f1)` 与一个归一化比值共同决定下沉力。此前“找不到读者”是因为它经接口虚表间接调用，直接查 callers 为空。`[IDA]`

---

## 2. 问题边界与早期排除项

### 2.1 不纳入本问题的因素

| 因素 | 结论 | 证据 |
|---|---|---|
| `iheafmcepej=3.5` | 最大下潜深度/工作水层；消费者不是收线下沉力公式 | `[DUMP][IDA]` |
| 客户端浮力组件 `Buoyancy_FixedUpdate` | 本地水面高度 + 刚体质量的浮力，两服同源，不能解释 A/B 差异 | `[IDA]` |
| `HitController` 的 `AddForce` 冲量 | 咬钩瞬间一次性冲量，方向 y 为正（上弹），不是收线持续下压力；backtrace 中收线期 rope 2261 次、force 1 次 | `[FRIDA]` |
| `LureAsset.physicsProfile` | 鱼形硬饵 `lureType=4` 普遍为空，走运行时 Body/RamBuoyancy，不靠该配置 | `[DUMP][资源解析]` |
| 服务端 14/7 上报字段 | 客户端把结果（Y、水深、动画位）上报服务端，不参与本次下发差异 | `[SRC][IDA]` |

### 2.2 A/B 对照的决定性意义

用户给出的对照事实：

```text
同一客户端二进制 + 同一饵：
  连官服   -> 收线下沉
  连私服   -> 收线不下沉
```

官服抓包不可得，但本地客户端物理两段相同，因此差异只能来自**服务端下发数据**。这推翻了早期“纯本地物理、服务端零参与”的框架。`[AB][INFER]`

---

## 3. 服务端字段映射

### 3.1 拟饵 wire 结构

拟饵实例 wire class：`ioombppcnlh`（class id 141）。关键槽位：

| 索引 | CS 字段 | 含义 |
|---:|---|---|
| 0 | `gpoaffnjbdo` | 钩数组 |
| 1 | `nkogmkobfng` | **f1，物理 float；本次问题核心** |
| 2/3 | guid 类字段 | 对象标识 |
| 4 | 容器类型 | 背包/钓组等 |
| 5 | `iofbjlaadfg` | 数字 id / 本地定义数组下标 |
| 6/7 | 工艺/耐久 | 状态 |
| 8/9 | 时间 | 创建/更新 |
| 10/12/14 | 状态位 | 标志 |
| 11/13 | 对象引用 | 子对象 |

wire 中没有其他参与下沉计算的 float。`[DUMP]`

### 3.2 服务端历史语义冲突

- `ItemToTree` → `materializeInto` 对拟饵只物化 f0 的出厂钩数组。
- 历史实现曾用 `lureActiveOrdinal()` 读 `fields[1].Num`、`applyLureActiveOrdinal()` 写 `fields[1].Num = active`，即 f1 被服务端当作“活动钩下标”使用。
- 新建拟饵默认 active=0，因此当时客户端收到的 f1 恒为 `0`。`[SRC]`
- 现在活动钩下标存从表 `lure_state(guid,uid,active_ordinal)`；f1 只承载物理值。`[SRC]`

客户端却把同一个 f1 当物理系数读，于是形成：

```text
服务端：f1 = 活动钩下标（默认 0）
客户端：f1 = 浮水硬饵下沉系数
```

这就是 A/B 差异的可解释入口。`[DUMP][IDA][SRC]`

---

## 4. 客户端写入链：f1 → Body.+0x30

### 4.1 关键函数

`RF4_Client_FishingScene_LureSimple_jnogceogjjj @0x18085D140` 反编译要点：`[IDA]`

```c
Body_jnogceogjjj(a1, 0);                         // 先设 mass，mass 来自本地定义表索引2

if (*(uint32*)(a1 + 132) <= 1 && *(void**)(a1 + 248) != 0) {
    def = sub_181C0B970(*(void**)(a1 + 248), qword_1840BDAC8);
    isType4 = (fabmjpefgml_edmgbchefjb(def) == 4);
} else {
    isType4 = 0;
}

*(byte*)(a1 + 32) = isType4;                     // 后续消费者只认这个标志

if (!isType4) {
    *(float*)(a1 + 48) = -1.0f;                  // 非饵型4：哨兵 -1.0f
    return;
}

*(float*)(a1 + 48) = *(float*)(def + 128);       // 饵型4：wire.f1 -> Body+0x30
```

偏移对应关系：

| 十进制偏移 | 十六进制 | 字段 |
|---:|---:|---|
| `+32` | `+0x20` | BodySimple 的 type4 标志 |
| `+48` | `+0x30` | `Body.amhomkhedfp`，即 f1 物理系数 |
| `+132` | `+0x84` | 状态 |
| `+248` | `+0xF8` | LureSimple backing field，解析出定义/wire 对象 |

结论：

- 只有 `lureType==4` 才写 f1；其他类型写 `-1.0f` 哨兵且不置消费标志。
- mass 来自 `Body_jnogceogjjj @0x180E44C20` → `sub_1800079E0(2, qword_1840C2770, obj)`，即本地定义表，**不是 f1**。`[IDA]`

### 4.2 与本地密度公式的区分

`annldpcofdn_oojakpgpbha @0x180FFBF90`：`[IDA]`

```text
base = (type==6) ? (density<=0 ? 7800 : 160) : (density<=0 ? 8800 : 160)
annldpcofdn+0x80 = (base - 999) * clamp(|fmgjnbohioc|, 0, 1) + 999
```

F95：`fmgjnbohioc=0.5`、type=4 → `(160-999)*0.5+999 = 579.5`。

这个 579.5 写入的是**客户端本地定义对象同偏移槽**，Frida 实证其写入对象与 `LureSimple.jnogceogjjj` 读取的对象不是同一实例；因此不能把 579.5 当作官服 wire f1。`[FRIDA][AB]`

---

## 5. 客户端消费链：f1 如何进入下沉力

### 5.1 入口

- `Body.fennecbfcfi @0x180E47740`
  - 检查水体条件 `(1 - env+0x20) > 1`
  - 检查 `hbeeipogogh`
  - 检查 `*(byte*)(a1+32) != 0`（正是 type4 标志）
  - 调 `gbedjhpgkpe(a1, dt)` `[IDA]`

- `Body.nhcfbefkjia @0x180E45980`
  - 在状态分支的 `a1+132==0/1` 路径里同样检查 `+32` 并调 `gbedjhpgkpe` `[IDA]`

两者都经接口虚表分发，所以 `get_callers(gbedjhpgkpe)` 为空；这是此前静态漏判的原因。`[IDA]`

### 5.2 下沉力函数

`RF4_Client_BodyPhysics_Body_gbedjhpgkpe @0x180E46A60` 明文多次读 `*(float*)(a1+48)`（f1）。`[IDA]`

按反编译整理为：

```text
S = getter(3, qword_18406B218, body+40)          // 本地定义表属性

u = clamp((S / 0.6 - 1) * 0.5, 0, 1)
K = (u * 9 + 1) * 0.05                           // 0.05 .. 0.5

D = *(float*)(BodyEnvironment + 96)              // +0x60，实测约 1.0
A = (f1 - D + K*f1) / (K*f1)
A = clamp(A, 0, 1)
A = max(0.05, A)

root = sqrt(f1)                                  // f1<0 走异常分支
mass = Rigidbody.get_mass()

limit1 = (mass * 100 * S) / dt
limit2 = max(S, S*S) * A * root * 0.0015 * 0.5 * 999

Fmag = min(limit1, limit2)

if BodyEnvironment+64 != 0 and (1 - BodyEnvironment+32) > 1:
    Fmag *= 0.75

dir = localDirectionFromDefinition                // sub_180E56A50(sub_180007750(...))
force = dir * Fmag
Rigidbody.AddForce_Injected(force, ForceMode=0)   // ForceMode.Force
```

关键点：

- `f1` 同时影响归一化系数 `A` 与 `sqrt(f1)`。
- 当 `f1=0`：代码显式处理除零分支，`A→0`、`sqrt(0)=0`，最终 `limit2=0` → 无下沉力。`[IDA]`
- `S`、`mass`、`dir` 全部来自本地定义表，服务端不下发。

### 5.3 对实测值的解释

| f1 | 预期表现 | 实测反馈 |
|---:|---|---|
| `0` | 下沉力为 0 | 私服原状：收线不下沉 `[AB]` |
| `579.5` | `sqrt(579.5)≈24.1`，约 24 倍量级 | 能沉，但太快 `[AB]` |
| `2.0` | `sqrt(2)≈1.414` | 偏快 `[AB]` |
| `1.0` | `D≈1` 时 `A≈1`、`root=1` | 接近官服手感 `[AB]` |

`BodyEnvironment+0x60≈1.0` 与 `f1=1.0` 对齐，是 1.0 成为合理近似值的强证据；但官服精确值无抓包实证，不能宣称“官服 f1 必然是 1.0”。`[IDA][INFER]`

---

## 6. 本地定义表与“不同饵沉速不同”

### 6.1 位置与加载链

- 磁盘：客户端安装目录下的 `Game/rf4_x64_Data/Data/lures*` AssetBundle（本机绝对路径不入库）。
  - 主表 `lures` 约 157MB，另有 23 个 `lures_*` 系列。
  - UnityFS AssetBundle，Unity `2022.3.62f3`。
- 内存全局容器：`qword_1840E0138`
- 加载：`ggpihadkneh_nkjkfcopapo @0x18111EFE0`
- 取用：`onobdmohahp_hchddbnelpe @0x180644E90`
  - `v5 = *(int*)(a1+88)`，即 wire 的 `iofbjlaadfg` 定义数组下标
  - 从 `list.data + 8*v5 + 32` 取定义对象

这张表纯客户端本地，两服同源；服务端只下发数组下标和数字 id。`[IDA][资源解析]`

### 6.2 F95 解析结果

`numeric_id=10818`，`item_id=plug_s_2360`：

```text
mbemakijdeh   = 4      // lureType
fmgjnbohioc   = 0.5
edfipbganca   = 0.7
ehlkibbjgel   = 0.47
hkgndoipdlc   = 9.5
dhlkahnodoo   = 20.4
iheafmcepej   = 3.5    // 最大下潜深度，本问题排除
bbhhojphpfa   = 4.0
```

`lures_blast` 中 9 个 `plug_s_2360` GameObject，唯一 `lureType=4` 的对象 `physicsProfile=0`，不挂 CL_SLPP_* 软体配置；物理参数走 `qword_18406B218` / `qword_1840C2770` 静态定义表。`[资源解析][IDA]`

### 6.3 为什么统一 f1 无法适配全部饵

- 服务端 wire 只有 f1 一个物理 float。
- 本地定义表里 `mbemakijdeh==4` 的浮水鱼形硬饵有大量种类，8 个物理属性各不相同。
- 公式中的 `S`、`mass`、`dir` 都来自本地表，因此相同 f1 会产生不同沉速。
- 这正是用户反馈“1.0 对部分饵仍太快”的结构性原因。`[DUMP][IDA][AB]`

---

## 7. Frida / 动态实证与纠错轨迹

### 7.1 已坐实的动态事实

| 项 | 结果 |
|---|---|
| `RigLureComplex.heaooloeeab` / `LureComplex.gddgbclmbpf` / `Body.gddgbclmbpf` | 三层力向量逐位相同，纯转发 `[FRIDA]` |
| backtrace 上游 | `HitController.FixedUpdate @0x181016D50`，力是一次性咬钩冲量 `[FRIDA]` |
| 冲量方向 | `[11.122, 3.922, -2.158]`，y 为正，方向向上/前；不是下压力 `[FRIDA]` |
| `MTRope_setLength @0x1812FDA40` | 收线期 2261 次，链路 `FishingSet → RodReelRigFishingSet → RigConnector → MTRope` `[FRIDA]` |
| `oojakpgpbha` | 写入本地定义对象 `+0x80=579.5`，F95 公式完全闭合 `[FRIDA][IDA]` |
| `LureSimple.jnogceogjjj` | 曾实测写入 `+0x30=0`，后在下发 1.0f 后写入 `val=1` `[FRIDA]` |
| `MemoryAccessMonitor` 读断点 | 页监控 arm 成功但 9361 帧零回调，此路无效 `[FRIDA]` |

### 7.2 重要纠错

1. 早期把本地 579.5 当 wire f1 → 错；579.5 写本地定义对象，沉太快。
2. 早期把 `AddForce` 链当收线施力 → 错；它是咬钩一次性冲量。
3. 早期说“只改下发不落库”放在 `materializeInto` → 错；该路径被多条落库逻辑复用。
4. 早期说“静态找不到 +0x30 读者” → 漏判；实际是 `Body.gbedjhpgkpe`，经虚表间接调用。
5. 早期把 `LureAssets.physicsProfile` 当物理主来源 → 对 `lureType=4` 不成立。

---

## 8. 当前服务端修复

### 8.1 干净方案

- 活动钩下标：迁到从表 `lure_state(guid PRIMARY KEY, uid, active_ordinal)`，由装/拆、修复、补饵和 rigmeta 共用。`[SRC]`
- 物理 f1：启动迁移 00104 从旧 f1 回填下标后，用 `json_set` 把 f1 归位到 `0x3F800000`（1.0f）；新建拟饵在创建时由 `materializeInto` 经 `setWireFloat` 写入同一值。`[SRC]`
- `ItemToTree`：恢复纯投影，不再改写 wire f1。钩数组投影仍由 `projectLureHookSlots` 负责。`[SRC]`
- 生命周期：从表以 item.guid 为主键，随物品事务写入；`AFTER DELETE ON item` trigger 清理行，`AFTER UPDATE OF uid` 同步 uid，不留孤儿；靠 `schema_migrations` 保证幂等。`[SRC]`
- 为什么不是通用 `kv`：它只有 `k/v` 两列、无 item 生命周期 trigger，单物品删除会留孤儿键，只能等删玩家时按 `%:uid:%` 清。为什么不往 `item` 表加列：`item` 存所有物品，加拟饵专属列会让非拟饵行带上无意义的 0；项目惯例是 `rod_setting` / `item_damage_log` 这类按 item guid 的从表。`[SRC]`

### 8.2 旧档迁移顺序

```text
DB 打开 → 迁移 00104（建 lure_state、从旧 f1 回填下标、f1 改成 1.0f、挂 trigger）
  → repairLureHookSlots（按剥离映射修正钩数组与从表下标）
  → 常规物品字段修复
```

迁移在 DB 打开阶段完成，钩槽剥离在之后的 `RepairItemPhysics` 中按剥离映射随迁从表下标，避免活动钩仍指向剥离前的旧槽位。`[SRC]`

### 8.3 DB 污染事件与修正

- 中途曾在 `materializeInto` 写死 579.5，误以为“只改下发不落库”。
- `materializeInto` 有 5 个调用点，其中 4 条会随后 `FieldsToJSON` 落库，导致 preview 库 44 个拟饵 f1 被写成 579.5。
- 项目库 `data/rf4server.db` 6 个拟饵 f1 全为 0，未被污染。
- preview 库只读，备份在 `ref/tmp/preview_rf4server.db.bak-20261208-172945`；启动迁移会把这些残留值统一归位到 1.0f。`[SRC][实测]`

### 8.4 验证状态

- `go build ./...` 通过。
- `go vet ./...` 通过。
- `go test ./...` 通过。
- 钩下标单测通过：
  - `TestLureHookSelectionTracksSwapAndRemove`
  - `TestRepairLureHookSlotsAdjustsActiveOrdinal`
  - `TestLureActiveOrdinalMigration`（store 包，迁移 00104）
  - `TestLureActiveOrdinalMigrationRejectsBitPatternAsOrdinal`
  - `TestCreateItemStoresRetrieveSinkF1`
  - `TestItemToTreeUsesStoredRetrieveSinkF1`
  - `TestLureStateClearedOnItemDelete`

---

## 9. 残留边界与后续建议

### 9.1 仍未实证的部分

- 官服实际下发的 f1 精确值：拿不到包，只能通过真机手感标定为“约 1.0”。
- 每种饵的最优 f1：统一 1.0f 对部分饵仍偏快，原因是本地 `S/mass/dir` 不同，但没有逐饵官服数值可对照。
- `BodyEnvironment+0x60` 是否在所有水域/场景恒为约 1.0，未做跨场景采样。

### 9.2 若要追求逐饵精确

可行路线：

1. 在 `Body.gbedjhpgkpe @0x180E46A60` hook `sub_1800079E0(3, qword_18406B218, v4)` 的返回值 `S`，按饵的数字 id 建表。
2. 同时记录该饵的 `Rigidbody.mass` 与 `sub_180E56A50` 给出的方向向量。
3. 用真机目标沉速反推每饵 f1：公式中 `A` 与 `sqrt(f1)` 已知，可求近似解。
4. 服务端按 `iofbjlaadfg` 数字 id 查表写入 DB f1，而不是全局使用 1.0f。

若只要求“能沉且手感接近官服”，当前把 f1 归位到 1.0f 已是成本最低、风险最小的方案。

---

## 10. 一句话定案

**浮水鱼形硬饵收线不下沉，不是客户端浮力组件或 3.5m 工作水层的问题，而是服务端把拟饵 wire 的 f1 当成活动钩下标下发了 0；客户端对 `lureType=4` 会把 f1 直接当作下沉力系数写入 `Body+0x30`，`f1=0` 使下沉力归零。当前把活动钩下标迁到独立从表 `lure_state`、f1 归位为物理值 1.0f，并让 `ItemToTree` 恢复纯下发，已解决主问题；逐饵精确沉速仍需本地定义表参数标定。**
