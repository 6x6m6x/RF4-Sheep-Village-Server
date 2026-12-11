# 右侧小地图缩放持久化问题分析

- 日期：2026-12-11
- 分支：`fix/minimap-zoom-persistence`（基于 `fork/main` 92d4986，修复已实现；规格见 `specs/changes/minimap-zoom-persistence/spec.md`）
- 现象：连模拟服务端时，右侧 HUD 小地图缩放**每次冷启动 / 重新登录都回到初始形态**；连官服则能持久化。
- 关键对象：物品 wire class `dbojlbebaca`（type_id 143），GUID `9146a1aab81ffa49f5fe7fca5256d0eb`，即"小地图设置对象"。
- 证据来源：Wireshark MCP 解密报文（两份 pcapng）、IDA Pro MCP 反编译（`GameAssembly.dll`，md5 `9f95ebfe4447a0049cef1543a34ab937`）、`ref/dump/dump.cs`、`internal/wiregen/testdata/wire_spec.json`、服务端源码、SQLite 数据库验证。

> 本文是一次性分析快照，行号与中间方案可能过期；结论以本文第 7 节的落地方案和后续 `specs/changes/<slug>/spec.md` 为准。

> 证据标记：`[PCAP]` 抓包实证；`[IDA]` 当前 IDA 反编译；`[DUMP]` dump.cs 字段/方法归属；`[WIRE]` wire_spec.json 类型表；`[SRC]` 服务端源码；`[DB]` 数据库查询；`[AB]` 用户对照观察；`[INFER]` 基于实证的推断。

---

## 1. 结论摘要

1. **缩放档位是一条双向网络协议，服务端缺失两端实现。**
   客户端把小地图缩放档位（整数 50–500，步长 10，默认 200）存在 UI 控制器 `ldofdbjkfjg` 的 `+0x78` 字段。它通过 **`4/10 hItemSetSlot` 上报**缩放值，通过登录时 `4/5 hItemDetails` 下发的 **type 143 物品 `field0`（`hpekgbnedon`）恢复**缩放值。`[IDA][PCAP][WIRE]`

2. **冷启动回默认的根因：下发端 field0 恒为 0。**
   type 143 物品的 wire 反序列化把 `field0`（u32）直接写入缩放槽位 `+0x78`。服务端 `wire_spec` 把该字段误标为"当前未使用"，`ItemToTree` 对所有 type 143 物品恒填 `{"f":"u32","v":0}`。客户端冷启动读到 0 → clamp 到 50，表现为"初始形态"。`[IDA][WIRE][SRC][DB][PCAP]`

3. **上报端不是丢弃，而是写错字段：缩放被存进 `item.slot`，客户端却从 `field0` 读。**
   `4/10` 携带 `[category, GUID=9146…d0eb, scale]`。真实运行库中该 GUID 是一条**真实物品**（`papermap_losinoe`，type143），`hItemSetSlot` 查库成功，把 scale 当 `slot` 写进 `item.slot`/`container_slot.slot`（实测 slot=200，正是默认档位）。值落库了，但落在 slot 列，客户端恢复读的是 `fields_json.field0`——**同一物品、错位两列**。`[SRC][DB][PCAP]`

4. **"切图时缩放能保留"是会话内内存现象，不是持久化。**
   缩放档位在 UI 控制器实例里；切图不销毁该实例，`+0x78` 原样保留。重登/冷启动重建实例后从 wire field0 读回，才暴露写入位置错位。`[IDA][AB]`

5. **修复方向：直接复用现有 item 行，把缩放写入读出都对齐到 field0。**
   GUID 是真实物品、每服 seed 一条（无多玩家主键冲突，因为该物品归单一测试账号/或按 uid seed），无需新建 KV 或动态注入。最小改动＝`hItemSetSlot` 对缩放 GUID 把 scale 写进 `fields_json.field0`（而非 slot 列），`ItemToTree` 无需改（本就读 field0）。详见第 7 节。`[IDA][WIRE][SRC][DB]`

---

## 2. 问题边界与早期排除项

抓包分析过程中逐一排除了以下路径，这些否定结论是最终定位的前提：

| 假设 | 结论 | 证据 |
|---|---|---|
| 缩放走独立 zoom/minimap 命令 | 不存在此类命令，308 帧命令全集里无 zoom 字段 | `[PCAP][WIRE]` |
| `1/12 hPlace` 批量拉图 = 缩放 | 17 个请求体是 17 张不同地图 key，1.3ms 内批量预载 Dob，无视口参数 | `[PCAP][SRC]` |
| `1/14 hTravel` 切图带缩放 | body 仅地图 key + scene/spot，无 zoom | `[PCAP]` |
| 退出时上报缩放 | 最后包是 5 字节断开帧 `02 00 00 00 02`，无 body | `[PCAP]` |
| 9401↔22909 明文流的 float 是缩放 | 是精力 0.85 + 世界时钟（每 5s −1/3000），且是 9341 流的镜像转发 | `[PCAP]` |
| 缩放是纯客户端本地状态、不上网 | 被 IDA 推翻：存在完整 save/load RPC 链 | `[IDA]` |
| 客户端本地存档持久化 | 用户观察冷启动回默认，排除本地存档，恢复值必来自服务端下发 | `[AB][IDA]` |
| `11/1 hShortcutSnapshot` 的 build136 承载缩放 | 该 wire 类只写 +16(GUID)/+32(slot)，无 +120 | `[IDA][WIRE]` |
| type143 `field0` 真的"未使用" | 反序列化首字段即写 +120 缩放槽位，注释是误标 | `[IDA]` |
| 缩放设置物品 GUID 每次登录都变 | 两份独立会话抓包全部同一 GUID，稳定不变（详见 2.1） | `[PCAP]` |

### 2.1 缩放设置物品 GUID 的稳定性（关键前提）

修复方案依赖"能用固定 GUID 识别缩放上报/下发"，因此专门验证了该 GUID 是否随会话变化。

结论：**`9146a1aab81ffa49f5fe7fca5256d0eb` 在两次独立会话、5 条上报、4 组登录下发中完全一致，可视为稳定的固定标识。** `[PCAP]`

| 抓包文件（独立会话） | 登录下发出现帧 | `4/10` 上报帧 / 档位 |
|---|---|---|
| `小地图缩放.pcapng` | 328/340/352（t≈0） | 3370/240、4242/250、4595/140 |
| `小地图缩放全程.pcapng` | 186/198/206/270（t≈0） | 1116/210、2441/230 |

- 两份包端口不同（14121 vs 11429）、时间不同、是两次独立登录，GUID 字节完全一致。
- `ref/dump/dump.cs` 中搜不到该 GUID 字节/字符串 → 不是客户端硬编码常量。
- 服务端代码库也搜不到生成该 GUID 的逻辑 → 当前模拟服务端从未主动创建它。
- 客户端 `bbpmdcodcee_lojhodeamja` 上报用的 GUID 经虚表 `+712` 从设置对象取（`0x1808AE6E2`），即来自服务端下发的那个 type 143 物品实例。

**因此该 GUID 的性质是：官服服务端固定分配的一个"系统设置物品"实例 GUID（类似 PlayerPrefs 的服务端载体），每个客户端账号共用同一个固定 GUID，而不是每次登录随机生成。** `[PCAP][IDA][INFER]`

> 这对修复的意义：可以安全地用它做分流判断（上报识别 + 下发注入），无需担心"下次登录 GUID 变了导致识别不到"。但仍建议把该 GUID 定义为命名常量并加注释，且在测试里锁定它，避免未来官服协议变更时静默失效。唯一无法在本环境验证的极端情形是"不同账号是否用不同 GUID"——两份抓包应为同一测试账号；若需覆盖多账号，可在实现时把 key 设计为 `<uid>:<GUID>` 以兼容。

---

## 3. 报文证据

### 3.1 两份抓包

| 文件 | 规模 | RF4 流 | 用途 |
|---|---|---|---|
| `小地图缩放.pcapng` | 4624 包 / 216s | `127.0.0.1:14121↔9341`，308 帧解密 | 排除 hPlace/命令路径 |
| `小地图缩放全程.pcapng` | 2506 包 / 243s | `127.0.0.1:11429↔9341`，394 帧解密 | 缩放→切图→缩放→退出全流程 |

### 3.2 决定性报文：两条 `4/10` 上报

`4/10` 出现在明文镜像流（9401↔22909），body 结构完全一致，仅尾部缩放值不同：

```
03 03 "524" 03 00 0d 00000000 0c <GUID 16B> 10 <u32 scale LE> 01
```

| 时间 | call_id | 尾部 u32 | 解释 |
|---|---:|---:|---|
| 100.388s | 31 | `0xd2` = **210** | 第一次缩放档位 |
| 235.978s | 78 | `0xe6` = **230** | 退出前最后档位 |

两者都落在逆向确认的 `[50,500]` 范围、都是 10 的倍数，与缩放档位严丝合缝。`[PCAP][IDA]`

按 proto marker 解析：`treeIntsDeep` 扫出 `[0, scale]`，`deepGUIDs` 扫出 `[9146…d0eb]`。第一个 int 实为设置对象的 `+0x14`（容器类型字段，值为 0），第二个 int 才是缩放。`[IDA][PCAP]`

### 3.3 决定下行文：登录 `4/5 hItemDetails` 的设置物品

GUID `9146…d0eb` 出现在登录 1.25–1.37s 的下行帧（9401 明文镜像帧 186/198/206/270）。其中帧 206 是 `4/5 hItemDetails` 的物品列表，该对象实测字节：

```
type_id = 01 8f 00 00 00        (u32 = 143 = dbojlbebaca)
field0  = 00 00 00 00            (u32 = 0  ← 模拟器填的默认缩放!)
field1  = 91 46 a1 aa ... d0 eb  (GUID16)
```

field0 = 0 即冷启动读回的缩放值。`[PCAP][IDA]`

### 3.4 `11/1 hShortcutSnapshot` 中的旁证

帧 270（call_id 10）body 为 `args("65")` + 5 个 build136 项，该 GUID 是 `build136(slot=0x8c=140, guid=9146…)`。这只是让客户端知道该 GUID 存在（快捷栏绑定），不承载缩放。`[PCAP][IDA]`

---

## 4. 客户端逆向（IDA）

二进制：`GameAssembly.dll`，base `0x180000000`，符号保留 C# 混淆名。

### 4.1 缩放控制器 `ldofdbjkfjg`（dump.cs:19960）

继承链：`ldofdbjkfjg → dfignppokoh → fbankbpbdbf → odkggmhajep`。

关键字段：`<cbfpmaekdhb>k__BackingField @0x78` —— 这就是缩放档位。dump.cs 里另有方法：

| 方法 | RVA / 地址 | 作用 |
|---|---|---|
| `.ctor` | `0x8AE230` / `0x1808AE230` | `*(a1+120) = 200`（中档默认） |
| `kdckbomhfpg` | `0x712520` / `0x180712520` | getter，`return *(a1+120)` |
| `apfnkonnpob(Int32)` | `0x8AE600` / `0x1808AE600` | setter，`*(a1+120) = a2` |
| `gdiej eabghd(Int32)` | `0x8AE360` / `0x1808AE360` | 滚轮缩放核心 |
| `oojakpgpbha(onobdmohahp)` | `0x8AE280` / `0x1808AE280` | **恢复入口** |
| `kcidjmpledb()` | `0x8AE610` / `0x1808AE610` | **保存出口** |

### 4.2 滚轮缩放：`gdiej eabghd` @ `0x1808AE360`

```c
v4 = *(int *)(a1 + 120);          // 当前档位
v5 = v4 + 10 * a2;                // a2 = 滚轮方向，步长 10
if (v5 < 50)   v5 = 50;
else if (v5 > 500) v5 = 500;
if (v5 == v4) return 0;
*(int *)(a1 + 120) = v5;
// new OnDragNotification → UI 重绘
return 1;
```

纯内存操作。调用链：`MinimapUserInputController::fhiendhfdmd`(0x180507CE0) / `lcejljicebp`(0x180507D70，−1) / `fnmogbfejcc`(0x180507DB0) / `eloigmhfdnh::dgfchaojcfe`(0x1814A4280，按钮 ±)。`[IDA][DUMP]`

### 4.3 保存出口：`kcidjmpledb` @ `0x1808AE610`

```c
if (未初始化条件) return;
v2 = *(a1 + 120);                              // 本地档位
v3 = sub_181C0B970(a1, qword_1840B0200);       // 取持久化对象
if (v3 == 0) ...;
if (v2 == *(v3 + 120)) return;                 // 无变化不报
v4 = sub_181C0B970(a1, qword_1840B0200);
*(v4 + 120) = *(a1 + 120);                     // 写回持久化对象
v7 = *(a1 + 88);                               // 该控制器的设置对象
v8 = *(int *)(v7 + 20);                        // 类别/容器（=0）
// 经虚表 +712 取 16 字节 GUID 到 v12
v10 = *(unsigned int *)(a1 + 120);             // 缩放值
bbpmdcodcee_lojhodeamja(v6, v8, v12, v10, 0); // 发 RPC
```

`bbpmdcodcee_lojhodeamja` @ `0x180607F10` 把 `[v8, GUID, v10]` 三个 boxed 值打包成数组，调 `kdnajnloahj_adlombejfmc(..., main=4, sub=10, args, 0)` 发出 `4/10`。`[IDA]`

### 4.4 恢复入口：`oojakpgpbha` @ `0x1808AE280`（汇编级确认）

```asm
mov  [rbx+58h], rdi              ; 存设置对象指针
call sub_181C0B970(rbx, qword_1840B0200)   ; 从全局管理器查对象
test rax, rax
mov  eax, [rax+78h]              ; 读 +0x78 缩放档位
cmp  eax, 32h ; jl  → 50
cmp  eax, 1F4h ; jle → 保留
             ; jg  → 500
mov  [rbx+78h], eax              ; 写回本地控制器
```

`sub_181C0B970` @ `0x181C0B970` 用 `a1+88`（设置对象）作 key，从全局字典 `qword_1840B0200` 取回对象，内部经 `il2cpp_class_is_assignable_from_0`（`sub_1803949B0` @ `0x1803949B0`）做类型校验。`[IDA]`

### 4.5 冷启动恢复源（决定性）：type 143 反序列化

`dbojlbebaca_plphdfehkjl` @ `0x1807B60A0`（type 143 物品的 wire 反序列化）头两个字段：

```c
field0(u32):  *(_DWORD *)(v7 + 120) = v6;   // ← 直接写缩放槽位 +0x78
field1(GUID): *(_OWORD *)(v7 + 24)  = v12;  // GUID
field2(OPTGUID): ... (v7+60)
field3(BYTE):  *(_DWORD *)(v7 + 20) = v6;   // 容器类型（= save 时的 v8）
field4(u32):   *(_DWORD *)(v7 + 88) = v6;
field5(u32):   *(_DWORD *)(v7 + 96) = v6;   // workmanship
field6(u32):   *(_DWORD *)(v7 + 76) = v6;   // durability
...
```

**field0 写入的 `+120` 与 `oojakpgpbha` 读取的 `+120`、`kcidjmpledb` 写入的 `+120`、`ctor` 初始化的 `+120` 是同一对象同一偏移。** 这就是"上报存哪 / 下发读哪"的答案：缩放值寄存在 type 143 物品的 wire `field0`。`[IDA][WIRE]`

---

## 5. Wire 类型表交叉验证

`internal/wiregen/testdata/wire_spec.json` 中 type 143 `dbojlbebaca`（dto `bdbnjcdfchd`）：

| idx | 字段 | ops | 真实语义 |
|---:|---|---|---|
| **0** | `hpekgbnedon` | U32 | **小地图缩放档位（注释"当前未使用"是误标）** |
| 1 | `cahhdnicmbn` | GUID16 | 物品实例 GUID（本例 `9146…d0eb`） |
| 2 | `odflendafcg` | OPTGUID | 父容器 GUID |
| 3 | `mfllbndghhe` | BYTE | 容器类型 |
| 4 | `iofbjlaadfg` | U32 | 物品定义数字 id |
| 5 | `hjilekjlgbk` | U32 | 工艺质量 |
| 6 | `nmidlgejlcp` | U32 | 耐久 |
| 7–13 | 其余 | U64/U32/VAL/U16 | 时间、状态位、子对象、数量 |

排除项：

- 全 wire_spec 无任何类的第 14+ 字段对应 `+120`；`+120` 只由 type 143 `field0` 承载。
- `build136` 的 wire 类 `iiemhjlblcc`（type 136）反序列化 `plphdfehkjl` @ `0x18105A960` 只写 +32(u16 slot) 和 +16(GUID16)，无 +120 → `11/1` 不承载缩放。
- `hpekgbnedon` 在服务端代码库无任何读写（仅 wiregen 表定义），印证它长期被当成无用字段。`[WIRE][SRC]`

---

## 5A. 同类先例：其他"上报设定值 → 落库 → 4/5 下发"的机制

缩放持久化不需要发明新机制——仓库里已有多个成熟先例，可作为实现模板。按贴近度排序：

### 5A.1 渔轮摩擦/收线速度（最接近：`rod_setting` KV 表）

这是与缩放**最同构**的机制：玩家调档 → 客户端上报 → 服务端存 KV → 下次下发注入 wire。

| 环节 | 实现 | 位置 |
|---|---|---|
| 上报命令 | `17/14`（摩擦档）、`17/15`（收线速度），均 fire-and-forget | `econ_market.go:43-44` |
| 落库 | `hRodSetDrag` / `hRodSetSpeed` → `UpsertRodSetting(ctx, rodGUID, key, value)` | `econ_market.go:2058-2096` |
| 存储表 | `rod_setting(guid, key, value, updated_ts)`，PK `(guid,key)` | `00001_player.sql:79` |
| 读取注入 | `rodReelDragSetting` / `rodReelSpeedSetting` 从 KV 读档位、默认值兜底 | `gear_physics.go:388-428` |
| 缺省处理 | "未上报过用默认值"（摩擦线上 15、速度按新竿 f5.f7） | `gear_physics.go:370,412` |

注释里明确记录了和缩放**完全相同的问题史**：

> `2085 // 服务端此前没有 17/15 handler，速度值被直接丢弃，重新登录后回到默认。`
> `reel_clip.go:93 // 17/14、17/15 保存的玩家设定会在下一次下发时被冲掉。`

这两句正是缩放当前症状的文字版——说明仓库已有"补上报 handler + KV 落库 + 下发注入"的标准解法。`[SRC]`

### 5A.2 竿稍设置 `quivertip`（双写 KV + item.fields_json）

`handlers_game.go:755-785`：收到竿稍设置后，同时 `UpsertRodSetting(...,"quivertip",tip)` **和** `UpdateItemFields(...)` 把值写进物品的 `fields_json`，然后回 `800` 快照带更新后的 item tree。这是"设定值既进 KV 又进 wire 字段"的先例——缩放若走 type143 field0，可参照它的 `FieldsFromJSON → 改 field → FieldsToJSON → UpdateItemFields` 流程。`[SRC]`

### 5A.3 `4/9 hItemSetFlag`（物品字段标记的通用落库模式）

`misc_fix.go:53+`：上报 GUID + flag/op → 逐个 `GetItemByGUID` → `FieldsFromJSON` → `setItemMarks` 改字段 → 落库 → 回 `800` 快照。展示了"深扫 GUID/int → 校验归属 → 改 wire 字段 → 落库 → 主动推送刷新"的完整范式。`[SRC]`

### 5A.4 `kv(k,v)` 通用表

`00004_runtime.sql:12` 有一张最简 KV 表 `kv(k TEXT PRIMARY KEY, v TEXT)`。适合存"按玩家"的标量设置，如 `minimap_zoom:<uid>` —— 无需绑定物品 GUID，实现最轻。`[SRC]`

### 5A.5 对缩放方案的启示

| 先例 | 缩放可借鉴的部分 |
|---|---|
| 17/14/17/15 | fire-and-forget 上报 handler 的标准写法；"未上报用默认值"兜底 |
| quivertip | 把设定值写进 `item.fields_json` 的 field（对应缩放写 type143 field0） |
| 4/9 | GUID 去重、归属校验、改字段后回推送 |
| kv 表 | 若选"不建物品实例"的轻量路线，直接用 `kv(minimap_zoom:<uid>)` |

**结论**：缩放的修复在架构上不属于新机制，而是把 17/14 那套"上报→KV→下发注入"平移到 `4/10` + type143 field0。唯一差异是：缩放的设置载体是一个虚拟系统物品（GUID `9146…`），需要先决定是 seed 一条真实 item 行还是下发时动态构造。`[SRC][INFER]`

---

## 6. 服务端现状与根因

### 6.1 上报端：`hItemSetSlot`（`internal/gameserver/misc_fix.go:267`）

注册：`d.Register(4, 10, hItemSetSlot)`。当前逻辑：

```go
ints  := treeIntsDeep(ctx.Tree)   // [0, scale]
guids := deepGUIDs(ctx.Tree)      // [9146…d0eb]
container = ints[0]  // = 0（实为设置对象 +0x14）
slot      = ints[1]  // = 210/230（实为缩放！）
guid      = guids[0]
row, err := DB.GetItemByGUID(guid)   // 真实库中该 GUID 存在，查库成功
if err != nil || row == nil || row.UID != uid {
    log("4/10 物品不存在，忽略"); return
}
// 把 slot(=缩放) 写进 container_slot / item.slot —— 写入列错位
```

**"第三个字段到底是 slot 还是 scale"——汇编级澄清**：

从 wire 格式看，第三个参数**形式上就是 `4/10` 的 slot 位置**（`args("524")[u32, guid, u32]`，服务端把第 3 个命名为 slot）。这个质疑是对的。但汇编证明**这个特定调用往该位置塞的是缩放值**，判据不是值域猜测，而是数据来源：

```asm
; kcidjmpledb 缩放保存出口 @ 0x1808AE610
0x1808ae6f3  mov esi, [rax+14h]     ; esi = 设置对象+0x14 → array[0]
0x1808ae707  call rax               ; 返回 16B GUID      → array[1]
0x1808ae711  mov r9d, [rbx+78h]     ; r9d = 缩放档位!!   → array[2]
0x1808ae72d  call bbpmdcodcee_lojhodeamja
; bbpmdcodcee @ 0x180607F10 把 a2/a3/a4 原样 box 进 array[0/1/2]
; 再 kdnajnloahj(main=4, sub=10, array)
```

`r9d` 直接来自 `[rbx+0x78]`——缩放控制器 `ldofdbjkfjg` 的档位字段（`ctor` 设 200、滚轮改的那个），**不是任何背包槽位计算的结果**。

**结论**：`4/10` 是通用"设置整数值"通道，有两拨调用方——背包系统塞真实槽号，小地图缩放控制器 `kcidjmpledb` 塞缩放档位。区分靠**调用路径 + GUID**（`9146…` 纸地图），值域 `[50,500]`/10 倍数只是佐证。因此服务端对 GUID `9146…` 应把 `ints[1]` 解释为缩放写到 `field0`，其余 GUID 保持 slot 语义。`[IDA][SRC]`

### 6.2 下发端：`ItemToTree`（`internal/gameserver/items.go:391`）

**修正早期错误结论**：此前查仓库开发库 `data/rf4server.db` 得到"GUID 0 命中、需动态构造"，那是查错了库。用户指出真实运行库后复查，结论推翻如下。`[DB]`

真实运行库（preview 安装目录下的 `data/rf4server.db`）中该 GUID **确实存在且是一条完整真实物品**：

```
guid=9146a1aab81ffa49f5fe7fca5256d0eb  uid=1000001
item_id=papermap_losinoe  numeric_id=10081  wire_class=dbojlbebaca  type_id=143
container=backpack  slot=200  qty=1
fields_json[0] = {"f":"u32","v":0}   ← field0 = 0
```

关键观察：

- **这不是普通物品**：`item_id=papermap_losinoe`（"地图纸"），`numeric_id=10081` 与客户端 dump.cs 里的纸地图资产对应——它就是小地图的载体物品，GUID 固定、每服 seed 一条。
- **`item.slot = 200` 与 `container_slot.slot = 200`**：默认缩放档位正是 200。此前 `hItemSetSlot` 把客户端上报的缩放值（210/230/240/250）写进了 `item.slot` 和 `container_slot.slot`——**值其实被存下来了，只是存在了 slot 列，而客户端恢复读的是 wire field0（`hpekgbnedon`），两者没有打通**。这才是"服务端已经收到缩放却读不回来"的精确根因。
- 该玩家 `container_slot(uid=1000001, container=0, slot=200, guid=9146…)` 存在，印证 `4/10` 曾成功写入（不再是"物品不存在被丢弃"）。

因此根因链条需要修正：`4/10` 上报**已被接收并落库**（写入 slot 列），但**写错了字段**——缩放被当作背包槽位号存储，而客户端冷启动从 wire field0 读，读到的仍是 `fields_json` 里的 0。`[DB][IDA][SRC]`

### 6.3 根因链条（写入位置错位，非丢弃）

```
用户缩放 → 4/10 上报 [0, GUID, 210]
   → GUID 9146.. 是真实物品(papermap_losinoe)，查库成功
   → hItemSetSlot 把 210 当作 slot 写入 item.slot / container_slot.slot   【写入字段错位】
   → 缩放值其实落库了，但落在 slot 列，不是 wire field0

重新登录 → 4/5 下发 type143 物品
   → ItemToTree 从 fields_json 读 field0 = 0（始终未写入 slot 值）      【读取字段错位】
   → 客户端反序列化 [rbx+120] = field0 = 0 → clamp → 50
   → 用户看到"回到初始形态"
```

**一句话根因**：缩放值被 `hItemSetSlot` 存在 `item.slot`，而客户端冷启动从同一物品的 `fields_json.field0` 读——**同一个物品、错位的两列**。修复只需让写入和读取对齐到同一字段（推荐 field0，即客户端实际读的那列）。`[DB][SRC][IDA]`

---

## 7. 落地方案（已实现，见 `fix/minimap-zoom-persistence` 分支）

### 7.1 主方案：直接复用现有 item 行，写读都对齐 field0

真实运行库验证（6.2 节）推翻了"需新建载体"的判断：缩放载体本就是一条**已 seed 的真实纸地图物品**（wire_class `dbojlbebaca` / type143），`ItemToTree` 已经会从它的 `fields_json.field0` 下发、`hItemSetSlot` 已经能查到它。**唯一 bug 是写入落在 `slot` 列、读取从 `field0` 列——两列错位。** 因此最小修复就是让写入也落到 field0。

**识别判据：wire_class 动态识别，不写死 GUID。** 真实库里有 **19 张**纸地图（`papermap_ahtuba` … `papermap_yama`，numeric_id 10072–10090），全部 `category=40 → wire_class=dbojlbebaca → type_id=143`，每张 GUID 不同。抓包里的 `9146…` 只是玩家当时所在的 `papermap_losinoe`——写死它会漏掉其余 18 张。判据选 `row.WireClass == paperMapWireClass`（`dbojlbebaca`），理由：

| 判据 | 结论 |
|---|---|
| `row.WireClass == "dbojlbebaca"` | ✅ 采用：逆向反序列化函数按类名定位，字段查找 `fieldIdxByCS(row.WireClass, …)` 用同一把钥匙，仓库惯例（`rodPodWireClass` 等） |
| `row.TypeID == 143` | 等价但需另转 wire_class；仓库少用 |
| `guid == 9146…` | ❌ 只覆盖 1/19 纸地图 |
| `item_id LIKE 'papermap%'` | ❌ 字符串前缀脆弱 |

每张纸地图各有自己的 field0，缩放按图独立存储——与客户端"缩放挂在纸地图物品实例上"的设计一致。

**写入侧（`hItemSetSlot`，`misc_fix.go:267`）**：`GetItemByGUID` 归属校验后按 wire_class 分流——

```go
const paperMapWireClass = "dbojlbebaca" // 纸地图，field0(hpekgbnedon) 承载缩放档位

row, err := srv.DB.GetItemByGUID(cctx, guid)
if err != nil || row == nil || row.UID != ctx.Sess.Userid { ... }

// 纸地图 + container=0 是缩放上报的实证形态 [0, guid, scale]。
// 非 0 容器的纸地图 4/10 仍是放槽请求，保留原绑定语义。
if row.WireClass == paperMapWireClass && container == 0 {
    if len(ints) < 2 { // 档位缺失：忽略，不写库
        return nil, true
    }
    return nil, srv.setPaperMapZoom(ctx, cctx, row, int64(ints[1]))
}
// 其余物品（含其它容器的纸地图）保持原放槽逻辑
```

`setPaperMapZoom`：clamp `[50,500]` 并对齐 10 的倍数 → `FieldsFromJSON` → `fieldIdxByCS(row.WireClass, "hpekgbnedon")` → 写入 u32 档位值（设 `Op="u32"`、替换 `Num`）→ `bumpCreatedTicks` → `FieldsToJSON` → `UpdateItemFields`。实现模板直接照抄 `quivertip`（`handlers_game.go:755-785`，5A.2 节）。

**下发侧（`ItemToTree`）**：**无需改动**。它本就从 `fields_json` 读 field0 下发；field0 写入正确后，客户端冷启动自然读到保存的缩放。

**多玩家隔离**：与单 GUID 方案不同，按 wire_class 识别后，每个玩家通过 `4/10` 更新的是**自己 uid 名下**、自己已 seed 的那张纸地图（`GetItemByGUID` 已校验 `row.UID == ctx.Sess.Userid`），天然玩家隔离，无需 KV 或派生 GUID。

### 7.2 为什么 item 表现在可直接复用（推翻早期 KV 方案）

早期查仓库开发库 `data/rf4server.db` 得到"GUID 0 命中"，据此设计了 KV + 动态注入方案——那是**查错了库**。真实运行库里这条记录存在且完整（6.2 节），所以：

- 不需要新建 KV 表或动态注入树对象——物品、字段、下发链路全都现成。
- 改动面从"新增存储 + 下发注入 + handler"缩小为**只改 `hItemSetSlot` 一处写入列**。
- 与 5A 先例 `quivertip` 完全同构（改 item field 落库，下发自动带出）。

### 7.3 备选方案（仅当需支持多账号独立缩放时）

若未来要求不同玩家各自独立缩放、且不能共用一条 item 行：

| 方案 | 做法 | 代价 |
|---|---|---|
| KV（推荐备选） | `kv('minimap_zoom:<uid>', scale)`，`4/10` 分流写 KV；下发时动态注入 type143 树（field0=KV 值） | 需在物品列表构造处加注入逻辑 |
| 按 uid 派生 GUID | `uuidLike(固定GUID, "minimap:<uid>")` 建行；`4/10` 把固定 GUID 映射到派生 GUID | 上报/下发 GUID 不一致，风险高 |

当前 preview 库为单 system 账号，主方案已足够。`[DB][SRC][INFER]`

### 7.4 实现细节（已定）

1. **写入列**：field0（`hpekgbnedon`，客户端实际读的列），用 `fieldIdxByCS` 按 wire_class 定位，不硬编码索引 0。
2. **clamp 规则**：与客户端一致 `[50,500]`、对齐 10 的倍数。
3. **不动历史 slot**：`item.slot`/`container_slot` 里的旧值保留——缩放分支不再写 slot，历史误写值不影响本次修复，改动面最小。
4. **分流边界**：仅在纸地图且 `container == 0` 时按缩放解释（两份 pcap 实证缩放上报首参恒为 0）。这是取舍：`container=0` 的纸地图 4/10 不再保留放槽能力；其它容器仍是正常放槽，避免整类吞掉纸地图的绑定语义。快捷栏绑定走独立的 `11/2 hShortcutBind`（`handlers_game.go:334`）→ `SaveShortcutsTx`（`repos_shortcut_alias.go:85`），不经 `4/10`，不受该分流影响。`[SRC]`
5. **参数不足**：纸地图 `container=0` 下缺第三整数时直接忽略，不落到放槽逻辑——否则会写入 `container=0/slot=0` 的空绑定。

### 7.5 回归测试（`internal/gameserver/misc_map_zoom_test.go`）

- **多图独立写入**：seed 两张纸地图（komar + losinoe），各发一次 `4/10`（scale=210 / 230）→ 断言各自 `fields_json` 的 field0 独立写入、互不覆盖（证明 wire_class 动态识别 + 按图隔离）。
- **下发测试**：`ItemToTree` 重建纸地图树 → 断言 wire field0 = 写入值。
- **放槽保留**：纸地图 `container=1 / slot=5` 的 4/10 仍绑定 tent/5、field0 不变（`TestMapZoomNonBackpackContainerKeepsSlotSemantics`）。
- **参数不足**：纸地图仅带 `[0, guid]` 时忽略，不写 `item.slot`、不新增 `container_slot`（`TestMapZoomMissingScaleIgnored`）。
- **兼容测试**：普通物品（非 `dbojlbebaca`）的 `4/10` 仍走物品放槽，`TestSetSlotUnbindsPreviousOwner` 保持通过。
- **边界测试**：scale < 50 / > 500 → clamp；非 10 倍数 → 对齐。

---

## 8. 关键地址速查

| 项 | 地址 / 位置 |
|---|---|
| 缩放字段 backing field | `ldofdbjkfjg +0x78`（dump.cs:19965） |
| ctor 默认 200 | `0x1808AE230` |
| 滚轮写 +120 | `0x1808AE360`（`gdiej eabghd`） |
| 恢复读 +120 | `0x1808AE325`（`oojakpgpbha` 内） |
| 保存写 +120 | `0x1808AE6B2`/`0x1808AE711`（`kcidjmpledb`） |
| setter | `0x1808AE600`（`apfnkonnpob`） |
| getter | `0x180712520`（`kdckbomhfpg`） |
| 上报 RPC 打包 | `0x180607F10`（`bbpmdcodcee_lojhodeamja`）→ `kdnajnloahj(4,10)` `0x181252750` |
| 全局管理器查对象 | `0x181C0B970`（`sub_181C0B970`，字典 `qword_1840B0200`） |
| **冷启动恢复写 +120** | **`0x1807B614D`（type143 反序列化 field0）** |
| build136 反序列化 | `0x18105A960`（无 +120，排除） |
| 服务端上报 handler | `internal/gameserver/misc_fix.go:267` |
| 服务端下发构造 | `internal/gameserver/items.go:391`（`ItemToTree`） |
| wire 类型表 | `internal/wiregen/testdata/wire_spec.json`（type 143 `dbojlbebaca`） |
