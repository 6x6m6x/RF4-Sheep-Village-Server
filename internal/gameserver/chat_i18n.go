package gameserver

import (
	"context"
	_ "embed"
	"strings"

	"rf4server/internal/i18n"
)

//go:embed locales/chat.zh.json
var chatChineseJSON []byte

//go:embed locales/chat.en.json
var chatEnglishJSON []byte

//go:embed locales/chat.ru.json
var chatRussianJSON []byte

var chatCatalog = i18n.MustLoad(map[string][]byte{"zh": chatChineseJSON, "en": chatEnglishJSON, "ru": chatRussianJSON})

func chatText(language string, id i18n.MessageID) string { return chatCatalog.Text(language, id) }

func (s *Server) chatLanguage() string {
	if s != nil {
		switch strings.ToUpper(strings.TrimSpace(s.cfg.Region)) {
		case "RU":
			return "ru"
		case "EN", "US":
			return "en"
		}
	}
	return "zh"
}

func (s *Server) chatText(id i18n.MessageID) string { return chatText(s.chatLanguage(), id) }

func (s *Server) speciesChatName(ctx context.Context, key string) string {
	return i18n.FishName(s.chatLanguage(), key, s.speciesZhName(ctx, key))
}

func (s *Server) chatItemName(ctx context.Context, key string) string {
	return i18n.ItemName(s.chatLanguage(), key, s.lootItemName(ctx, key))
}

// Escape reasons are existing domain identifiers; translate them only for display.
func (s *Server) chatEscapeReason(reason string) string {
	if info, ok := escapeReasons[reason]; ok {
		return s.chatText(info.messageID)
	}
	return reason
}
