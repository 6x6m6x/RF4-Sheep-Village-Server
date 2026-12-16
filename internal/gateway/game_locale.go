package gateway

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// 4.0.25034 的地区枚举与语言标签不一一对应，例如繁简中文共用 CN。
// 只向游戏返回已知地区常量，不把客户端字符串直接插进 XML。
var regionLocales = map[string]string{
	"GL": "en", "RU": "ru-RU", "DE": "de-DE", "EN": "en-GB",
	"CN": "zh-CN", "FR": "fr-FR", "PL": "pl-PL", "US": "en-US",
	"JP": "ja-JP", "KR": "ko-KR", "ES": "es-ES", "IT": "it-IT", "ID": "id-ID",
}

type gameLocale struct {
	Locale string `json:"game_locale,omitempty"`
	Region string `json:"game_region,omitempty"`
}

func clientLocale(locale, region string) gameLocale {
	region = strings.ToUpper(strings.TrimSpace(region))
	tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	var p gameLocale
	switch tag {
	case "zh-tw", "zh-hant":
		p = gameLocale{"zh-TW", "CN"}
	case "zh-hans":
		p = gameLocale{"zh-CN", "CN"}
	case "en":
		p = gameLocale{"en", "EN"}
	default:
		for code, canonical := range regionLocales {
			if code == "GL" {
				continue
			}
			if strings.EqualFold(tag, canonical) || tag == canonical[:2] {
				p = gameLocale{canonical, code}
				break
			}
		}
	}
	if canonical, ok := regionLocales[region]; ok {
		// 客户端可在同一地区选择多种语言。明确地区优先于根据语言推测的地区。
		if p.Locale == "" {
			p.Locale = canonical
		}
		p.Region = region
	}
	return p
}

func localeKey(uid int64) string {
	// 用 / 而不是 :，避免删档的 %:<uid> 通配规则误删账号偏好。
	// 账号删除事务会显式清理该键，防止同 UID 补绑时继承旧账号选择。
	return "game-locale/" + strconv.FormatInt(uid, 10)
}

func (s *SQLiteStore) GameLocale(ctx context.Context, uid int64) (gameLocale, error) {
	v, _, err := s.DB.KVGet(ctx, localeKey(uid))
	if errors.Is(err, sql.ErrNoRows) {
		return gameLocale{}, nil
	}
	if err != nil {
		return gameLocale{}, err
	}
	tag, region, _ := strings.Cut(v, "/")
	return clientLocale(tag, region), nil
}

func (s *SQLiteStore) SetGameLocale(ctx context.Context, uid int64, p gameLocale) error {
	return s.DB.KVSet(ctx, localeKey(uid), p.Locale+"/"+p.Region)
}

func (m *MemStore) GameLocale(_ context.Context, uid int64) (gameLocale, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.locales[uid], nil
}

func (m *MemStore) SetGameLocale(_ context.Context, uid int64, p gameLocale) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locales == nil {
		m.locales = make(map[int64]gameLocale)
	}
	m.locales[uid] = p
	return nil
}

func (s *LoginServer) gameLoginRegion(r *http.Request, uid int64, previous string) (string, error) {
	p, err := s.store.GameLocale(r.Context(), uid)
	if err != nil {
		return "", err
	}
	if p.Region != "" {
		return p.Region, nil
	}
	if hint := clientLocale(r.Form.Get("locale"), r.Form.Get("region")); hint.Region != "" {
		return hint.Region, nil
	}
	if _, ok := regionLocales[previous]; ok {
		return previous, nil
	}
	return s.cfg.Region, nil
}
