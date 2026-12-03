package admin

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var cjkRE = regexp.MustCompile(`[\x{3000}-\x{303f}\x{3400}-\x{4dbf}\x{4e00}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}]`)

// simplifiedRE 是「简体字形」的抽样集：日文也写汉字，用 cjkRE 判 ja 页会把合法日文判红；
// 但简体字（与日本新字体字形不同）出现在日文页就是漏翻或抄了 zh 原文。
// 这不是完整的简繁映射，只覆盖本仓库 UI 里真实会出现的字，宁漏不误伤（假阳性会挡住合法译文）。
var simplifiedRE = regexp.MustCompile(`[\x{9875}\x{8bbe}\x{5f00}\x{8fd9}\x{65f6}\x{540e}\x{53d1}\x{7ecf}\x{8bf4}\x{5bf9}\x{95ee}\x{9898}\x{8fd8}\x{95e8}\x{8f66}\x{957f}\x{89c1}\x{8fb9}\x{53d8}\x{5355}\x{663e}\x{7ebf}\x{7f51}\x{5173}\x{9009}\x{7f16}\x{8bfb}\x{5e93}\x{8ba4}\x{8bc1}\x{6743}\x{5f55}\x{5ba1}\x{7b7e}\x{56fe}\x{9c7c}\x{635e}\x{6302}\x{7f57}\x{8f6f}\x{952e}\x{76d8}\x{52a1}\x{5458}\x{5e94}\x{6001}\x{8bd5}\x{9a8c}\x{68c0}\x{4f20}\x{7f13}\x{51b2}\x{8282}\x{7eaa}\x{5f55}\x{8f93}]+`)

// 语言口径：?lang= > cookie lang > Accept-Language > 默认 zh。
func TestLangFromRequestPrecedence(t *testing.T) {
	cases := []struct {
		name          string
		target        string
		cookie        string
		accept        string
		wantLang      string
		wantFromQuery bool
	}{
		{"query en 覆盖 cookie zh", "/?lang=en", "zh", "", "en", true},
		{"query zh 覆盖 cookie en", "/?lang=zh", "en", "", "zh", true},
		{"query ru 覆盖 cookie en", "/?lang=ru", "en", "", "ru", true},
		{"query ru 覆盖 cookie zh", "/?lang=ru", "zh", "", "ru", true},
		{"非法 query 落到 cookie", "/?lang=de", "en", "", "en", false},
		{"无 query 用 cookie", "/", "en", "", "en", false},
		{"cookie ru 生效", "/", "ru", "", "ru", false},
		{"非法 cookie 被忽略", "/", "de", "", "zh", false},
		{"Accept-Language 取 en", "/", "", "en-US,en;q=0.9,zh-CN;q=0.8", "en", false},
		{"Accept-Language 取 zh", "/", "", "zh-CN,zh;q=0.9,en;q=0.8", "zh", false},
		{"Accept-Language 取 ru", "/", "", "ru-RU,ru;q=0.9,en;q=0.8", "ru", false},
		{"Accept-Language 跳过不认识的再取 ru", "/", "", "es-ES,de;q=0.9,ru;q=0.5", "ru", false},
		{"query ja 覆盖 cookie en", "/?lang=ja", "en", "", "ja", true},
		{"cookie ja 生效", "/", "ja", "", "ja", false},
		{"Accept-Language 取 ja", "/", "", "ja-JP,ja;q=0.9,en;q=0.8", "ja", false},
		{"query fr 覆盖 cookie en", "/?lang=fr", "en", "", "fr", true},
		{"cookie fr 生效", "/", "fr", "", "fr", false},
		{"Accept-Language 取 fr", "/", "", "fr-FR,fr;q=0.9,en;q=0.8", "fr", false},
		{"Accept-Language 顺序优先于权重", "/", "", "en-US;q=0.4,ru;q=0.9", "en", false},
		{"无法识别时默认 zh", "/", "", "es-ES,de;q=0.8", "zh", false},
		{"什么都没带默认 zh", "/", "", "", "zh", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, c.target, nil)
			if c.cookie != "" {
				r.AddCookie(&http.Cookie{Name: "lang", Value: c.cookie})
			}
			if c.accept != "" {
				r.Header.Set("Accept-Language", c.accept)
			}
			lang, fromQuery := langFromRequest(r)
			if lang != c.wantLang || fromQuery != c.wantFromQuery {
				t.Fatalf("lang=%q fromQuery=%v，期望 %q %v", lang, fromQuery, c.wantLang, c.wantFromQuery)
			}
		})
	}
}

// 语言表是「加一门语言只加一行」的唯一真源：码集合必须与前端 i18n.js 的 LANGS 一致。
// 前端那份在 internal/admin/i18n_langs_test.cjs 里比对，这里锁 Go 侧自己的契约。
func TestLangSpecsCoverSupportedLanguages(t *testing.T) {
	want := []string{"zh", "en", "ru", "ja", "fr"}
	got := langCodes()
	if len(got) != len(want) {
		t.Fatalf("语言表 %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("语言表 %v，期望 %v", got, want)
		}
	}
	for _, code := range got {
		s := langByCode(code)
		if s == nil {
			t.Fatalf("langByCode(%q) 为空", code)
		}
		if s.htmlLang == "" || s.title == "" || s.native == "" || s.aria == "" || len(s.accept) == 0 {
			t.Fatalf("语言 %q 的页面壳字段不全：%+v", code, *s)
		}
		// 非中文语言的 title / aria / 本语言字样都不允许出现简体中文。
		// ja 用的是汉字，但不能是简体字形（口径见 simplifiedRE 的注释）。
		if code != "zh" && (code != "ja" && cjkRE.MatchString(s.title+s.aria+s.native) ||
			code == "ja" && simplifiedRE.MatchString(s.title+s.aria+s.native)) {
			t.Fatalf("语言 %q 的页面壳文字仍含 CJK：title=%q aria=%q native=%q",
				code, s.title, s.aria, s.native)
		}
	}
}

func readIndexHTML(t *testing.T) []byte {
	t.Helper()
	raw, err := fs.ReadFile(WebFS(), "index.html")
	if err != nil {
		t.Fatalf("读内嵌 index.html 失败：%v", err)
	}
	return raw
}

func navBlock(t *testing.T, page string) string {
	t.Helper()
	start := strings.Index(page, `<nav id="lang-switch"`)
	if start < 0 {
		t.Fatal("页面壳里没有 lang-switch 控件")
	}
	end := strings.Index(page[start:], "</nav>")
	if end < 0 {
		t.Fatal("lang-switch 控件没有闭合")
	}
	return page[start : start+end+len("</nav>")]
}

// 切换控件现在是「国旗 + 本语言名」的收起按钮 + 展开菜单：
// 按钮块才是「用户此刻看到的这门语言」，非 zh 页在这里必须零 CJK；
// 菜单块是语言清单，按「各语言用自己的话写」的规矩列 简体中文 / English / …，
// 里面有中文是设计，不是漏翻。分开断言，才不会为了过测试把菜单压成一种语言。
func buttonBlock(t *testing.T, nav string) string {
	t.Helper()
	start := strings.Index(nav, "<summary")
	if start < 0 {
		t.Fatalf("切换控件里没有收起按钮（summary）：%s", nav)
	}
	end := strings.Index(nav[start:], "</summary>")
	if end < 0 {
		t.Fatalf("切换控件按钮没有闭合：%s", nav)
	}
	return nav[start : start+end+len("</summary>")]
}

// 菜单必须同时给出全部语言入口，且当前语言被标成选中。
func assertMenuHasAllLangs(t *testing.T, nav, cur string) {
	t.Helper()
	for _, spec := range []struct{ code, native string }{
		{"zh", "简体中文"},
		{"en", "English"},
		{"ru", "Русский"},
		{"ja", "日本語"},
		{"fr", "Français"},
	} {
		code := spec.code
		if !strings.Contains(nav, `href="?lang=`+code+`"`) {
			t.Fatalf("切换菜单缺少 %s 入口：%s", code, nav)
		}
		if !strings.Contains(nav, `>`+spec.native+`</span>`) {
			t.Fatalf("切换菜单缺少 %s 自称 %q：%s", code, spec.native, nav)
		}
	}
	if !strings.Contains(nav, `aria-checked="true" data-lang="`+cur+`"`) {
		t.Fatalf("切换菜单没有把 %s 标为当前语言：%s", cur, nav)
	}
}

// 页面壳按语言改写：<html lang>、<title>、window.__LANG__、切换控件。
func TestRenderIndexShellByLang(t *testing.T) {
	raw := readIndexHTML(t)

	zh := string(renderIndex(raw, "zh"))
	if !strings.Contains(zh, `<html lang="zh-CN">`) {
		t.Fatal("zh 页面壳应保留 <html lang=\"zh-CN\">")
	}
	if !strings.Contains(zh, `<title>RF4 管理后台</title>`) {
		t.Fatal("zh 页面壳的 title 不应被改写")
	}
	if !strings.Contains(zh, `window.__LANG__="zh";`) {
		t.Fatal("zh 页面壳缺少 window.__LANG__=\"zh\"")
	}
	zhNav := navBlock(t, zh)
	if !strings.Contains(buttonBlock(t, zhNav), "简体中文") {
		t.Fatalf("zh 切换按钮应显示「简体中文」，实际：%s", zhNav)
	}
	assertMenuHasAllLangs(t, zhNav, "zh")
	// zh 页的 aria-label 与修复前一致（中文页不出现英文译名以外的改动）。
	if !strings.Contains(zhNav, `aria-label="语言 / Language"`) {
		t.Fatalf("zh 切换控件的 aria-label 应与修复前一致，实际：%s", zhNav)
	}

	en := string(renderIndex(raw, "en"))
	if !strings.Contains(en, `<html lang="en">`) {
		t.Fatal("en 页面壳应把 <html lang> 改成 en")
	}
	if !strings.Contains(en, `<title>RF4 Admin Console</title>`) {
		t.Fatal("en 页面壳应把 title 换成英文")
	}
	if !strings.Contains(en, `window.__LANG__="en";`) {
		t.Fatal("en 页面壳缺少 window.__LANG__=\"en\"")
	}
	nav := navBlock(t, en)
	if !strings.Contains(nav, `aria-checked="true" data-lang="en"`) {
		t.Fatalf("en 切换菜单应把 English 标为当前语言，实际：%s", nav)
	}
	// 按钮是用户此刻看到的这门语言：不允许中文。
	btn := buttonBlock(t, nav)
	if !strings.Contains(nav, `aria-label="Language"`) {
		t.Fatalf("en 切换控件的 aria-label 应为英文，实际：%s", nav)
	}
	if cjkRE.MatchString(btn) {
		t.Fatalf("en 切换按钮仍含 CJK，实际：%s", btn)
	}
	assertMenuHasAllLangs(t, nav, "en")
	if cjkRE.MatchString(strings.SplitN(strings.SplitN(en, "<title>", 2)[1], "</title>", 2)[0]) {
		t.Fatalf("en 页面壳 title 仍含 CJK")
	}
	// window.__LANG__ 必须早于 main.js 执行。
	iLang := strings.Index(en, `window.__LANG__="en";`)
	iMain := strings.Index(en, `src="app/main.js"`)
	if iLang < 0 || iMain < 0 || iLang > iMain {
		t.Fatal("window.__LANG__ 未注入到 main.js 之前")
	}
}

// ru 页面壳：语言表里第 3 门语言的每一处可见差异都要生效，且整页壳零 CJK。
func TestRenderIndexRussianShell(t *testing.T) {
	raw := readIndexHTML(t)
	ru := string(renderIndex(raw, "ru"))

	for _, want := range []string{
		`<html lang="ru">`,
		`<title>RF4 · Панель управления</title>`,
		`window.__LANG__="ru";`,
	} {
		if !strings.Contains(ru, want) {
			t.Fatalf("ru 页面壳缺少 %q", want)
		}
	}
	nav := navBlock(t, ru)
	if !strings.Contains(buttonBlock(t, nav), "Русский") {
		t.Fatalf("ru 切换按钮应显示「Русский」，实际：%s", nav)
	}
	assertMenuHasAllLangs(t, nav, "ru")
	if !strings.Contains(nav, `href="?lang=ru"`) {
		t.Fatalf("ru 切换控件缺少指向 ?lang=ru 的链接，实际：%s", nav)
	}
	// 多语切换控件必须同时提供全部入口，不能只留前几种。
	for _, code := range []string{"zh", "en", "ru", "ja", "fr"} {
		if !strings.Contains(nav, `href="?lang=`+code+`"`) {
			t.Fatalf("切换控件缺少 %s 入口，实际：%s", code, nav)
		}
	}
	if cjkRE.MatchString(buttonBlock(t, nav)) {
		t.Fatalf("ru 切换按钮仍含 CJK，实际：%s", nav)
	}
	title := strings.SplitN(strings.SplitN(ru, "<title>", 2)[1], "</title>", 2)[0]
	if cjkRE.MatchString(title) {
		t.Fatalf("ru 页面壳 title 仍含 CJK：%q", title)
	}
}

// ja 页面壳：第 4 门语言。日文用汉字，所以判据不是「零 CJK」而是「零简体字形」，
// 否则合法日文（管理コンソール）会被误判，而抄错的简体原文反倒能过。
func TestRenderIndexJapaneseShell(t *testing.T) {
	raw := readIndexHTML(t)
	ja := string(renderIndex(raw, "ja"))

	for _, want := range []string{
		`<html lang="ja">`,
		`<title>RF4 管理コンソール</title>`,
		`window.__LANG__="ja";`,
	} {
		if !strings.Contains(ja, want) {
			t.Fatalf("ja 页面壳缺少 %q", want)
		}
	}
	nav := navBlock(t, ja)
	if !strings.Contains(buttonBlock(t, nav), "日本語") {
		t.Fatalf("ja 切换按钮应显示「日本語」，实际：%s", nav)
	}
	assertMenuHasAllLangs(t, nav, "ja")
	if !strings.Contains(nav, `href="?lang=ja"`) {
		t.Fatalf("ja 切换控件缺少指向 ?lang=ja 的链接，实际：%s", nav)
	}
	// 四语切换控件必须同时提供四个入口，不能只留三种。
	for _, code := range []string{"zh", "en", "ru", "ja", "fr"} {
		if !strings.Contains(nav, `href="?lang=`+code+`"`) {
			t.Fatalf("切换控件缺少 %s 入口，实际：%s", code, nav)
		}
	}
	if simplifiedRE.MatchString(buttonBlock(t, nav)) {
		t.Fatalf("ja 切换按钮仍含简体字形，实际：%s", nav)
	}
	title := strings.SplitN(strings.SplitN(ja, "<title>", 2)[1], "</title>", 2)[0]
	if simplifiedRE.MatchString(title) {
		t.Fatalf("ja 页面壳 title 仍含简体字形：%q", title)
	}
}

// fr 页面壳：第 5 门语言。法文写拉丁字母加变音符号（é è ç à），
// 判据与 en/ru 相同——「零 CJK」；变音符号不在 CJK 区间，用 cjkRE 判 fr 不会误伤。
func TestRenderIndexFrenchShell(t *testing.T) {
	raw := readIndexHTML(t)
	fr := string(renderIndex(raw, "fr"))

	for _, want := range []string{
		`<html lang="fr">`,
		`<title>RF4 Console d'administration</title>`,
		`window.__LANG__="fr";`,
	} {
		if !strings.Contains(fr, want) {
			t.Fatalf("fr 页面壳缺少 %q", want)
		}
	}
	nav := navBlock(t, fr)
	if !strings.Contains(buttonBlock(t, nav), "Français") {
		t.Fatalf("fr 切换按钮应显示「Français」，实际：%s", nav)
	}
	assertMenuHasAllLangs(t, nav, "fr")
	if !strings.Contains(nav, `href="?lang=fr"`) {
		t.Fatalf("fr 切换控件缺少指向 ?lang=fr 的链接，实际：%s", nav)
	}
	// 五语切换控件必须同时提供五个入口，不能只留四种。
	for _, code := range []string{"zh", "en", "ru", "ja", "fr"} {
		if !strings.Contains(nav, `href="?lang=`+code+`"`) {
			t.Fatalf("切换控件缺少 %s 入口，实际：%s", code, nav)
		}
	}
	if !strings.Contains(nav, `aria-label="Langue"`) {
		t.Fatalf("fr 切换控件的 aria-label 应为法文，实际：%s", nav)
	}
	if cjkRE.MatchString(buttonBlock(t, nav)) {
		t.Fatalf("fr 切换按钮仍含 CJK，实际：%s", nav)
	}
	title := strings.SplitN(strings.SplitN(fr, "<title>", 2)[1], "</title>", 2)[0]
	if cjkRE.MatchString(title) {
		t.Fatalf("fr 页面壳 title 仍含 CJK：%q", title)
	}
}

// 未注册的语言码按默认语言处理，不让它漏进 cookie 或 window.__LANG__。
func TestRenderIndexUnknownLangFallsBack(t *testing.T) {
	raw := readIndexHTML(t)
	got := string(renderIndex(raw, "de"))
	if !strings.Contains(got, `window.__LANG__="zh";`) {
		t.Fatalf("未知语言应回落到 zh，实际页面壳没有 window.__LANG__=\"zh\"")
	}
	if strings.Contains(got, `window.__LANG__="de";`) {
		t.Fatal("未知语言码不应写进 window.__LANG__")
	}
}

// 找标记不到时原样返回，不改写、不 panic。
func TestRenderIndexWithoutMarkersReturnsRaw(t *testing.T) {
	raw := []byte("<p>no markers here</p>")
	if got := string(renderIndex(raw, "en")); got != string(raw) {
		t.Fatalf("无标记页面被改写：%q", got)
	}
}

// ?lang= 访问时回写 cookie，且页面壳与响应头随之切换。
func TestHandleIndexPageSetsCookieFromQuery(t *testing.T) {
	s := &Server{webFS: WebFS()}

	rec := httptest.NewRecorder()
	s.handleIndexPage(rec, httptest.NewRequest(http.MethodGet, "/?lang=en", nil))
	res := rec.Result()
	var langCookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "lang" {
			langCookie = c
		}
	}
	if langCookie == nil {
		t.Fatal("?lang=en 未回写 cookie")
	}
	if langCookie.Value != "en" || langCookie.Path != "/" || langCookie.MaxAge != langCookieMaxAge || langCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie 参数不对：value=%q path=%q maxAge=%d sameSite=%d",
			langCookie.Value, langCookie.Path, langCookie.MaxAge, langCookie.SameSite)
	}
	if body := rec.Body.String(); !strings.Contains(body, `window.__LANG__="en";`) {
		t.Fatal("?lang=en 的响应体不是英文页面壳")
	}
	if vary := res.Header.Get("Vary"); !strings.Contains(vary, "Accept-Language") {
		t.Fatalf("Vary 头未覆盖 Accept-Language：%q", vary)
	}

	// ru 同样要回写 cookie 并切换页面壳。
	recRu := httptest.NewRecorder()
	s.handleIndexPage(recRu, httptest.NewRequest(http.MethodGet, "/?lang=ru", nil))
	var ruCookie *http.Cookie
	for _, c := range recRu.Result().Cookies() {
		if c.Name == "lang" {
			ruCookie = c
		}
	}
	if ruCookie == nil || ruCookie.Value != "ru" {
		t.Fatalf("?lang=ru 未回写 cookie：%+v", ruCookie)
	}
	if body := recRu.Body.String(); !strings.Contains(body, `window.__LANG__="ru";`) {
		t.Fatal("?lang=ru 的响应体不是俄文页面壳")
	}

	// 不带 ?lang= 时不应反复下发 cookie。
	rec2 := httptest.NewRecorder()
	s.handleIndexPage(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, c := range rec2.Result().Cookies() {
		if c.Name == "lang" {
			t.Fatal("不带 ?lang= 的请求不应回写 cookie")
		}
	}
	if body := rec2.Body.String(); !strings.Contains(body, `window.__LANG__="zh";`) {
		t.Fatal("默认请求的页面壳应为 zh")
	}
}

// lang-switch 注入成 <body> 的第一个子元素，而主题把 body 定义成两列网格
// （.rail + .main）。控件本身没有脱离网格流的声明时会占掉第一列，整页右移一格：
// 侧栏还在原位、主内容被挤出视口、控件自己变成左上角一行裸文字。
// 这条断言锁住「主题里有 .lang-switch 且它 position:fixed」，改注入点或删样式先红。
// 语言越多控件越宽，越容易把网格挤坏，所以这条断言随语言数一起变得更重要。

// 控件是「一颗按钮 + 展开菜单」而不是平铺链接：顶栏右侧只剩 ~200px，
// 摊平会把同行按钮挤走，还要反过来加大顶栏内边距腾地方。
// 这条断言锁住结构，避免有人图省事又把它摊回一行。
func TestLangSwitchIsCollapsedMenu(t *testing.T) {
	nav := navBlock(t, string(renderIndex(readIndexHTML(t), "zh")))
	if !strings.Contains(nav, "<details") || !strings.Contains(nav, "<summary") {
		t.Fatalf("切换控件应是可展开的按钮，实际：%s", nav)
	}
	want := len(langCodes())
	if n := strings.Count(nav, `class="ls-item"`); n != want {
		t.Fatalf("菜单里应有 %d 个语言入口，实际 %d：%s", want, n, nav)
	}
	// 国旗必须是内联 SVG：Windows 的 Emoji 字体没有国旗字形，emoji 等于不显示。
	if strings.Contains(nav, "🇨🇳") || strings.Contains(nav, "🇬🇧") {
		t.Fatalf("不要用国旗 emoji：Windows 上没有字形")
	}
	if n := strings.Count(nav, `class="ls-flag"`); n != want+1 {
		t.Fatalf("按钮加菜单共应有 %d 面国旗，实际 %d", want+1, n)
	}
}

// 行为脚本只注入一次，且必须出现在控件之前：先有 DOM 再有脚本，
// 顺序反了脚本跑起来也找不到控件，展开时不会定位。
func TestLangSwitchScriptInjectedOnce(t *testing.T) {
	page := string(renderIndex(readIndexHTML(t), "en"))
	marker := "<script>(function(){var d=document;function box()"
	if n := strings.Count(page, marker); n != 1 {
		t.Fatalf("行为脚本应只注入一次，实际 %d 次", n)
	}
	iScript := strings.Index(page, marker)
	iNav := strings.Index(page, `<nav id="lang-switch"`)
	if iScript < 0 || iNav < 0 || iScript > iNav {
		t.Fatal("行为脚本必须出现在控件之前")
	}
	for _, want := range []string{"restoreFocus", "close(true)", "querySelector('summary')"} {
		if !strings.Contains(page, want) {
			t.Fatalf("行为脚本缺少 Esc 焦点回退逻辑 %q", want)
		}
	}
}
func TestLangSwitchDoesNotTakeGridColumn(t *testing.T) {
	raw, err := fs.ReadFile(WebFS(), "app/theme-aerial.css")
	if err != nil {
		t.Fatalf("读内嵌 theme-aerial.css 失败：%v", err)
	}
	css := string(raw)
	idx := strings.Index(css, ".lang-switch{")
	if idx < 0 {
		t.Fatal("theme-aerial.css 缺少 .lang-switch 规则：控件会占掉 body 网格第一列")
	}
	end := strings.Index(css[idx:], "}")
	if end < 0 {
		t.Fatal(".lang-switch 规则未闭合")
	}
	rule := css[idx : idx+end]
	if !strings.Contains(rule, "position:fixed") {
		t.Fatalf(".lang-switch 必须脱离网格流（position:fixed），实际：%s", rule)
	}
}
