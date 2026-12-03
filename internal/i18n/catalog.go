// Package i18n retrieves embedded translations using stable message IDs.
package i18n

import (
	"encoding/json"
	"fmt"
)

type MessageID string

type Catalog map[string]map[MessageID]string

// MustLoad loads embedded resources and panics if their JSON is invalid.
func MustLoad(resources map[string][]byte) Catalog {
	catalog := make(Catalog, len(resources))
	for language, data := range resources {
		var messages map[MessageID]string
		if err := json.Unmarshal(data, &messages); err != nil {
			panic(fmt.Errorf("i18n %s: %w", language, err))
		}
		catalog[language] = messages
	}
	return catalog
}

// Lookup falls back to the base language, zh, for missing or unknown languages.
func (c Catalog) Lookup(language string, id MessageID) (string, bool) {
	if text := c[language][id]; text != "" {
		return text, true
	}
	if text := c["zh"][id]; text != "" {
		return text, true
	}
	return "", false
}

// Text returns the ID if no translation exists; use Lookup to preserve dynamic names.
func (c Catalog) Text(language string, id MessageID) string {
	if text, ok := c.Lookup(language, id); ok {
		return text
	}
	return string(id)
}
