# 管理后台与控制面板新增法文（并新增 README 法文版）

Status: ready

## Problem Statement

管理后台（8080 的 `/admin/`）与控制面板（9500）目前支持中文、英文、俄文、日文四种语言，
语言表 `langSpecs` / `langs` 里没有法文，前端 `LANGS` 也只有四档。
法语用户打开页面时 `Accept-Language: fr-FR` 不被识别，回落到中文；
切换控件里没有法语入口，只能靠 `?lang=` 手改——而且也没有 `fr` 可选。
项目 README 同样只有中文、英文、俄文、日文四份，法语用户在仓库主页也没有入口。

## Solution

页面打开时多一个 `?lang=fr` / FR 按钮；法语浏览器首次访问自动选法文；
整站（侧栏、页面、弹窗、提示、动态拼句）显示法文；缺译条目回退英文，再回退中文原文。
README 增加法文版，五份 README 互相链接。

## User Stories

1. 作为法语管理员，我希望浏览器语言是 fr 时自动得到法文界面，以便不用每次手动切。
2. 作为中文/英文/俄文/日文用户，我希望现有页面逐字不变，以便既有习惯不被打断。
3. 作为法语用户，我希望法文页里不出现任何中文（含全角标点），法文的变音符号必须正常显示。
4. 边界：cookie 里存着已下线的语言值时按非法值处理并回落。
5. 边界：法文缺失的条目回退英文，英文也缺则回退中文原文，不出现空白或 key。
6. 边界：法文页的 `<title>`、`aria-label`、切换控件同样不得含 CJK。

## Implementation Decisions

- **语言表驱动**：`internal/admin/lang_page.go` 的 `langSpecs` 与 `internal/panelui/panelui.go` 的 `langs`
  各加一行 `fr`（code / htmlLang / title / native / aria / accept）：
  - 管理后台 title = `RF4 Console d'administration`，面板 title = `RF4 Serveur local`；
  - `native = "FR"`，`aria = "Langue"`，`accept = ["fr"]`。
  判定、协商、切换控件、页面壳四处同时生效，不写 `if lang == "fr"`。
- **前端回退链**：`LANGS` 只是切换控件的展示顺序，**回退用显式的 `FALLBACK` 表**：
  `en→zh`、`ru→en→zh`、`ja→en→zh`、`fr→en→zh`。法文不借俄文/日文——
  法语用户读不懂西里尔字母和日文汉字，那是把「没翻译」换成「看不懂的另一种外语」。
  `BY_LANG` 增加 `fr: FR`；`locales.data.js` 由 `tools/gen_admin_i18n.py` 生成，
  其 `LANGS = ["en","ru","ja","fr"]` 与 `TEMPLATES` 五列（zh 正则 / en / ru / ja / fr）。
- **字典**：新增 `internal/admin/web/app/locales/fr.json`，键集与 zh 完全相同（1613 键）；
  生成器校验键集相等，不等就退出码 1。
- **控制面板**：新增 `tools/panel_fr.py`（`FR_BY_ZH` 与 `panel_en.EN_BY_ZH` 同键集、
  `FR_RULES` 与 `panel_en.RULES` 逐条同正则同顺序）；`tools/gen_panel_i18n.py` 增加
  `LANG_TABLES["fr"]` 与 `LANG_CHAIN["fr"] = ["fr","en","zh"]`，与前端 `FALLBACK` 同口径。
- **判据沿用零 CJK**：法文写拉丁字母加变音符号（é è ç à ù ô î ï œ），这些码位都不在 CJK 区间，
  所以 fr 与 en/ru 同判据（`cjkRE` / `CJK`），不引入新的字形抽样集。
  ja 的「零简体字形」判据与既有 zh/en/ru 断言逐条保留。
- **测试里把 fr 当非法语言码的地方必须换掉**：加 fr 之后 `/?lang=fr` 会变成合法，
  原有用例（`lang_page_test.go` 的「非法 query 落到 cookie」、`panelui_test.go` 同名用例、
  `TestRenderIndexUnknownLangFallsBack`、`TestRenderPanelUnknownLangFallsBack`、
  `TestIsLang` 的非法值列表）改用 `de` / `es`，否则测试与实际语言表互斥、必红。
- **不动的事**：不碰协议、不改表结构、不改服务端返回的玩家数据/日志正文（它们本来就不在字典里）。
- **回滚**：删除 `locales/fr.json`、`tools/panel_fr.py`、`README.fr.md`，
  把两处语言表与两处生成器的 fr 项去掉、`i18n.js` 的 `LANGS` 去掉 `fr`，
  重新生成两个生成物即可回到四语言。

## Testing Decisions

- **Go 单元**（`internal/admin/lang_page_test.go`、`internal/panelui/panelui_test.go`）：
  - `?lang=fr` / cookie fr / `Accept-Language: fr-FR` 三种入口都能选中 fr；
  - fr 页面壳 `<html lang="fr">`、`<title>`、`window.__LANG__="fr"`、切换控件五入口齐全且零 CJK；
  - 既有的 zh/en/ru/ja 断言逐条保留（回归：改语言表不能让旧行为松动）。
- **前端数据层**（`internal/admin/i18n_ui_test.cjs`，`node --test`）：
  - zh/en/ru/ja/fr 五语言键集相等；
  - fr 字典零 CJK、零空值；ru 仍零 CJK；ja 仍零简体字形；
  - `tr()` 在 fr 下能把既有中文整句翻成法文；模板五列对齐、正则仍以 `$` 结尾。
- **真实 DOM 回归**：`scanResidue(browser, 'fr', CJK, 'fr')` 扫总览页可见文本，断言零 CJK、无 JS 错误；
  刷新按钮用例扩到五语言。本机无 playwright 依赖时该用例不执行，交付时如实披露。
- **生成器一致性**：`python tools/gen_admin_i18n.py --check` 与
  `python tools/gen_panel_i18n.py --check` 都必须退出码 0。
- **回滚后变红的测试**：上面每一条都依赖新增的 fr 字典或语言表行，删掉即红。
- **门禁**：`go build ./...`、`go vet ./...`、`go test ./...`。

## Out of Scope

- 服务端日志、玩家昵称、服务器报错原文不翻译（既有口径：这些是数据不是 UI）。
- 游戏客户端内的语言（不在本仓库）。
- `docs/` 下的技术文档不新增法文版（面向中文维护者，README 已注明）。
- 不新增法文字体（沿用 system-ui 回落）。
- 不做法文与加拿大法文的区域变体区分，统一使用法国法语拼写与 vous 称谓。

## Further Notes

- [事实] `internal/admin/lang_page.go` 与 `internal/panelui/panelui.go` 原语言表只有 zh/en/ru/ja；
  `langCodes()` 由表推导，加行即扩展。
- [事实] `internal/admin/web/app/i18n.js` 的 `tr()` 与 `translateDom()` 按 `LANG !== 'zh'` 生效，
  加第五语言不需要改这段判定，但 `BY_LANG` 必须补 `fr`，否则 `pick()` 取不到值会回落 zh 原文。
- [事实] `tools/gen_admin_i18n.py` 的 `render()` 按 `LANGS` 循环导出，`TEMPLATES` 列数由 `len(LANGS)` 校验；
  只加 `LANGS` 不加模板列会被 `模板列数与 LANGS 不一致` 拦下。
- [事实] `tools/gen_panel_i18n.py` 的 `rules_align()` 强制各语言规则与 `panel_en.RULES` 逐条同正则；
  `panel_fr.py` 的 `FR_RULES` 必须严格对齐，否则生成器退出码 2。
- [事实] 上一个语言（ja）的 PR #639 审查暴露了四个 P2：内容快照落后 main、`tr()` 用 CJK 判残留误拆
  已译整句、回退链与 spec 相反、新增的 Node UI 测试自身失败。本次法文必须逐条避开：
  字典与 README 群号/OFCM 段落对齐当前 main；`RESIDUE_RE` 对 fr 用 CJK 判据不放松；
  回退链写死为 `fr→en→zh`；新增测试用例先在本机跑通再提交。
- [假设] 法文译文由人工校对的机器辅助译本起步，术语以仓库内术语表为准；
  后续可用同一份 `locales/fr.json` 迭代，不改代码。
