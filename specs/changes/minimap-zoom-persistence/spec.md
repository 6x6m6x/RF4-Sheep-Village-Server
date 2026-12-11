# 右侧小地图缩放跨会话持久化

Status: done

## Problem Statement

玩家在右侧 HUD 小地图上调好的缩放档位，每次重新登录或冷启动都会回到初始形态；
连官服则能保持上次档位。缩放是通过网络上报的服务端设定值，不是纯客户端本地状态，
模拟器服务端没有把它正确保存下来，导致玩家每次上线都要重新调缩放。

## Solution

服务端把客户端 `4/10` 上报的小地图缩放档位，写进玩家自己那张纸地图物品的
wire `field0`（`hpekgbnedon`）。下次登录 `4/5 hItemDetails` 下发该物品树时，
客户端从同一字段读回档位，跨会话保持缩放。非纸地图物品的 `4/10` 仍按原「设置容器格位」语义处理。

## User Stories

1. 作为玩家，我调整右侧小地图缩放后重新登录，仍能看到上次调好的档位。
2. 作为玩家，我切换地图时，缩放保持当时的档位；该行为由客户端会话内状态负责，服务端不改变。
3. 作为玩家，我在任一张纸地图上调整缩放，只影响该地图物品对应的档位，不会串到其它地图。
4. 边界：上报档位小于 50 时按 50 保存，大于 500 时按 500 保存，介于两者但非 10 倍数时对齐到最近档位。
5. 边界：上报的 GUID 不存在、不属于当前登录玩家，或请求的整数参数不足时，服务端忽略该上报，不写库。
6. 边界：持久化失败（字段快照解析/序列化/落库失败）时只记日志，不改变物品格位，客户端视角命令仍然成功（fire-and-forget）。
7. 边界：纸地图在 `container=0` 之外的 4/10 是真实放槽请求，仍按原契约绑定到指定容器格位，不改写缩放字段。

## Implementation Decisions

- 模块：`internal/gameserver/misc_fix.go` 的 `hItemSetSlot` 处理 `4/10 items/set_slot`；
  新增 `(*Server).setPaperMapZoom` 完成档位规整与字段落库。
- 识别判据：`row.WireClass == "dbojlbebaca"`（`paperMapWireClass`，category 40 / type_id 143）
  **且 `container == 0`**。真实运行库有 19 张 papermap_*，GUID 各不相同；抓包里的
  `9146a1aab81ffa49f5fe7fca5256d0eb` 只是玩家当时的 `papermap_losinoe`，不能写死。
  按 wire_class 判定的同时用 `GetItemByGUID` 的 `row.UID == ctx.Sess.Userid` 保证玩家隔离。
  加 `container == 0` 是因为两份 pcap 的缩放上报首参恒为 0（来自设置对象 `+0x14`），
  避免把纸地图在其它容器的真实放槽请求误当作缩放吞掉；`container != 0` 时保持原放槽语义。
  快捷栏绑定本身走独立的 `11/2 hShortcutBind`，不经 `4/10`，不受该分流影响。
- 参数不足：纸地图在 `container == 0` 下若第三个整数缺失（如仅 `[0, guid]`），直接忽略并
  返回成功，不落到放槽逻辑——否则会写入 `container=0 / slot=0` 的空绑定，与 US5 相悖。
- 字段定位：`fieldIdxByCS(row.WireClass, "hpekgbnedon")`，不硬编码索引；
  写入时把字段 `Op` 明确设为 `u32`（field0 的协议类型），替换 `Num`；
  字段数组长度不足时先用 `alignFieldsToOps` 对齐。
- 落库：`FieldsFromJSON` → 写 field0 → `bumpCreatedTicks` → `FieldsToJSON` → `UpdateItemFields`，
  复用 `quivertip` 的改字段落库范式。不写 `item.slot` / `container_slot.slot`，
  保留历史误写值不动，缩小改动面。
- 下发：`internal/gameserver/items.go` 的 `ItemToTree` 无需改动，它已经从 `fields_json` 读 field0 下发。
- 数据与迁移：不改表、不加列、不需要旧库升级；纸地图物品行由现有 seed 流程产生。
- 兼容：客户端基线沿用当前版本；`4/10` 对非纸地图物品仍是原放槽语义。回滚方式是移除
  `hItemSetSlot` 中的纸地图分流与 `setPaperMapZoom`，普通物品行为不受影响。
- 约定：`4/10` 是 fire-and-forget，不返回响应包；缩放命令不主动推送 4/21+4/22 快照，
  档位在下一次登录下发时生效。

## Testing Decisions

- 测试层：存储 + 行为接缝（`internal/gameserver/misc_map_zoom_test.go`，真实 SQLite，直接派发 `4/10`）。
- 覆盖：
  - 两张不同纸地图各上报不同档位（210 / 230），断言各自 `fields_json` 的 field0 独立写入、互不覆盖。
  - 边界：5 → 50，999 → 500，213 → 210。
  - 下发：`4/10` 写 240 后 `ItemToTree` 的 wire field0 回读为 240。
  - 放槽保留：纸地图 `container=1 / slot=5` 的 4/10 仍绑定 tent/5 且不改 field0
    （`TestMapZoomNonBackpackContainerKeepsSlotSemantics`）。
  - 参数不足：纸地图仅带 `[container=0, guid]` 时忽略，不写 `item.slot`、不新增
    `container_slot`（`TestMapZoomMissingScaleIgnored`）。
  - 兼容：`TestSetSlotUnbindsPreviousOwner` 保持通过，普通物品仍走原放槽与解绑逻辑。
- 期望值来源：档位边界 `[50,500]`、步长 10 来自客户端逆向（`ldofdbjkfjg` 的滚轮/clamp 逻辑）；
  field0 位置来自 wire 类型表 `dbojlbebaca` 与反序列化地址 `0x1807B614D`；
  上报参数形态来自实机 `4/10` 报文 `[0, GUID, scale]`。
- 回滚后变红：`TestMapZoomByWireClassIndependentPerMap`、`TestMapZoomClamp`、
  `TestMapZoomDownstreamField0`、`TestMapZoomNonBackpackContainerKeepsSlotSemantics`、
  `TestMapZoomMissingScaleIgnored` 五个测试会失败；普通物品放槽测试仍通过。

## Out of Scope

- 不改客户端逻辑，不实现官服抓包比对。
- 不处理 `11/1 hShortcutSnapshot` 的 build136（逆向证实它不承载缩放）。
- 不新增 KV 表、不改 item 表结构、不动态构造系统物品。
- 不改 `hPlace` / `hTravel`（抓包排除，它们不携带缩放）。
- 不主动推送缩放变更快照，也不处理客户端本地存档。
- 纸地图 `container=0` 的 4/10 一律按缩放解释（抓包实证形态 `[0, guid, scale]`），
  不为该形态保留放槽能力；纸地图在其它容器的放槽请求不受影响。快捷栏绑定走 `11/2`
  而非 `4/10`，不受该分流影响；若未来客户端新增纸地图放槽的 4/10 路径，需同步调整此分流。

## Further Notes

- `[事实]` Wireshark：两份独立会话 pcapng 中 `4/10` 尾部 u32 为 140/210/230/240/250，
  均落在 `[50,500]` 且为 10 的倍数；上报 GUID 为 `9146…d0eb`。
- `[事实]` IDA：`ldofdbjkfjg+0x78` 为缩放档位；保存出口 `kcidjmpledb @0x1808AE610`
  把 `[设置对象+0x14, GUID, +0x78]` 打包发 `4/10`；恢复入口经 type 143 物品反序列化
  的 `field0` 写回 `+0x78`（`dbojlbebaca_plphdfehkjl @0x1807B60A0`，写指令 `0x1807B614D`）。
- `[事实]` wire 类型表：`dbojlbebaca`（type 143）field0 `hpekgbnedon` 是 u32，
  服务端原注释「当前未使用」为误标；field1 `cahhdnicmbn` 是 GUID。
- `[事实]` 真实运行库（preview 安装目录下的 `data/rf4server.db`）中，实机 GUID 对应真实纸地图
  `papermap_losinoe`（`wire_class=dbojlbebaca`, `type_id=143`），上报档位此前被误写入
  `item.slot` / `container_slot.slot`，而 `fields_json.field0` 恒为 0。
- `[推断]` 官服能持久化，说明官服服务端已把缩放写入客户端实际读取的字段；
  本方案在现有表结构内复现同一效果。
- `[假设]` 不同账号是否共用同一纸地图 GUID 未在官服验证；本方案按 wire_class + uid 归属校验，
  不依赖固定 GUID，因此不受该问题影响。
- 详细证据链与中间排除项见 `docs/analysis-minimap-zoom-persistence-2026-12-11.md`。
