# 官方服务器协议抓包结论（工坊修理/换件）

抓包方式：`tools/frida/net_capture.py`（客户端进程内只读 hook，未改任何网络数据）。
样本：`logs/net_capture_official.jsonl`、`logs/net_capture_official2.jsonl`，
解码工具：`go run ./tools/cmd/netdecode <jsonl> <cmd|call:N>`。

## 21/1 工坊列表（响应）

根数组 args code **144**，元素 `ookkpknacja`(505)：

| 字段 | 内容 |
|---|---|
| f0 | 物品 GUID |
| f1 | 完好度 f32（位形，观测 0.9991~1.0） |
| f2 | 固定 **4** |
| f3 | `oinpmjophkh[]`：**普通 U32 数组**（0x05），无磨损时为空 |

> 客户端 4.0.25034 将该字段强转为 `oinpmjophkh[]`；发送 typed_u32arr（0x07）
> 会解码成 `kkeibjcmjnl` 并触发 `InvalidCastException`。以
> `docs/debugging-workflow.md` 的已确认协议事实为准。

## 21/2 工坊诊断/报价（响应）

`mgjeoebmghh`(503) `fcpoceohlbj`：

```
f0 = 物品 GUID
f1 = args(143) 零件数组，元素 hlopebmchhp(504)：
     f0 = 零件 GUID
     f1 = 完好度 f32（位形）
     f2 = 固定 4
     f3 = 价格对象 oifghenlghh(17497) {silver, gold}   ← 诊断行金额，见下
     f4 = BYTE 0
     f5 = args(146) 可更换件列表，元素 hpopgbjohpk(507)：
          f0 = STR  替代件 systemID（如 "bearings_5719"）
          f1 = 价格对象 {silver, gold}   ← 旧件折抵
          f2 = 价格对象 {silver, gold}   ← 新件价格
          f3 = U32  工时（分钟，观测 2/24/36）
```

客户端"选择替代品（有 N 种可选的变体）"的 N 就是 f5 的条目数；
"更改"按钮的可用性取决于该零件是否有匹配自身 systemID 的工单。

2026-12-13 本地截图补充：Pulsar 2000 的 PLS2 全损，原实现将 27.84 银币
同时写入诊断行 f3 和原件工单 f2。PLS4 卡片显示 27.84 银币、0.25 金币，
选择后合计为 1 银币、0.25 金币。此前将 f3 解释为维修报价不能解释此现象。
模拟器暂按无旧件抵扣处理，诊断行 f3 和工单 f1 都发零金额对象，
各型号应付价只放在工单 f2。客户端是否从卡片价扣除 f3 后再应用最低费用仍待复核。

## 21/3 预览与 21/4 支付确认（请求）

原始官服样本记录了对象形状，但不足以确定提交时机。客户端 4.0.25034
的本地交互跟踪补充确认：选择型号时发送 21/3（费用 f3=0，可连续重复），
点击银币付款后发送 21/4（f2=0、f3=工单报价）。21/4 并非专用金币通道。
21/3 只返回预览，不能扣费或修改持久化装备；21/4 才提交所选操作。

```
args(524) n=2:
  [0] STR  workshopID（如 "workshop_19"）
  [1] obj nfmkdcbnkhp(17510)：
      f0 = 物品 GUID
      f1 = args(503) 条目数组，元素 gcllbdkgkna(17509)：
           f0 = BYTE 零件品类（oinpmjophkh，如 52/7）
           f1 = STR  新件 systemID（如 "rgm_ef_spark10021"）
      f2 = OPT（是否用金币）
      f3 = U64（客户端算好的费用）
```

响应均为物品树（`dgjinoebdop` 等）：21/3 是所选配件的预览，21/4 是提交后的竿/轮实例。
