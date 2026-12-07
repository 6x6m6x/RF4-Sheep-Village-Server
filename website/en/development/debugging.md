---
title: Debugging
description: Use trace, proto, and clientlog tools to investigate problems
---

# Debugging

Before investigating protocol or client issues, record the release version, client version, reproduction steps, and minimal logs. Remove account IDs, tokens, database files, private keys, and personal paths before posting publicly.

## Common tools

### Inspect a command response

```powershell
.\tools\proto.ps1 <command-id>
```

Use the tool to confirm the response class, field operations, element types, and args codes. Do not infer protocol types from field names.

### Capture real traffic

```powershell
.\tools\trace.ps1
```

See `docs/debugging-workflow.md` for detailed usage.

### Inspect client exceptions

```powershell
.\tools\clientlog.ps1
```

Find the first type-conversion or deserialization error before working through downstream failures.

## Workflow

1. Confirm the running build and source directory.
2. Record a minimal reproduction.
3. Validate the target response with `proto.ps1`.
4. Capture one real request and response with `trace.ps1`.
5. Inspect client exceptions with `clientlog.ps1`.
6. Fix the issue and run the build, static checks, and relevant regression tests.

## Protocol rules

- List fields must be empty arrays, never `null`.
- New commands require a real handler, not an empty fallback.
- Every response must pass contract validation.
- The compatibility baseline is client `4.0.25034`.
- Protocol changes require captured evidence and a regression scenario.

## Related documentation

- [Debugging workflow](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/debugging-workflow.md)
- [Client checklist](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/client-checklist.md)
- [Engineering quality](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/engineering-quality.md)
