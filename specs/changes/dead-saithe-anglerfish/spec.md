# 恢复钓鮟鱇对三种死鱼饵的识别

Status: done

## Problem Statement

开启普通食性规则后，挪威海的死鱼底部钓组用死绿青鳕时没有候选鱼。死鲭鱼和死鲱鱼也无法钓到钓鮟鱇。

## Solution

保留钓鮟鱇的四款 Jiggmeister 拟饵和现有前置条件，补齐三个已有偏好记录的死鱼饵。

## User Stories

1. 在挪威海使用死绿青鳕、死鲭鱼或死鲱鱼时，钓鮟鱇能进入候选。
2. 现有拟饵仍可使用。是否中鱼仍由原有鱼口、钓点和权重决定。

## Implementation Decisions

- 仅修改编译期普通食谱中钓鮟鱇的一行。只读静态库 `fish_bait_pref` 的 `lophius_p` 与严格规则底钓清单均列出这三项。
- 公开的[挪威海钓鮟鱇饵料统计](https://rf4map.ru/statistics?fish=122&tab=bait)也列出死绿青鳕和死鲭鱼。[死鲱鱼统计](https://rf4-map.ru/records/norway?bait=mertvaya-seld&fish=morskoy-chert&period=all&view=bait)包含钓鮟鱇。以上为第三方渔获记录，无法据此推断概率。
- 不改变后台覆盖、严格规则、协议、玩家存档或静态数据库。回退此提交即可恢复旧食谱。

## Testing Decisions

`TestMarineDeadFishBaitAtAnglerfishSpot` 使用只读静态库和临时玩家库，装配 59 号钓组和三种死鱼饵，验证挪威海 120 米标点的预抽候选权重与逐钩判鱼结果。回退食谱改动后，三组测试均无法选中钓鮟鱇。

## Out of Scope

不调整其他鱼种、海图区域、开口概率或上鱼时长。
