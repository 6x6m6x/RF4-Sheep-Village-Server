# 拆分 bite-bait-and-spawn 能力契约

Status: done

## Problem Statement

`specs/capabilities/bite-bait-and-spawn.md` 共 150 行，超过 doccheck 的 80 行软上限
（`[cap-size]` 提示）。单页同时承载饵料与咬钩判定、派鱼与区域、咬钩节奏三块互不相同的
契约，按主题查阅和更新都要在长页里来回定位。

## Solution

按主题拆成三个子页，原文件保留为索引页：既有引用（`CLAUDE.md`、`docs/agents/domain.md`、
其他能力契约与历史 spec）继续指向原路径即可解析。契约内容只移动位置，不改语义、阈值和
开关默认值。

## User Stories

1. 作为维护者，我可以按主题直接打开对应契约页，不必在 150 行里定位。
2. 作为评审者，`go run ./tools/doccheck` 不再出现该文件的 `[cap-size]` 提示。

## Implementation Decisions

- `bite-and-bait.md`：§1 饵料消耗时机、§2 选中钩与饵、§3 鱼口与食性、§4 饵料轮换、
  §5 嘬饵否决与鱼离场推送（14/15）。
- `fish-spawn.md`：§6 派鱼档位与发鱼模式、§7 硬性鱼口门与空候选语义、
  §8 区域固定鱼种名册。
- `bite-pace.md`：§9 咬钩节奏与饵效控速。
- `bite-bait-and-spawn.md` 保留为索引页：用法说明、三个子页入口、原「提交前快速自检」清单。
- 保留原章节编号（§1-§9），历史 spec 中的「§9」等引用仍能对应到 `bite-pace.md`。
- 不修改任何契约语义、阈值、开关默认值，也不改动历史 `specs/changes/*` 的既有引用。

## Testing Decisions

- `go run ./tools/doccheck`：`[cap-size]` 提示消失，issues=0、notes=0。
- 内容一致性：用 `Compare-Object` 对比拆分前原文与四个新文件的行集合，差异应只剩新增的
  标题、用法说明与子页链接，没有契约条目增删。

## Out of Scope

- 不重写契约内容、不调整阈值与默认值。
- 不合并或重命名其他能力契约。
