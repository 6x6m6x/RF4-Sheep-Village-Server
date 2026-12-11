# 三张表怎么读

三张 CSV 都是 UTF-8，第一行是列名。统计基线为 [82b99b2](https://github.com/OpenFisherCommunity/rf4_server_simulator/tree/82b99b2e9420a516dcf684c4035b4f0c734e344b)。`attrs.csv` 里每条路径都从 `item_def.attrs_json` 起算。**先选类别，再看完整路径。** 末级键、中文简称、槽号都不能单独当作查询键。

## categories.csv：一行一个类别

| 列 | 含义 |
|---|---|
| `category`、`label` | 类别号和查表用的简称。以类别号为准。 |
| `definitions` | 该类在 `item_def` 里的行数。 |
| `top_keys`、`paths` | 顶层键数、展开后的路径数。`paths` 已含顶层键。 |
| `simulator`、`tests_only`、`pending` | 分别统计该类 `reader` 为“模拟器”“社区测试”“待核”的路径。三列相加等于 `paths`。 |
| `use_unknown`、`unit_unknown` | 分别数 `use`、`unit` 等于 `unknown` 的行。与前面三列重叠，不能累加。 |
| `instance_type`、`instance_slots` | [社区显式指定的实例类型](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/82b99b2e9420a516dcf684c4035b4f0c734e344b/internal/gameserver/items.go#L27)及其槽表链接。前者空白表示没有显式映射，后者空白表示这里没有对应槽表链接。 |

78 行中，77 个类别有定义。类别 2 只有实例映射，`definitions=0`、`paths=0`。因此按 `attrs.csv` 去重只会得到 77 个类别。

## attrs.csv：一行一个类别下的完整路径

| 列 | 含义 |
|---|---|
| `category`、`label`、`path` | `category + path` 唯一。对象本身占一行，子键各占一行。`[]` 遍历数组对象；`[fopbhlmkcpe=3]` 只取类型 3 的元素。写 SQL 时改用 `json_each` 和条件筛选。 |
| `json_type` | 库里实际出现的 JSON 类型，多种以竖线分隔。`integer` 可能存的是浮点位型，须按读取代码解码。 |
| `present`、`non_null`、`zero` | 以物品定义为单位，分别数有该路径、至少有一个非空值、至少有一个数字零的记录。空数组算非空，布尔假不算零。 |
| `reader`、`source` | “模拟器”指取值或赋值代码，“社区测试”指测试断言；链接固定到该提交的具体行。“待核”表示这份表未核到社区读法，链接留空。 |
| `use`、`unit`、`caution` | 只说明链接处的用法、单位或数值种类，以及例外。`unknown` 是证据不足；“不适用”指该项不需要单位。 |
| `child_category`、`child_path`、`comparison` | 关联独立子件的类别和属性路径，以及本库的比对结果。`child_path` 为空时看 `comparison`：可能对应子对象本身、SQL 列或空值。 |
| `case` | [客户端对照](client-comparison.md)的 A 至 F 小节。它是阅读入口，不能代替 `reader` 或改变待核状态。 |

`definitions − present` 是未出现该路径的定义数。嵌套路径未出现，也可能是父对象为空或数组没有匹配项。`present − non_null` 是出现了该路径、但该条定义里的对应值全为 null 的记录数。

例如类别 13 的材料强度要查 `mbnambppbom.kngaaefkpka`，连接件强度要查 `lbadjgllglo.kngaaefkpka`。查当前装备又要转到实例。把这几项合成一个“前导强度”，会丢掉来源和条件。

## parts.csv：一行一条装配路径

| 列 | 含义 |
|---|---|
| `category`、`child_path`、`child_category` | 父类别、父定义里的子件路径、子类别。这里的 `child_path` 从父件起算；`attrs.csv` 的同名列从独立子件起算。 |
| `elements` | 子对象数。一个拟饵有多个钩，就计多个。 |
| `flags_same`、`xor_4096`、`xor_16777216` | 内嵌状态与独立定义相同，或只在指定的二进制位上不同。此版三列之和等于 `elements`。 |
| `kind_nonempty`、`brand_nonempty` | 匹配到的独立定义中，对应列非空的子件数。 |

库内逐项相等只证明这份库里的对应关系。即便两列值相同，仍需另找读取点才能判定用途。
