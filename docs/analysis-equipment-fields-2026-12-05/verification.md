# 从社区库和客户端分别复验

先选要核哪一项。查字段有没有、在哪个类别、换一列会影响多少条定义，只需社区静态库。查客户端实际用了什么值，再核[原版对照](client-comparison.md)。

## 版本和输入

| 输入 | 版本或 SHA-256 |
|---|---|
| 社区代码 | [审核基线 82b99b2](https://github.com/OpenFisherCommunity/rf4_server_simulator/tree/82b99b2e9420a516dcf684c4035b4f0c734e344b) |
| `server_data/static.sqlite3` | `0898804cfd0a6c21c9d1a15795eda0ede8e4cf7673cd598b60eafd4e6b535a95` |
| RF4 Windows | 4.0.25034，Unity 2022.3.62f3，元数据 v31 |
| `GameAssembly.dll` | `8a6d9e6c1375d03cbd215881bb2f1e92be3b4a8a34a990eb7c9f4a7379344971` |
| `global-metadata.dat` | `c033e95baaa6da8b3a235ca78fc09b05a50c1849fbf803550592f628a37254a1` |

客户端哈希与[社区搏鱼案例](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/docs/analysis-client-fight-equipment-evidence-2026-12-05.md#L7)相同。查看地址时，用工具显示的模块基址加 RVA。哈希变了，先重新找读取点。对照时只改一个输入。静态查到的除数、人工输入的返回值、真实游戏里的触发条件，各自记结果。

## 哪些复验实际执行了

- [事实 · 客户端静态] 按本版哈希回查对照页的 50 处 RVA，区分函数入口、取值指令和运算指令。其中 19 组逐项核了字段偏移、除法和被引用的常数。读到指令不代表某场游戏触发过这个分支。
- [事实 · 原版离线实测] 本轮重跑 B 的 5 组重量、E 的 5 组拟饵、F 的 3 组鱼饵输入，返回值均与表中一致。竿弯曲、轮、电机和前导刷新沿用已有离线记录。没有把它们计入这 13 组。
- [事实 · 社区测试] 本轮运行下文 8 项现有测试，另用 5 组挂饵输入对照社区函数。它们和原版的 5 组拟饵输入不是同一项测试。

## 类别和路径

用支持 JSON 的 SQLite，以只读方式打开社区静态库：

```text
sqlite3 -readonly server_data/static.sqlite3
```

```sql
SELECT count(DISTINCT category) AS categories, count(*) AS definitions FROM item_def;
```

预期 77 个有定义的类别、16,434 条定义。类别表另列只有实例映射的类别 2，共 78 行。只查这个库，不需要玩家存档。复算 [attrs.csv](attrs.csv) 时：

1. 逐条解析 `attrs_json`，收集对象键和子键。以 `(category, path)` 去重，保留对象本身。数组下标统一成 `[]`；标量数组只保留整列。
2. 遇到 `dmcgapifbdm`，用每项的 `fopbhlmkcpe` 分组，再展开键。一条竿可以有多个同类型加成。
3. 对每条外层定义分别收集出现、非空、数值为零的路径，然后计数。预期 825 条顶层路径，360 条子路径。`source` 指向人工核过的社区用法，不靠出现次数推用途。

```sql
SELECT json_extract(e.value,'$.fopbhlmkcpe') AS branch,
       count(*) AS entries, count(DISTINCT p.numeric_id) AS definitions
FROM item_def AS p, json_each(p.attrs_json,'$.dmcgapifbdm') AS e
WHERE p.category=3 AND e.type='object' GROUP BY 1;
```

预期 `分支 / 元素数 / 有该分支的竿定义数`：`3 / 100 / 100`、`4 / 545 / 221`、`6 / 39 / 39`、`9 / 228 / 228`。数元素和数竿，结果会不同。

### 核对 CSV 的分母

按 [schema.md](schema.md) 筛 `attrs.csv`。分别数 `reader=模拟器`、`社区测试`、`待核`，预期 158、2、1,025；再分别数 `use=unknown`、`unit=unknown`，预期 1,025、1,042。按类别与 `categories.csv` 的同口径列逐项比较。类别 2 的定义数、路径数和各项小计均为 0。

## 承力

这些列把单精度数的 32 位存为整数。[社区解码函数](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/gear_physics.go#L109)按原来的位解释数值。下面只统计缺值、零和正的有限数，不能把存储的整数直接当千克。

```sql
WITH x AS (
  SELECT category,
    CASE WHEN category=6 THEN json_extract(attrs_json,'$.mlfjkaoicdn.omghfmdfjpc')
         ELSE json_extract(attrs_json,'$.kngaaefkpka') END v
  FROM item_def WHERE category IN (3,6,11,12,13,14,15,57,69,70)
)
SELECT category,count(*) AS total,sum(v IS NULL) AS missing_or_null,
       sum(v IS 0) AS zero,
       sum(CASE WHEN typeof(v)='integer' AND v BETWEEN 1 AND 2139095039 THEN 1 ELSE 0 END) AS positive
FROM x GROUP BY category;
```

与[承力统计](client-comparison.md#d)逐行比较。此版每类的三种计数之和等于定义数。若对不上，先查是否多了其他编码、负值或非有限数。

```sql
SELECT json_type(attrs_json,'$.kngaaefkpka') IS NULL AS no_top_key,
       json_type(attrs_json,'$.mbnambppbom') AS material,
       json_type(attrs_json,'$.lbadjgllglo') AS connector, count(*)
FROM item_def WHERE category=13 GROUP BY 1,2,3;
```

`no_top_key=1` 表示顶层没有这个键；`material` 和 `connector` 返回文本 `null` 则表示键存在、值为空。预期两列都空 52 条，只有材料 8 条，两者都有 121 条。

## 部件

先核组合键是否唯一，再用子件的类别 `mgkfaekpnoj` 和物品名 `nhjofmmmngl` 找独立定义。社区在[装配子件](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/materialize.go#L46)和[装配原配钩](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/materialize.go#L153)时也读取了这些标识中的相应字段。

```sql
SELECT count(*) AS duplicate_pairs FROM (
  SELECT 1 FROM item_def GROUP BY category,item_id HAVING count(*)>1
);
```

预期 0。下一条把配件数组逐个展开，也保留没有匹配上的对象。最后两列只数两份状态值哪个二进制位不同。

```sql
WITH child AS (
  SELECT p.category AS parent, j.value AS obj
  FROM item_def AS p, json_tree(p.attrs_json) AS j
  WHERE j.type='object' AND j.parent IS NOT NULL
    AND json_type(j.value,'$.mgkfaekpnoj')='integer'
), pairs AS (
  SELECT parent, json_extract(obj,'$.iofbjlaadfg') AS child_id,
         d.numeric_id AS ref_id, json_extract(obj,'$.hgaijieklek') AS a,
         json_extract(d.attrs_json,'$.hgaijieklek') AS b
  FROM child LEFT JOIN item_def AS d
    ON d.category=json_extract(obj,'$.mgkfaekpnoj')
   AND d.item_id=json_extract(obj,'$.nhjofmmmngl')
)
SELECT parent, count(*) AS elements, sum(child_id IS 0) AS zero_id,
       sum(ref_id IS NOT NULL) AS found, sum(a=b) AS same,
       sum(((a|b)-(a&b))=4096) AS xor_4096,
       sum(((a|b)-(a&b))=16777216) AS xor_16777216
FROM pairs GROUP BY parent;
```

| 父类别 | 子件数 | 编号为零 | 找到独立定义 | 状态相同 | 差 4096 这一位 | 差 16777216 这一位 |
|---|---:|---:|---:|---:|---:|---:|
| 3 竿 | 2,365 | 2,365 | 2,365 | 0 | 0 | 2,365 |
| 6 轮 | 3,505 | 3,505 | 3,505 | 3,343 | 162 | 0 |
| 13 前导 | 250 | 250 | 250 | 0 | 250 | 0 |
| 17 拟饵 | 3,299 | 3,299 | 3,299 | 0 | 3,299 | 0 |
| 63 总成 | 360 | 360 | 360 | 240 | 120 | 0 |
| 合计 | 9,779 | 9,779 | 9,779 | 3,583 | 3,831 | 2,365 |

[事实 · 库内对照] 再把独立定义的 `attrs_json` 逐键和子对象比较。除了状态位 `hgaijieklek`，其余属性都相等。子件的 `lleaklpfafc`、`hbeoppcmhgg` 分别与独立行的 `kind`、`brand` 相等。某条路径全为空时不定含义。[parts.csv](parts.csv) 按 25 条装配路径列出这些计数。

[推断] 导入或排查时，保留两份状态值和来源。**不要直接把差异位写进实例。** 例如社区[装竿部件](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L1008)取独立定义的状态，再单独处理竿坯。库内差异还不能说明各位在客户端的用途。

## 拟饵

只对类别 17 这两列做下列比较。先查它们是否都是非负有限单精度数的整数位型：

```sql
WITH x AS (
  SELECT json_extract(attrs_json,'$.hkgndoipdlc') AS f5,
         json_extract(attrs_json,'$.bbhhojphpfa') AS f9
  FROM item_def WHERE category=17
)
SELECT count(*) AS total, sum(f5<>f9) AS different,
       sum(typeof(f5)<>'integer' OR typeof(f9)<>'integer'
           OR f5 NOT BETWEEN 0 AND 2139095039
           OR f9 NOT BETWEEN 0 AND 2139095039) AS invalid
FROM x;
```

预期 `3178 / 3015 / 0`。只有 `invalid=0` 才用下一条简写。正数的单精度位型与大小同序，4.0 对应十进制整数 1082130432。

```sql
SELECT json_extract(attrs_json,'$.bbhhojphpfa') BETWEEN 1 AND 1082130432 AS current_f9,
       json_extract(attrs_json,'$.hkgndoipdlc') BETWEEN 1 AND 1082130432 AS alternate_f5,
       count(*) AS definitions
FROM item_def WHERE category=17 GROUP BY 1,2 ORDER BY 1 DESC,2 DESC;
```

预期四组计数依次为 327、2,422、1、428。这里比较原值，模拟的是给**同一个长度条件**换输入。

[事实 · 社区函数对照] 在临时测试库里建类别 17 的拟饵定义及挂载项，固定类型为 5。用 `math.Float32bits` 分别写 f5、f9。按[现有挂饵测试](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/qualification_rules_test.go#L1113)调用 `qualificationMountedBait`，把返回的类别和长度填入事件，调用 `qLureLenAtMost(4)`；用同一物品名调用 `loadLureAttributes`。五组实际结果如下：

| f5 | f9 | 快照 LenCM | 咬口 SizeCM | 长度条件 |
|---:|---:|---:|---:|---|
| 10 | 2 | 2 | 10 | 通过 |
| 3 | 5 | 5 | 3 | 不通过 |
| 10 | 4 | 4 | 10 | 通过 |
| 10 | 0 | 0 | 10 | 不通过 |
| 1 | 2 | 2 | 2 | 通过 |

末行能查出模拟器咬口模块的下限。第四行显示资格模块保留零。原版另一取值函数的下限 1 见[客户端对照 E](client-comparison.md#e)，尚无证据表明它负责资格判定。这是合成输入的函数对照，未执行完整任务结算。

## 社区已有的回归测试

在社区仓库根目录执行，Go 1.27.3。下列 8 项已通过，覆盖竿加成、抛投摩擦、电机装配、自制前导、铅芯线、原配和换装钩、拟饵类别。

```text
go test -mod=readonly ./internal/gameserver -run '^(TestEffectiveFishingSkillsUseOnlyCurrentOwnedRod|TestReelCastFrictionImprovesWithBearingOilAndDurability|TestElectricReelMotorMaterialized|TestCraftedLeaderEntersStrengthChain|TestLeadcoreDefinitionsCarryLengthAndRigidity|TestMountedHookDefReadsEmbeddedLureHookDurability|TestMountedHookDefReadsSwappedLureHookRow|TestQualificationMountedBaitReadsLureType)$' -count=1 -v
```

上面的命令只跑现有测试。五组拟饵输入是另加的本地对照，原版离线结果另见[客户端对照](client-comparison.md)。

## 文档检查

```text
go run ./tools/doccheck
doccheck: docs=57 specs=191 links=148 refs=180 issues=0 notes=0
git diff origin/main...HEAD --check
（无输出）
```
