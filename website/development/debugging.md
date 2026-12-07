---
title: 调试与排查
description: 使用 trace、proto 和 clientlog 工具排查问题
---

# 调试与排查

排查协议或客户端问题前，先确认发布版本、客户端版本、复现步骤和最小日志。不要在公开 Issue 中上传账号、token、数据库、证书私钥或未脱敏的完整路径。

## 常用工具

### 查命令响应

```powershell
.\tools\proto.ps1 <命令号>
```

用于核对响应类、字段 op、数组元素类型和 args code。不要只根据字段名猜测类型。

### 抓取真实报文

```powershell
.\tools\trace.ps1
```

详细用法见仓库内的 `docs/debugging-workflow.md`。

### 查看客户端异常

```powershell
.\tools\clientlog.ps1
```

优先定位第一处协议类型转换或反序列化异常，而不是只处理后续连锁错误。

## 基本流程

1. 确认运行中的构建版本和检出目录。
2. 记录最小复现步骤。
3. 用 `proto.ps1` 检查目标命令的响应契约。
4. 用 `trace.ps1` 抓取一次真实报文并对齐时序。
5. 用 `clientlog.ps1` 查看客户端异常。
6. 修复后执行构建、静态检查和对应回归测试。

## 协议约束

- 数组必须发送空数组，不能发送 `null`。
- 新命令必须有真实 handler，不能用空壳兜底。
- 响应形状必须通过契约校验。
- 客户端版本基线为 `4.0.25034`。
- 协议改动需要说明真实报文依据和回归场景。

## 相关文档

- [完整调试工作流](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/debugging-workflow.md)
- [客户端兼容检查清单](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/client-checklist.md)
- [工程约束](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/engineering-quality.md)
