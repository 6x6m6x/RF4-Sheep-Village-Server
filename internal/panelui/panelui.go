package panelui

import (
	"net/http"
	"strings"
)

// 语言口径（9500 控制面板的 i18n）：?lang= 参数 > cookie lang > Accept-Language > 默认 zh。
// 与 8080 管理后台（internal/admin/lang_page.go）同一口径、同一个 cookie 名与参数，
// 所以同一台机器上两个端口的语言偏好是共用的（cookie Path=/，同源）。
//
// 这里只改「页面壳」：<html lang>、<title>、window.RF4_LANG、顶栏语言切换控件。
// 文案本身在 panel.html 的内嵌字典（生成物，源文件 tools/panel_ru.py / tools/panel_en.py）。
//
// 为什么单独成包：cmd/launcher 整包 import golang.org/x/sys/windows，Linux 上编译不了，
// 于是包内的语言判定与页面壳渲染没有可跑的测试。这里不依赖 windows、不碰启动器其它逻辑，
// 只把「语言判定 + 页面壳渲染」抽出来，调用方（cmd/launcher/panel_lang.go）保留同名薄封装。
//
// 语言是一张表而不是 if/else：加一门语言只改 langs + 面板字典，
// 判定、协商、控件、页面壳四处同时生效。

// CookieMaxAge 是一年，与简报标准 7 的口径一致。
const CookieMaxAge = 31536000

// DefaultLang 是无法识别任何偏好时的兜底。
const DefaultLang = "zh"

// langSpec 是一门受支持语言在「页面壳」上的全部可见差异。
type langSpec struct {
	code     string   // 写进 cookie 与 window.RF4_LANG 的值
	htmlLang string   // <html lang="…">
	title    string   // <title>
	native   string   // 切换控件里代表「本语言」的字样
	menu     string   // 下拉菜单里的语言名（语言自称，见下）
	flag     string   // 国旗 SVG 的内联内容（24×18 视口）
	aria     string   // 切换控件 aria-label
	accept   []string // Accept-Language 主语言标签
}

// menu 的口径是**语言自称**，取 CLDR / UI 惯例写法：English、Русский、日本語、Français，
// 中文写「简体中文」而不是「中文」，因为对照的是 ja「日本語」这种自称写法。
// 四个非中文名都不含 CJK，所以这些字样同时充当「非中文页零中文」的证据：
// 看上去只是 UX，实际也是那组断言的载体，改之前先想清楚。
//
// 国旗是内联 SVG 而不是 emoji：Windows 的 Segoe UI Emoji 没有国旗字形，
// 🇨🇳🇬🇧 会渲染成字母对（CN / GB），在目标平台上等于没有。
// 统一 24×18（4:3）；圆角与描边交给 CSS，跟着皮肤走。
const (
	flagCN = "<rect width='24' height='18' fill='#de2910'/><path fill='#ffde00' d='M4.5 2 5.6 5.3 9.1 5.3 6.3 7.4 7.4 10.7 4.5 8.7 1.7 10.7 2.8 7.4 0 5.3 3.5 5.3Z'/><circle cx='9.4' cy='2.6' r='.9' fill='#ffde00'/><circle cx='11.2' cy='4.7' r='.9' fill='#ffde00'/><circle cx='11.2' cy='7.4' r='.9' fill='#ffde00'/><circle cx='9.4' cy='9.5' r='.9' fill='#ffde00'/>"
	flagGB = "<rect width='24' height='18' fill='#012169'/><path d='M0 0 24 18M24 0 0 18' stroke='#fff' stroke-width='3.6'/><path d='M0 0 24 18M24 0 0 18' stroke='#c8102e' stroke-width='1.8'/><path d='M12 0v18M0 9h24' stroke='#fff' stroke-width='6'/><path d='M12 0v18M0 9h24' stroke='#c8102e' stroke-width='3.4'/>"
	flagRU = "<rect width='24' height='6' fill='#fff'/><rect y='6' width='24' height='6' fill='#0039a6'/><rect y='12' width='24' height='6' fill='#d52b1e'/>"
	flagJP = "<rect width='24' height='18' fill='#fff'/><circle cx='12' cy='9' r='5.4' fill='#bc002d'/>"
	flagFR = "<rect width='8' height='18' fill='#0055a4'/><rect x='8' width='8' height='18' fill='#fff'/><rect x='16' width='8' height='18' fill='#ef4135'/>"
)

var langs = []langSpec{
	{code: "zh", htmlLang: "zh-CN", title: "RF4 本地服务器", native: "中文", menu: "简体中文", flag: flagCN, aria: "语言 / Language", accept: []string{"zh"}},
	{code: "en", htmlLang: "en", title: "RF4 Local Server", native: "EN", menu: "English", flag: flagGB, aria: "Language", accept: []string{"en"}},
	// 俄文页的 <title> 不能含中文，否则 en/ru 页「零 CJK」的口径在这里破功；
	// ja 页同理，但判据是「零简体字形」（日文本身写汉字）。
	{code: "ru", htmlLang: "ru", title: "RF4 · Локальный сервер", native: "RU", menu: "Русский", flag: flagRU, aria: "Язык", accept: []string{"ru"}},
	// 日文页：汉字合法，但简体字不合法（口径见 panelui_test.go 的 jaPageOnly）。
	{code: "ja", htmlLang: "ja", title: "RF4 ローカルサーバー", native: "日本語", menu: "日本語", flag: flagJP, aria: "言語", accept: []string{"ja"}},
	// 法文页：拉丁字母加变音符号，判据与 en/ru 一样是「零 CJK」（变音符号不在 CJK 区间）。
	{code: "fr", htmlLang: "fr", title: "RF4 Serveur local", native: "FR", menu: "Français", flag: flagFR, aria: "Langue", accept: []string{"fr"}},
}

func langByCode(code string) *langSpec {
	for i := range langs {
		if langs[i].code == code {
			return &langs[i]
		}
	}
	return nil
}

// IsLang 判断取值是否为受支持的语言。
func IsLang(v string) bool { return langByCode(v) != nil }

// LangFromRequest 返回本次请求生效的语言，以及是否来自 ?lang=（来自参数时要回写 cookie）。
func LangFromRequest(r *http.Request) (string, bool) {
	if v := r.URL.Query().Get("lang"); IsLang(v) {
		return v, true
	}
	if c, err := r.Cookie("lang"); err == nil && IsLang(c.Value) {
		return c.Value, false
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if tag == "" {
			continue
		}
		primary := strings.SplitN(tag, "-", 2)[0]
		for _, s := range langs {
			for _, a := range s.accept {
				if primary == a {
					return s.code, false
				}
			}
		}
	}
	return DefaultLang, false
}

// LangSwitchHTML 生成语言切换控件：一颗「国旗 + 本语言名 + 箭头」的按钮，展开是整张语言表。
//
// 收成一颗按钮而不是平铺：顶栏右侧只剩 ~200px，五语平铺会挤压同行按钮，
// 而且要反过来靠加大顶栏内边距腾地方。做成按钮后宽度由字数决定，
// 加语言只加菜单行、不改顶栏宽度。
//
// 渐进增强：<details>/<summary> 是原生可展开元素，没有一行 JavaScript 也能开合，
// 键盘焦点、aria-expanded、Esc 全交给浏览器；脚本只补原生做不到的两件事——
// 把菜单对齐到按钮右侧、点外面或按 Esc 时收起。
// 因此页面壳始终自洽：脚本没跑、被 CSP 挡掉、或者读屏器直接朗读，
// 拿到的都是一棵完整的链接列表，不是一堆空壳。
//
// 零 CJK 口径的载体：按钮与菜单里出现的字全部来自各语言自己的 menu，
// 除当前语言外不出现别的语言的字样——en 页不会漏出「中文」，ja 页不会漏出简体字。
func LangSwitchHTML(lang string) string {
	cur := langByCode(lang)
	if cur == nil {
		cur = langByCode(DefaultLang)
	}
	var b strings.Builder
	b.WriteString(`<nav id="lang-switch" class="lang-switch" aria-label="`)
	b.WriteString(cur.aria)
	b.WriteString(`"><details class="ls">`)
	// title 与 aria-label 都写当前语言的自称：悬停与读屏看到的是同一句话，
	// 也避免给非 zh 页塞进任何中文解释。
	b.WriteString(`<summary class="ls-btn" title="` + cur.menu + `">`)
	b.WriteString(`<svg class="ls-flag" viewBox="0 0 24 18" role="img" aria-label="` + cur.menu + `">` + cur.flag + `</svg>`)
	b.WriteString(`<span class="ls-name">` + cur.menu + `</span>`)
	b.WriteString(`<svg class="ls-caret" viewBox="0 0 10 6" aria-hidden="true"><path d="M1 1l4 4 4-4"/></svg>`)
	b.WriteString(`</summary>`)
	b.WriteString(`<div class="ls-menu" role="menu">`)
	for i := range langs {
		s := &langs[i]
		checked := "false"
		if s.code == cur.code {
			checked = "true"
		}
		b.WriteString(`<a class="ls-item" role="menuitemradio" aria-checked="` + checked + `" data-lang="` + s.code + `" href="?lang=` + s.code + `" hreflang="` + s.code + `">`)
		b.WriteString(`<svg class="ls-flag" viewBox="0 0 24 18" aria-hidden="true">` + s.flag + `</svg>`)
		b.WriteString(`<span class="ls-label">` + s.menu + `</span>`)
		b.WriteString(`<span class="ls-code">` + strings.ToUpper(s.code) + `</span>`)
		b.WriteString(`</a>`)
	}
	b.WriteString(`</div></details></nav>`)
	return b.String()
}

// langSwitchScript 是控件唯一的行为层，只做原生 <details> 做不到的两件事：
// 点外面收起、按 Esc 收起。定位由 CSS 负责：脚本按按钮矩形写 fixed 坐标时，
// 脚本没跑或算错都会把菜单丢到视口外，等于自己给自己造故障面。
// 整体包在 IIFE 里、找不到控件就直接 return，注入一次即可，重复执行无副作用。
func langSwitchScript() string {
	return `<script>(function(){var d=document;function box(){return d.querySelector('#lang-switch details.ls')}function close(restoreFocus){var o=box();if(!o||!o.open)return;o.open=false;if(restoreFocus){var s=o.querySelector('summary');if(s&&s.focus)s.focus()}}d.addEventListener('toggle',function(e){var t=e.target;if(!t.matches||!t.matches('#lang-switch details.ls')||!t.open)return;var a=t.querySelector('.ls-item[aria-checked="true"]');if(a&&a.focus)a.focus()},true);d.addEventListener('click',function(e){var o=box();if(o&&o.open&&!o.contains(e.target))close(false)});d.addEventListener('keydown',function(e){if(e.key!=='Escape')return;var o=box();if(o&&o.open){e.preventDefault();close(true)}})})();</script>`
}

// RenderPanel 把内嵌的 panel.html 按当前语言改写成页面壳。改的都是静态标记，
// 找不到标记时原样返回（不 panic、不猜）。
func RenderPanel(raw []byte, lang string) []byte {
	cur := langByCode(lang)
	if cur == nil {
		cur = langByCode(DefaultLang)
	}
	s := string(raw)
	def := langByCode(DefaultLang)
	// 页面壳静态标记里写的是默认语言的字样，先按默认语言定位、再换成目标语言。
	s = strings.Replace(s, `<title>`+def.title+`</title>`, `<title>`+cur.title+`</title>`, 1)
	if cur.code != DefaultLang {
		s = strings.Replace(s, `window.RF4_LANG="`+DefaultLang+`";`, `window.RF4_LANG="`+cur.code+`";`, 1)
	}
	s = strings.Replace(s, `<html lang=`+strconvQuote(def.htmlLang)+`>`, `<html lang=`+strconvQuote(cur.htmlLang)+`>`, 1)
	// 空壳换成真控件，脚本挂在它前面（先有 DOM 再跑脚本）。
	// 插入点先认写入库里的空壳写法（沿用原契约），再兜底认带属性的写法：
	// 页面被人手工改过、或将来多加了属性，控件也不会静默消失。
	nav := `<nav id="lang-switch" class="lang-switch"></nav>`
	if strings.Contains(s, nav) {
		s = strings.Replace(s, nav, langSwitchScript()+LangSwitchHTML(cur.code), 1)
	} else if i := strings.Index(s, `<nav id="lang-switch"`); i >= 0 {
		if j := strings.Index(s[i:], "</nav>"); j >= 0 {
			s = s[:i] + langSwitchScript() + LangSwitchHTML(cur.code) + s[i+j+len("</nav>"):]
		}
	}
	return []byte(s)
}

// strconvQuote 只处理这里出现的裸属性值（zh-CN / en / ru），无需引入 strconv。
func strconvQuote(s string) string { return `"` + s + `"` }
