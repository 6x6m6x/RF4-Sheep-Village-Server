package panelui

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// 9500 控制面板的语言口径：?lang= > cookie lang > Accept-Language > 默认 zh。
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
		{"非法 query 落到 cookie", "/?lang=de", "en", "", "en", false},
		{"无 query 用 cookie", "/", "en", "", "en", false},
		{"cookie ru 生效", "/", "ru", "", "ru", false},
		{"非法 cookie 被忽略", "/", "de", "", "zh", false},
		{"cookie 与 Accept-Language 同时存在时 cookie 优先", "/", "zh", "en-US,en;q=0.9", "zh", false},
		{"Accept-Language 取 en", "/", "", "en-US,en;q=0.9,zh-CN;q=0.8", "en", false},
		{"Accept-Language 取 zh", "/", "", "zh-CN,zh;q=0.9,en;q=0.8", "zh", false},
		{"Accept-Language 取 ru", "/", "", "ru-RU,ru;q=0.9,en;q=0.8", "ru", false},
		{"Accept-Language 跳过不认识的再取 ru", "/", "", "uk-UA,ru;q=0.6", "ru", false},
		{"query fr 覆盖 cookie en", "/?lang=fr", "en", "", "fr", true},
		{"cookie fr 生效", "/", "fr", "", "fr", false},
		{"Accept-Language 取 fr", "/", "", "fr-FR,fr;q=0.9,en;q=0.8", "fr", false},
		{"无法识别时默认 zh", "/", "", "es-ES,de;q=0.8", "zh", false},
		{"什么都没带默认 zh", "/", "", "", "zh", false},
		{"带空段的 Accept-Language", "/", "", ",,en-GB;q=0.5", "en", false},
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
			lang, fromQuery := LangFromRequest(r)
			if lang != c.wantLang || fromQuery != c.wantFromQuery {
				t.Fatalf("lang=%q fromQuery=%v，期望 %q %v", lang, fromQuery, c.wantLang, c.wantFromQuery)
			}
		})
	}
}

// 一年 31536000 秒：cookie 参数与 8080 侧同值。
func TestCookieMaxAge(t *testing.T) {
	if CookieMaxAge != 31536000 {
		t.Fatalf("CookieMaxAge=%d，期望 31536000", CookieMaxAge)
	}
}

// 语言表是加语言的唯一真源：每门语言的页面壳字段必须齐全且自洽。
func TestLangTableComplete(t *testing.T) {
	want := []string{"zh", "en", "ru", "ja", "fr"}
	if len(langs) != len(want) {
		t.Fatalf("语言表有 %d 门，期望 %d：%+v", len(langs), len(want), langs)
	}
	for i, code := range want {
		s := langByCode(code)
		if s == nil {
			t.Fatalf("语言表缺少 %q", code)
		}
		if s.code != code || s.htmlLang == "" || s.title == "" || s.native == "" || s.aria == "" || len(s.accept) == 0 {
			t.Fatalf("语言 %q 的页面壳字段不全：%+v", code, *s)
		}
		// ja 写汉字，判据是「零简体字形」而不是「零 CJK」，见 panelui_test.go 的 simplifiedRE。
		if i > 0 && (code != "ja" && cjkRE.MatchString(s.title+s.aria+s.native) ||
			code == "ja" && simplifiedRE.MatchString(s.title+s.aria+s.native)) {
			t.Fatalf("语言 %q 的页面壳文字仍含未译文：title=%q aria=%q native=%q",
				code, s.title, s.aria, s.native)
		}
	}
}

var cjkRE = regexp.MustCompile(`[\x{3000}-\x{303f}\x{3400}-\x{4dbf}\x{4e00}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}]`)

// simplifiedRE 是「简体字形」的抽样集：日文也写汉字，用 cjkRE 判 ja 页会把合法日文判红；
// 但简体字（与日本新字体字形不同）出现在日文页就是漏翻或抄了 zh 原文。
// 这不是完整的简繁映射，只覆盖本仓库 UI 里真实会出现的字，宁漏不误伤。
var simplifiedRE = regexp.MustCompile(`[\x{9875}\x{8bbe}\x{5f00}\x{8fd9}\x{65f6}\x{540e}\x{53d1}\x{7ecf}\x{8bf4}\x{5bf9}\x{95ee}\x{9898}\x{8fd8}\x{95e8}\x{8f66}\x{957f}\x{89c1}\x{8fb9}\x{53d8}\x{5355}\x{663e}\x{7ebf}\x{7f51}\x{5173}\x{9009}\x{7f16}\x{8bfb}\x{5e93}\x{8ba4}\x{8bc1}\x{6743}\x{5f55}\x{5ba1}\x{7b7e}\x{56fe}\x{9c7c}\x{635e}\x{6302}\x{7f57}\x{8f6f}\x{952e}\x{76d8}\x{52a1}\x{5458}\x{5e94}\x{6001}\x{8bd5}\x{9a8c}\x{68c0}\x{4f20}\x{7f13}\x{51b2}\x{8282}\x{7eaa}\x{5f55}\x{8f93}]+`)

// 切换控件现在是「国旗 + 本语言名」的收起按钮 + 展开菜单，判据随之分成两半：
//
//	按钮块 = 用户此刻看到的这门语言，en / ru 页零 CJK、ja 页零简体字形；
//	菜单块 = 语言清单，按「各语言用自己的话写」的规矩出现 简体中文 / English /
//	         Русский / 日本語 / Français，所以菜单里有中文是设计，不是漏翻。
//
// 两件事分开断言，才不会为了过测试把菜单也压成一种语言。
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

func TestLangSwitchHTML(t *testing.T) {
	en := LangSwitchHTML("en")
	enBtn := buttonBlock(t, en)
	if cjkRE.MatchString(enBtn) {
		t.Fatalf("en 切换按钮仍含 CJK：%s", enBtn)
	}
	for _, want := range []string{`aria-label="Language"`, "English", `aria-checked="true" data-lang="en"`} {
		if !strings.Contains(en, want) {
			t.Fatalf("en 切换控件缺少 %q：%s", want, en)
		}
	}
	assertMenuHasAllLangs(t, en, "en")

	// 中文页的按钮写「简体中文」：与 ja「日本語」同一种自称写法；
	// aria-label 挂在 <nav> 上（整颗控件的名字），按钮自己只有语言名。
	zh := LangSwitchHTML("zh")
	zhBtn := buttonBlock(t, zh)
	if !strings.Contains(zh, `aria-label="语言 / Language"`) {
		t.Fatalf("zh 切换控件应保留中文页 aria-label：%s", zh)
	}
	if !strings.Contains(zhBtn, "简体中文") {
		t.Fatalf("zh 切换按钮应显示「简体中文」，实际：%s", zhBtn)
	}
	assertMenuHasAllLangs(t, zh, "zh")

	ru := LangSwitchHTML("ru")
	ruBtn := buttonBlock(t, ru)
	if cjkRE.MatchString(ruBtn) {
		t.Fatalf("ru 切换按钮仍含 CJK：%s", ruBtn)
	}
	for _, want := range []string{`aria-label="Язык"`, "Русский"} {
		if !strings.Contains(ru, want) {
			t.Fatalf("ru 切换控件缺少 %q：%s", want, ru)
		}
	}
	assertMenuHasAllLangs(t, ru, "ru")

	// ja 按钮写「日本語」：汉字合法，简体字形不合法。
	jaBtn := buttonBlock(t, LangSwitchHTML("ja"))
	if simplifiedRE.MatchString(jaBtn) {
		t.Fatalf("ja 切换按钮含简体字形：%s", jaBtn)
	}
	if !strings.Contains(jaBtn, "日本語") {
		t.Fatalf("ja 切换按钮应显示「日本語」：%s", jaBtn)
	}

	// 国旗是内联 SVG：Windows 的 Emoji 字体没有国旗字形，用 emoji 等于不显示。
	for _, lang := range []string{"zh", "en", "ru", "ja", "fr"} {
		html := LangSwitchHTML(lang)
		if !strings.Contains(html, `class="ls-flag"`) || !strings.Contains(html, "<svg") {
			t.Fatalf("%s 切换控件缺少内联国旗：%s", lang, html)
		}
		if strings.Contains(html, "🇨🇳") || strings.Contains(html, "🇬🇧") {
			t.Fatalf("%s 切换控件用了国旗 emoji（Windows 无字形）：%s", lang, html)
		}
	}
}

// 行为脚本只补原生 <details> 做不到的两件事（点外面收起、Esc 收起），
// 且自带 <script> 标签，注入到没有控件的页面也不能抛错。
//
// 明确断言「脚本不碰定位」：菜单位置由 CSS 决定。脚本按按钮矩形写 fixed 坐标时，
// 脚本没跑或算错都会把菜单丢到视口外，这条断言防止有人把它加回来。
func TestLangSwitchScript(t *testing.T) {
	s := langSwitchScript()
	for _, want := range []string{
		"#lang-switch details.ls", "Escape", "aria-checked", "addEventListener",
		"restoreFocus", "close(true)", "querySelector('summary')",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("行为脚本缺少 %q：%s", want, s)
		}
	}
	if strings.Contains(s, "getBoundingClientRect") || strings.Contains(s, ".style.top") || strings.Contains(s, ".style.right") {
		t.Fatalf("行为脚本不该再给菜单算坐标（定位交给 CSS）：%s", s)
	}
	if !strings.HasPrefix(s, "<script>") || !strings.HasSuffix(s, "</script>") {
		t.Fatalf("行为脚本必须自带 <script> 标签：%s", s)
	}
}

func TestIsLang(t *testing.T) {
	for _, v := range []string{"zh", "en", "ru", "ja", "fr"} {
		if !IsLang(v) {
			t.Fatalf("IsLang(%q) 应为 true", v)
		}
	}
	for _, v := range []string{"", "ZH", "en-US", "ru-RU", "de", "es"} {
		if IsLang(v) {
			t.Fatalf("IsLang(%q) 应为 false", v)
		}
	}
}

const panelFixture = "<!doctype html>\n" +
	"<html lang=\"zh-CN\">\n" +
	"<head>\n" +
	"<meta charset=\"utf-8\">\n" +
	"<title>RF4 本地服务器</title>\n" +
	"<script>window.RF4_LANG=\"zh\";</script>\n" +
	"</head>\n" +
	"<body>\n" +
	"<nav id=\"lang-switch\" class=\"lang-switch\"></nav>\n" +
	"<p>游戏逻辑</p>\n" +
	"</body>\n" +
	"</html>\n"

// extractAttrs 取 title 文本与 title/placeholder/aria-label/alt 属性值：这些是「用户看得见的字」。
func extractAttrs(t *testing.T, s string) []string {
	t.Helper()
	out := []string{}
	if m := regexp.MustCompile(`(?s)<title>(.*?)</title>`).FindStringSubmatch(s); m != nil {
		out = append(out, m[1])
	}
	attr := regexp.MustCompile(`(?:title|placeholder|aria-label|alt)="([^"]*)"`)
	for _, m := range attr.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	// 切换控件只取收起按钮那一段可见文字：展开后的菜单是语言清单，
	// 按「各语言用自己的话写」的规矩本来就会列出 简体中文 / English / …，
	// 把它算进「用户可见文字」会把一份合法的多语清单当成漏翻判红。
	if i := strings.Index(s, `<nav id="lang-switch"`); i >= 0 {
		block := s[i:]
		if j := strings.Index(block, "</nav>"); j >= 0 {
			block = block[:j]
			if k := strings.Index(block, "<summary"); k >= 0 {
				block = block[k:]
				if m := strings.Index(block, "</summary>"); m >= 0 {
					block = block[:m]
				}
			}
			block = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(block, " ")
			out = append(out, block)
		}
	}
	return out
}

// en 页面壳：title / aria-label / 切换控件文字零 CJK，window.RF4_LANG 与 <html lang> 切到 en。
func TestRenderPanelEnglish(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "en"))
	for _, want := range []string{
		`<html lang="en">`,
		`<title>RF4 Local Server</title>`,
		`window.RF4_LANG="en";`,
		`aria-label="Language"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("en 页面壳缺少 %q：%s", want, got)
		}
	}
	// 收起按钮上不能出现中文：菜单里的「简体中文」是语言清单，不是当前语言。
	if btn := buttonBlock(t, got[strings.Index(got, `<nav id="lang-switch"`):]); cjkRE.MatchString(btn) {
		t.Fatalf("en 页面壳的切换按钮仍含中文：%s", btn)
	}
	for _, v := range extractAttrs(t, got) {
		if cjkRE.MatchString(v) {
			t.Fatalf("en 页面壳用户可见文字仍含 CJK：%q（整页 %s）", v, got)
		}
	}
}

// ru 页面壳：第 3 门语言同样零 CJK，且 <html lang> / title / RF4_LANG 都切到 ru。
func TestRenderPanelRussian(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "ru"))
	for _, want := range []string{
		`<html lang="ru">`,
		`<title>RF4 · Локальный сервер</title>`,
		`window.RF4_LANG="ru";`,
		`aria-label="Язык"`,
		`aria-checked="true" data-lang="ru"`, `>Русский</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ru 页面壳缺少 %q：%s", want, got)
		}
	}
	for _, v := range extractAttrs(t, got) {
		if cjkRE.MatchString(v) {
			t.Fatalf("ru 页面壳用户可见文字仍含 CJK：%q（整页 %s）", v, got)
		}
	}
}

// ja 页面壳：日文用汉字，判据是「零简体字形」而不是「零 CJK」；
// <html lang> / title / RF4_LANG / 切换控件四处都要切到日文。
func TestRenderPanelJapanese(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "ja"))
	for _, want := range []string{
		`<html lang="ja">`,
		`<title>RF4 ローカルサーバー</title>`,
		`window.RF4_LANG="ja";`,
		`aria-label="言語"`,
		`aria-checked="true" data-lang="ja"`, `>日本語</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ja 页面壳缺少 %q：%s", want, got)
		}
	}
	for _, v := range extractAttrs(t, got) {
		if simplifiedRE.MatchString(v) {
			t.Fatalf("ja 页面壳用户可见文字仍含简体字形：%q（整页 %s）", v, got)
		}
	}
}

// fr 页面壳：法文写拉丁字母加变音符号，判据与 en/ru 相同——「零 CJK」。
func TestRenderPanelFrench(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "fr"))
	for _, want := range []string{
		`<html lang="fr">`,
		`<title>RF4 Serveur local</title>`,
		`window.RF4_LANG="fr";`,
		`aria-label="Langue"`,
		`aria-checked="true" data-lang="fr"`, `>Français</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("fr 页面壳缺少 %q：%s", want, got)
		}
	}
	for _, v := range extractAttrs(t, got) {
		if cjkRE.MatchString(v) {
			t.Fatalf("fr 页面壳用户可见文字仍含 CJK：%q（整页 %s）", v, got)
		}
	}
}

// zh 页面壳：空壳原样换成控件，页面其余部分逐字不动。
// 这里不再比对整份 HTML：控件里带了国旗 SVG，逐字比对等于把五面旗的路径抄进测试，
// 改一次图形就要改一次测试。改为断言「控件被替换掉了、壳里其余标记没动」。
func TestRenderPanelChineseUnchanged(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "zh"))
	if strings.Contains(got, `<nav id="lang-switch" class="lang-switch"></nav>`) {
		t.Fatalf("空的语言控件没有被替换：%s", got)
	}
	nav := got[strings.Index(got, `<nav id="lang-switch"`):]
	nav = nav[:strings.Index(nav, "</nav>")+len("</nav>")]
	for _, want := range []string{
		`aria-label="语言 / Language"`,
		"简体中文",
		`aria-checked="true" data-lang="zh"`,
	} {
		if !strings.Contains(nav, want) {
			t.Fatalf("zh 控件缺少 %q：%s", want, nav)
		}
	}
	// 壳里其它标记不动：title、window.RF4_LANG、正文段落。
	for _, want := range []string{
		`<title>RF4 本地服务器</title>`,
		`window.RF4_LANG="zh";`,
		"<p>游戏逻辑</p>",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("zh 页面壳丢了 %q：%s", want, got)
		}
	}
}

// 未注册语言码按默认语言渲染，不把非法值写进 window.RF4_LANG。
func TestRenderPanelUnknownLangFallsBack(t *testing.T) {
	got := string(RenderPanel([]byte(panelFixture), "de"))
	if !strings.Contains(got, `window.RF4_LANG="zh";`) {
		t.Fatalf("未知语言应回落到 zh：%s", got)
	}
	if strings.Contains(got, `window.RF4_LANG="de";`) {
		t.Fatal("未知语言码不应写进 window.RF4_LANG")
	}
}

// 找不到标记时原样返回，不 panic、不猜。
func TestRenderPanelMissingMarkersIsNoop(t *testing.T) {
	raw := []byte("<html><body>裸页面</body></html>")
	if got := string(RenderPanel(raw, "en")); got != string(raw) {
		t.Fatalf("缺标记时应原样返回，got %q", got)
	}
}
