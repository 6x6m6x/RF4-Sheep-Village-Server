package admin

import (
	"io/fs"
	"net/http"
	"strings"
)

// 语言口径（i18n）：?lang= 参数 > cookie lang > Accept-Language > 默认 zh。
// cookie 名 lang，取值见 langSpecs，Path=/，Max-Age=31536000（一年）。
// 只影响页面壳（<html lang>、window.__LANG__、语言切换控件）；文案本身在前端字典里。
//
// 语言是一张表而不是 if/else：加一门语言只改 langSpecs + 前端字典，
// 判定、协商、控件、页面壳四处同时生效，不会有「加了 ru 但某处仍当二元语言」的漏网。

const langCookieMaxAge = 31536000 // 一年，按简报标准 7 的口径

// defaultLang 是无法识别任何偏好时的兜底。
const defaultLang = "zh"

// langSpec 是一门受支持语言在「页面壳」上的全部可见差异。
type langSpec struct {
	code     string // 写进 cookie 与 window.__LANG__ 的值
	htmlLang string // <html lang="…">
	title    string // <title>
	native   string // 切换控件里代表「本语言」的字样
	menu     string // 下拉菜单里的语言名（语言自称，见下）
	flag     string // 国旗 SVG 的内联内容（24×18 视口）
	aria     string // 切换控件 aria-label
	accept   []string
}

var langSpecs = []langSpec{
	{code: "zh", htmlLang: "zh-CN", title: "RF4 管理后台", native: "中文", menu: "简体中文", flag: flagCN, aria: "语言 / Language", accept: []string{"zh"}},
	{code: "en", htmlLang: "en", title: "RF4 Admin Console", native: "EN", menu: "English", flag: flagGB, aria: "Language", accept: []string{"en"}},
	{code: "ru", htmlLang: "ru", title: "RF4 · Панель управления", native: "RU", menu: "Русский", flag: flagRU, aria: "Язык", accept: []string{"ru"}},
	// 日文页的 <title> 不能含中文，否则非 zh 页「零简体中文」的口径在这里破功（汉字不是 CJK 违规，简体字才是）。
	{code: "ja", htmlLang: "ja", title: "RF4 管理コンソール", native: "日本語", menu: "日本語", flag: flagJP, aria: "言語", accept: []string{"ja"}},
	// 法文页：拉丁字母加变音符号（é è ç à），判据与 en/ru 一样是「零 CJK」——
	// 变音符号不在 CJK 区间里，用 cjkRE 判 fr 不会误伤。
	{code: "fr", htmlLang: "fr", title: "RF4 Console d'administration", native: "FR", menu: "Français", flag: flagFR, aria: "Langue", accept: []string{"fr"}},
}

// menu 是下拉菜单里的语言名，口径是**语言自称**（English / Русский / 日本語 / Français），
// 中文写「简体中文」：对照的是 ja「日本語」这种自称写法，也顺带说明是简体。
// 四个非中文名都不含 CJK——这既是 UX，也是「非中文页零中文」那组断言的载体。
//
// 国旗用内联 SVG 不用 emoji：Windows 的 Segoe UI Emoji 没有国旗字形，
// 🇨🇳🇬🇧 在目标平台上会渲染成字母对（CN / GB），等于没有。
// 统一 24×18（4:3），圆角与描边交给 CSS，跟着皮肤走。
const (
	flagCN = "<rect width='24' height='18' fill='#de2910'/><path fill='#ffde00' d='M4.5 2 5.6 5.3 9.1 5.3 6.3 7.4 7.4 10.7 4.5 8.7 1.7 10.7 2.8 7.4 0 5.3 3.5 5.3Z'/><circle cx='9.4' cy='2.6' r='.9' fill='#ffde00'/><circle cx='11.2' cy='4.7' r='.9' fill='#ffde00'/><circle cx='11.2' cy='7.4' r='.9' fill='#ffde00'/><circle cx='9.4' cy='9.5' r='.9' fill='#ffde00'/>"
	flagGB = "<rect width='24' height='18' fill='#012169'/><path d='M0 0 24 18M24 0 0 18' stroke='#fff' stroke-width='3.6'/><path d='M0 0 24 18M24 0 0 18' stroke='#c8102e' stroke-width='1.8'/><path d='M12 0v18M0 9h24' stroke='#fff' stroke-width='6'/><path d='M12 0v18M0 9h24' stroke='#c8102e' stroke-width='3.4'/>"
	flagRU = "<rect width='24' height='6' fill='#fff'/><rect y='6' width='24' height='6' fill='#0039a6'/><rect y='12' width='24' height='6' fill='#d52b1e'/>"
	flagJP = "<rect width='24' height='18' fill='#fff'/><circle cx='12' cy='9' r='5.4' fill='#bc002d'/>"
	flagFR = "<rect width='8' height='18' fill='#0055a4'/><rect x='8' width='8' height='18' fill='#fff'/><rect x='16' width='8' height='18' fill='#ef4135'/>"
)

// langByCode 按 code 取语言；未注册返回 nil。
func langByCode(code string) *langSpec {
	for i := range langSpecs {
		if langSpecs[i].code == code {
			return &langSpecs[i]
		}
	}
	return nil
}

func isLang(v string) bool { return langByCode(v) != nil }

// langCodes 供前端契约测试核对，与前端 i18n.js 的 LANGS 保持一致。
func langCodes() []string {
	out := make([]string, 0, len(langSpecs))
	for _, s := range langSpecs {
		out = append(out, s.code)
	}
	return out
}

// langFromRequest 返回本次请求生效的语言，以及是否来自 ?lang=（来自参数时要回写 cookie）。
//
// Accept-Language 按权重与出现顺序取第一个可识别的主语言标签；
// 例如 "ru-RU,ru;q=0.9,en;q=0.8" → ru；"de-DE,ru;q=0.5" → ru（跳过不认识的 de）。
func langFromRequest(r *http.Request) (string, bool) {
	if v := r.URL.Query().Get("lang"); isLang(v) {
		return v, true
	}
	if c, err := r.Cookie("lang"); err == nil && isLang(c.Value) {
		return c.Value, false
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if tag == "" {
			continue
		}
		primary := strings.SplitN(tag, "-", 2)[0]
		for _, s := range langSpecs {
			for _, a := range s.accept {
				if primary == a {
					return s.code, false
				}
			}
		}
	}
	return defaultLang, false
}

// langSwitchHTML 生成语言切换控件：一颗「国旗 + 本语言名 + 箭头」的按钮，展开是整张语言表。
//
// 收成一颗按钮而不是平铺：顶栏右侧只剩 ~200px，五语平铺会挤压同行按钮，
// 而且要反过来靠加大顶栏内边距腾地方。做成按钮后宽度由字数决定，
// 加语言只加菜单行、不改顶栏宽度。
//
// 渐进增强：<details>/<summary> 是原生可展开元素，零 JavaScript 也能开合，
// 键盘焦点、aria-expanded、Esc 都交给浏览器；脚本只补原生做不到的两件事——
// 菜单对齐到按钮右侧、点外面或按 Esc 收起。
// 控件由 renderIndex 注入到 <body> 之后，与 9500 控制面板同一套结构与类名。
//
// 零 CJK 口径的载体：按钮与菜单里出现的字全部来自各语言自己的 menu，
// 除当前语言外不出现别的语言的字样——en 页不会漏出「中文」，ja 页不会漏出简体字。
func langSwitchHTML(lang string) string {
	cur := langByCode(lang)
	if cur == nil {
		cur = langByCode(defaultLang)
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
	for i := range langSpecs {
		s := &langSpecs[i]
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

// renderIndex 把内嵌的 index.html 按当前语言改写成页面壳。
func renderIndex(raw []byte, lang string) []byte {
	cur := langByCode(lang)
	if cur == nil {
		cur = langByCode(defaultLang)
	}
	s := string(raw)
	head := `<script>window.__LANG__=` + `"` + cur.code + `";</script>`
	// 1) <html lang="zh-CN"> → 当前语言；<title> 跟着换（tab 标题也是用户看得到的字）
	s = strings.Replace(s, `<html lang="zh-CN">`, `<html lang="`+cur.htmlLang+`">`, 1)
	s = strings.Replace(s, `<title>`+langByCode(defaultLang).title+`</title>`, `<title>`+cur.title+`</title>`, 1)
	// 2) 在模块入口前注入 window.__LANG__（必须早于 main.js 执行）
	s = strings.Replace(s, `<script type="module" src="app/main.js"></script>`, head+"\n"+`<script type="module" src="app/main.js"></script>`, 1)
	// 3) 行为脚本 + 切换控件，一起插到 <body> 之后
	s = strings.Replace(s, "<body>", "<body>\n"+langSwitchScript()+langSwitchHTML(cur.code), 1)
	return []byte(s)
}

// handleIndexPage 提供 / 与 /index.html 的页面壳；其余静态资源仍走 http.FileServer。
func (s *Server) handleIndexPage(w http.ResponseWriter, r *http.Request) {
	if s.webFS == nil {
		http.NotFound(w, r)
		return
	}
	raw, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	lang, fromQuery := langFromRequest(r)
	if fromQuery {
		// 用 ?lang= 访问时把偏好写进 cookie，之后不带参数也是这个语言。
		http.SetCookie(w, &http.Cookie{
			Name:     "lang",
			Value:    lang,
			Path:     "/",
			MaxAge:   langCookieMaxAge,
			SameSite: http.SameSiteLaxMode,
		})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Cookie, Accept-Language")
	w.Write(renderIndex(raw, lang))
}
