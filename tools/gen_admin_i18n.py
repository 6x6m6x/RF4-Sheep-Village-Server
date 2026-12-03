#!/usr/bin/env python3
r"""生成 internal/admin/web/app/locales.data.js（管理后台 i18n 字典，生成物）。

源与产物（都在仓库内，脚本只用标准库，不需要 node）：
  输入  internal/admin/web/app/locales/zh.json  zh 原文（key → 中文）
  输入  internal/admin/web/app/locales/en.json  en 译文（key → 英文，键集与 zh 相同）
  输入  本文件里的 TEMPLATES（带占位的中文句式 → 英文模板，按顺序匹配）
  产物  internal/admin/web/app/locales.data.js  ZH / EN / TEMPLATES 三个导出

口径：
  - 字典按 key 排序输出，键集必须两边相同（脚本会校验，不等就退出码 1）。
  - 正则里的非 ASCII 字符输出成 \uXXXX，源码保持纯 ASCII，避免编辑器/换行差异。
  - 模板按「整句匹配」用：正则必须以 $ 结尾，杜绝把「后面还有内容」的服务器原文截断替换。

用法：
  python3 tools/gen_admin_i18n.py            # 生成并写入
  python3 tools/gen_admin_i18n.py --check    # 只比较，不写文件；不一致退出码 1
退出码：0 = 一致/写入成功；1 = 键集不等或 --check 不一致。
"""
import argparse
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_REPO = os.path.dirname(HERE)

# 带插值的句式：中文（zh 原文，匹配用）→ 英文模板（{0}/{name} 占位）。
# 只放「整句」规则；捕获组里的玩家名、ID、服务器原文不进字典，原样保留。
TEMPLATES = [
    ('^(?<n>\\d+)\\s*分钟前$', '{n} min ago', '{n} мин назад', '{n} 分前', 'il y a {n} min'),
    ('^(?<n>\\d+)\\s*小时前$', '{n} h ago', '{n} ч назад', '{n} 時間前', 'il y a {n} h'),
    ('^(?<n>\\d+)\\s*天前$', '{n} d ago', '{n} дн. назад', '{n} 日前', 'il y a {n} j'),
    ('^(?<n>\\d+)\\s*项$', '{n} items', '{n} шт.', '{n} 件', '{n} éléments'),
    ('^(?<n>\\d+)\\s*条$', '{n} rows', '{n} стр.', '{n} 行', '{n} lignes'),
    ('^(?<n>\\d+)\\s*项修改尚未保存$', '{n} unsaved change(s)', 'Не сохранено изменений: {n}', '未保存の変更 {n} 件', '{n} modification(s) non enregistrée(s)'),
    ('^未达标 (?<a>[\\d.]+)% · 合格 (?<b>[\\d.]+)% · 奖杯 (?<c>[\\d.]+)% · 蓝冠 (?<d>[\\d.]+)%$', 'Below {a}% · Qualified {b}% · Trophy {c}% · Blue crown {d}%', 'Ниже нормы {a}% · Зачёт {b}% · Трофей {c}% · Синяя корона {d}%', '未達 {a}% · 合格 {b}% · トロフィー {c}% · ブルークラウン {d}%', 'Sous la norme {a}% · Validé {b}% · Trophée {c}% · Couronne bleue {d}%'),
    ('^普通上限 (?<a>[\\d.]+) 秒$', 'Normal max {a}s', 'Обычный предел {a} с', '通常上限 {a} 秒', 'Maximum normal {a} s'),
    ('^普通上限 (?<a>[\\d.]+) 秒 / 饵上限 (?<b>[\\d.]+) 秒$', 'Normal max {a}s / lure max {b}s', 'Обычный предел {a} с / предел приманки {b} с', '通常上限 {a} 秒 / エサ上限 {b} 秒', 'Maximum normal {a} s / maximum leurre {b} s'),
    ('^(?<n>\\d+) 件商品有覆盖价$', '{n} items have override prices', 'Позиций с переопределённой ценой: {n}', '上書き価格の商品 {n} 件', '{n} articles ont un prix surchargé'),
    ('^共 (?<n>\\d+) 条$', '{n} rows total', 'Всего строк: {n}', '全 {n} 行', '{n} lignes au total'),
    ('^本地 · (?<p>\\d+) · v(?<v>.+)$', 'Local · {p} · v{v}', 'Локально · {p} · v{v}', 'ローカル · {p} · v{v}', 'Local · {p} · v{v}'),
    ('^在线、档案、物品、参数条数来自 (?<u>.+?)。$', 'Online, profiles, items and tunable counts come from {u}.', 'Число игроков в сети, профилей, предметов и параметров берётся из {u}.', 'オンライン数・プロフィール・アイテム・パラメータの件数は {u} から取得しています。', "Le nombre de joueurs en ligne, de profils, d'articles et de paramètres provient de {u}."),
    ('^关键口径来自 (?<a>.+?) 与 (?<b>.+?)。$', 'Key settings come from {a} and {b}.', 'Ключевые значения берутся из {a} и {b}.', '主要な設定値は {a} と {b} から取得しています。', 'Les réglages clés proviennent de {a} et {b}.'),
    ('^日志来自审计表 (?<a>.+?)，不是进程日志。$', 'Log rows come from the audit table {a}, not the process log.', 'Записи журнала берутся из таблицы аудита {a}, а не из журнала процесса.', 'ログはプロセスログではなく監査テーブル {a} から取得しています。', "Les lignes de journal proviennent de la table d'audit {a}, et non du journal du processus."),
    ('^RF4 (管理工作台|管理后台)?\\s*·\\s*本地\\s*(?<p>\\d+)$', 'RF4 Workbench · local {p}', 'RF4 Рабочее место · локально {p}', 'RF4 ワークベンチ · ローカル {p}', "Console d'administration RF4 · local {p}"),
    ('^(?<d>.+) · 本地 (?<p>\\d+)$', '{d} · local {p}', '{d} · локально {p}', '{d} · ローカル {p}', '{d} · local {p}'),
    ('^范围 (?<a>\\S+) – (?<b>.+)$', 'range {a} – {b}', 'диапазон {a} – {b}', '範囲 {a} – {b}', 'plage {a} – {b}'),
    ('^默认 (?<v>.+)$', 'default {v}', 'по умолчанию {v}', '既定 {v}', 'par défaut {v}'),
    ('^(?<v>[\\d.]+) 倍$', '{v}×', '{v}×', '{v}倍', '{v}×'),
    ('^最长 (?<v>.+)$', 'max {v}', 'не более {v}', '最大 {v}', 'maximum {v}'),
    ('^固定 (?<v>.+)$', 'fixed {v}', 'фиксировано {v}', '固定 {v}', 'fixe {v}'),
    ('^先显示 (?<n>.+)$', 'showing first {n}', 'сначала показано {n}', '先頭 {n} 件を表示', 'affichage des {n} premiers'),
    ('^本地 (?<v>.+)$', 'local {v}', 'локально {v}', 'ローカル {v}', 'local {v}'),
    ('^(?<n>[\\d.]+) (?<u>秒|分钟|小时|米|克|件|条|项|封|个)$', '{n} {u}', '{n} {u}', '{n} {u}', '{n} {u}'),
    ('^(?<v>[\\d.]+) %/秒$', '{v} %/s', '{v} %/с', '{v} %/秒', '{v} %/s'),
    ('^本次查询显示 (?<a>[\\d.]+) / (?<b>[\\d.]+) 件$', 'Showing {a} of {b} items', 'Показано {a} из {b} шт.', '{b} 件中 {a} 件を表示', 'Affichage de {a} sur {b} éléments'),
    ('^(?<a>[\\d.]+) 银 / (?<b>[\\d.]+) 金 / (?<c>[\\d.]+) 件$', '{a} silver / {b} gold / {c} pcs', '{a} сер. / {b} зол. / {c} шт.', '{a} 銀 / {b} 金 / {c} 個', '{a} argent / {b} or / {c} pièces'),
    ('^(?<a>[\\d.]+) 银 / (?<b>[\\d.]+) 金$', '{a} silver / {b} gold', '{a} сер. / {b} зол.', '{a} 銀 / {b} 金', '{a} argent / {b} or'),
    ('^(?<n>[\\d.]+) (?<u>秒|轮|件|个|种|条|项|封|米|克|小时|分钟)$', '{n} {u}', '{n} {u}', '{n} {u}', '{n} {u}'),
    ('^(?<n>[\\d.]+) 种鱼$', '{n} species', 'видов рыбы: {n}', '魚 {n} 種', '{n} espèces'),
    ('^(?<n>[\\d.]+) 个格子$', '{n} cells', 'ячеек: {n}', 'マス {n} 個', '{n} cases'),
    ('^(?<n>[\\d.]+) 个型号$', '{n} models', 'моделей: {n}', 'モデル {n} 種', '{n} modèles'),
    ('^(?<n>[\\d.]+) 种鱼 · 仅影响此水域$', '{n} species · this water only', 'видов рыбы: {n} · только этот водоём', '魚 {n} 種 · この水域のみ', "{n} espèces · ce plan d'eau uniquement"),
    ('^启用全部 (?<n>[\\d.]+) 种$', 'Enable all {n}', 'Включить все ({n})', '全 {n} 種を有効化', 'Tout activer ({n})'),
    ('^停用全部 (?<n>[\\d.]+) 种$', 'Disable all {n}', 'Отключить все ({n})', '全 {n} 種を無効化', 'Tout désactiver ({n})'),
    ('^共 (?<n>[\\d.]+) 条$', '{n} rows', 'всего строк: {n}', '全 {n} 行', '{n} lignes au total'),
    ('^第 (?<n>[\\d.]+) 组$', 'Group {n}', 'Группа {n}', 'グループ {n}', 'Groupe {n}'),
    ('^已填入 (?<n>[\\d.]+) 个空白阶段。$', 'Filled in {n} blank stages.', 'Заполнено пустых этапов: {n}.', '空のステージを {n} 件入力しました。', '{n} étapes vides ont été remplies.'),
    ('^店铺列表（(?<n>[\\d.]+) 家）$', 'Shop list ({n})', 'Список магазинов ({n})', 'ショップ一覧（{n} 店）', 'Liste des boutiques ({n})'),
    ('^找到 (?<n>[\\d.]+) 个$', 'Found {n}', 'Найдено: {n}', '{n} 件見つかりました', '{n} trouvé(s)'),
    ('^间隔 (?<n>[\\d.]+) 秒$', 'Every {n} s', 'Интервал {n} с', '間隔 {n} 秒', 'Toutes les {n} s'),
    ('^阶段 (?<n>[\\d.]+)$', 'Stage {n}', 'Этап {n}', 'ステージ {n}', 'Étape {n}'),
    ('^（(?<n>[\\d.]+) 项，一般不用改）$', '({n} items, usually left alone)', '({n} шт., обычно менять не нужно)', '（{n} 件、通常は変更不要）', '({n} éléments, à laisser tels quels)'),
    ('^(?<h>.+) （(?<n>[\\d.]+) 项，一般不用改）$', '{h} ({n} items, usually left alone)', '{h} ({n} шт., обычно менять не нужно)', '{h}（{n} 件、通常は変更不要）', '{h} ({n} éléments, à laisser tels quels)'),
    ('^(?<h>.+)（(?<n>[\\d.]+) 项，一般不用改）$', '{h} ({n} items, usually left alone)', '{h} ({n} шт., обычно менять не нужно)', '{h}（{n} 件、通常は変更不要）', '{h} ({n} éléments, à laisser tels quels)'),
    ('^吃 (?<a>.+?) 等 (?<n>[\\d.]+) 种$', 'Eats {a} and others ({n} in total)', 'Ест {a} и других (всего {n})', '{a}など{n}種を捕食', "Se nourrit de {a} et d'autres ({n} au total)"),
    ('^吃 (?<a>.+)$', 'Eats {a}', 'Ест {a}', '{a}を捕食', 'Se nourrit de {a}'),
    ('^不吃 (?<a>.+)$', 'Does not eat {a}', 'Не ест {a}', '{a}は捕食しない', 'Ne se nourrit pas de {a}'),
    ('^（现在：(?<v>.+)）$', '(now {v})', '(сейчас {v})', '（現在：{v}）', '(actuellement {v})'),
    ('^收件人：\\s*(?<v>.+)$', 'Recipient: {v}', 'Получатель: {v}', '受取人：{v}', 'Destinataire : {v}'),
    ('^当前预设：(?<v>.+?)。预设覆盖前六项；欢乐时光与探鱼器回声独立。$',
     'Current preset: {v}. A preset covers the first six rules; happy hour and sonar echo are separate.',
     'Текущий пресет: {v}. Пресет задаёт первые шесть правил; счастливые часы и эхолот отдельно.',
     '現在のプリセット：{v}。プリセットは最初の 6 項目を上書きし、ハッピーアワーと魚探の反響は別枠です。',
     "Préréglage actuel : {v}. Un préréglage couvre les six premières règles ; le happy hour et l'écho du sonar sont indépendants."),
    ('^圆形，半径 (?<r>[\\d.]+) 米$', 'Circle, radius {r} m', 'Круг, радиус {r} м', '円形、半径 {r} m', 'Cercle, rayon {r} m'),
    ('^圆形，半径 (?<r>[\\d.]+) 米，圆心在 (?<c>.+)$', 'Circle, radius {r} m, centre at {c}', 'Круг, радиус {r} м, центр в {c}', '円形、半径 {r} m、中心 {c}', 'Cercle, rayon {r} m, centre à {c}'),
    ('^(?<a>[\\d.]+)×(?<b>[\\d.]+) 米$', '{a}×{b} m', '{a}×{b} м', '{a}×{b} m', '{a}×{b} m'),
    ('^(?<a>[\\d.]+)×(?<b>[\\d.]+) 米，游戏坐标 (?<c>.+) · 松开完成$', '{a}×{b} m, game coords {c} · release to finish', '{a}×{b} м, координаты игры {c} · отпустите для завершения', '{a}×{b} m、ゲーム座標 {c} · 離すと完了', '{a}×{b} m, coordonnées de jeu {c} · relâchez pour terminer'),
    ('^已划鱼群区域：(?<n>[\\d.]+) 个。$', 'Shoal zones drawn: {n}.', 'Областей косяков нарисовано: {n}.', '魚群エリアを {n} 件描画しました。', 'Zones de bancs tracées : {n}.'),
    ('^(?<span>.+?) g 以下$', 'under {span} g', 'до {span} г', '{span} g 未満', 'moins de {span} g'),
    ('^已切换到「(?<t>.+)」，最多 30 秒生效$', 'Switched to "{t}"; takes effect within 30 seconds', 'Переключено на «{t}», применится в течение 30 секунд', '「{t}」に切り替えました。反映まで最大 30 秒', 'Basculé vers « {t} » ; prise en compte sous 30 secondes'),
    ('^已切换到「(?<t>.+)」，约 30 秒内生效$', 'Switched to "{t}"; takes effect within about 30 seconds', 'Переключено на «{t}», применится примерно через 30 секунд', '「{t}」に切り替えました。約 30 秒で反映されます', 'Basculé vers « {t} » ; prise en compte sous 30 secondes environ'),
    ('^已保存「(?<s>.+)」，在线玩家立即收到刷新$', 'Saved "{s}"; online players refresh immediately', 'Сохранено «{s}», игроки в сети получат обновление сразу', '「{s}」を保存しました。オンラインのプレイヤーはすぐに更新されます', '« {s} » enregistré ; les joueurs en ligne sont actualisés immédiatement'),
    ('^已加入「(?<s>.+)」，记得保存$', 'Added "{s}" — remember to save', 'Добавлено «{s}» — не забудьте сохранить', '「{s}」を追加しました。保存を忘れずに', '« {s} » ajouté — pensez à enregistrer'),
    ('^封禁「(?<p>.+)」？$', 'Ban "{p}"?', 'Заблокировать «{p}»?', '「{p}」を BAN しますか？', 'Bannir « {p} » ?'),
    ('^恢复「(?<i>.+)」的整件覆盖？$', 'Restore the whole-item override for "{i}"?', 'Восстановить переопределение для «{i}» целиком?', '「{i}」のアイテム全体の上書きを戻しますか？', "Restaurer la surcharge de l'article entier « {i} » ?"),
    ('^找不到店铺：(?<id>.+)$', 'Shop not found: {id}', 'Магазин не найден: {id}', 'ショップが見つかりません：{id}', 'Boutique introuvable : {id}'),
    ('^(?<id>.+)（当前编辑，不在所选水.+$', '{id} (currently editing, not in the selected water list)', '{id} (редактируется сейчас, нет в выбранном водоёме)', '{id}（編集中、選択した水域の一覧にはありません）', "{id} (en cours d'édition, absent du plan d'eau sélectionné)"),
    ('^已确认保存：(?<a>.+?)；待重试：(?<b>.+?)。(?<e>.*)$', 'Saved: {a}; retrying: {b}. {e}', 'Сохранено: {a}; в очереди на повтор: {b}. {e}', '保存済み：{a}；再試行待ち：{b}。{e}', 'Enregistré : {a} ; nouvelle tentative en attente : {b}. {e}'),
    ('^预设读取失败，草稿未变：(?<e>.+)$', 'Could not read the preset; the draft is unchanged: {e}', 'Не удалось прочитать пресет, черновик не изменён: {e}', 'プリセットを読み込めませんでした。下書きは変更していません：{e}', 'Lecture du préréglage impossible ; le brouillon est inchangé : {e}'),
    ('^(?<n>[\\d.]+) 封$', '{n} mails', 'писем: {n}', 'メール {n} 通', '{n} courriers'),
    ('^请求失败（HTTP (?<code>[\\d.]+)）$', 'Request failed (HTTP {code})', 'Запрос не выполнен (HTTP {code})', 'リクエストに失敗しました（HTTP {code}）', 'Échec de la requête (HTTP {code})'),
]

HEADER = (
    "// 生成物：不要手改。源文件 locales/zh.json + locales/en.json + tools/gen_admin_i18n.py\n"
    "// 源文件即 locales/zh.json（zh 原文）与 locales/en.json（en 译文）；运行期缺 en 时回退 zh 原文。\n"
)


def js_str(s):
    out = []
    for ch in s:
        o = ord(ch)
        if ch == "\\":
            out.append("\\\\")
        elif ch == '"':
            out.append('\\"')
        else:
            out.append(ch)
    return "".join(out)


def js_pat(s):
    """正则源码：非 ASCII 一律 \\uXXXX，保证 .js 是纯 ASCII。"""
    return "".join("\\u%04x" % ord(ch) if ord(ch) > 126 else js_str(ch) for ch in s)


def render(zh, en, templates):
    buf = [HEADER, "export const ZH = {\n"]
    for k in sorted(zh):
        buf.append('  "%s": "%s",\n' % (js_pat(k), js_str(zh[k])))
    buf.append("};\nexport const EN = {\n")
    for k in sorted(en):
        buf.append('  "%s": "%s",\n' % (js_pat(k), js_str(en[k])))
    buf.append("};\nexport const TEMPLATES = [\n")
    for pat, tpl in templates:
        buf.append('  ["%s", "%s"],\n' % (js_pat(pat), js_str(tpl)))
    buf.append("];\n")
    return "".join(buf)


def load(repo):
    base = os.path.join(repo, "internal", "admin", "web", "app")
    with open(os.path.join(base, "locales", "zh.json"), encoding="utf-8") as f:
        zh = json.load(f)
    with open(os.path.join(base, "locales", "en.json"), encoding="utf-8") as f:
        en = json.load(f)
    return base, zh, en


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--repo", default=DEFAULT_REPO)
    ap.add_argument("--check", action="store_true")
    args = ap.parse_args()
    base, zh, en = load(args.repo)
    if set(zh) != set(en):
        missing = sorted(set(zh) ^ set(en))
        sys.stderr.write("键集不一致：%s\n" % ", ".join(missing[:10]))
        return 1
    for pat, _ in TEMPLATES:
        if not pat.endswith("$"):
            sys.stderr.write("模板必须以 $ 结尾（整句匹配）：%s\n" % pat)
            return 1
    text = render(zh, en, TEMPLATES)
    out = os.path.join(base, "locales.data.js")
    if args.check:
        with open(out, encoding="utf-8") as f:
            cur = f.read()
        if cur != text:
            sys.stderr.write("locales.data.js 与源不一致\n")
            return 1
        print("locales.data.js 与源一致（%d 条字典，%d 条模板）" % (len(zh), len(TEMPLATES)))
        return 0
    with open(out, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)
    print("wrote %s（%d 条字典，%d 条模板）" % (out, len(zh), len(TEMPLATES)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
