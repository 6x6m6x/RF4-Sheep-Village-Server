package i18n

import (
	"embed"
	"path"
	"strings"
)

//go:embed locales/*.json
var entityResources embed.FS

var fishCatalog = loadEntityCatalog("fish")
var itemCatalog = loadEntityCatalog("items")

func loadEntityCatalog(prefix string) Catalog {
	paths, err := entityResources.ReadDir("locales")
	if err != nil {
		panic(err)
	}
	resources := map[string][]byte{}
	for _, entry := range paths {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix+".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := entityResources.ReadFile(path.Join("locales", name))
		if err != nil {
			panic(err)
		}
		language := strings.TrimSuffix(strings.TrimPrefix(name, prefix+"."), ".json")
		resources[language] = data
	}
	return MustLoad(resources)
}

// FishName returns a localized fish name using its stable fish_key.
// Unknown keys retain fallback, or the key itself when fallback is empty.
func FishName(language, key, fallback string) string {
	return entityName(fishCatalog, language, key, fallback)
}

// ItemName returns a localized item name using its stable item_id.
// Unknown keys retain fallback, or the key itself when fallback is empty.
func ItemName(language, key, fallback string) string {
	return entityName(itemCatalog, language, key, fallback)
}

func entityName(catalog Catalog, language, key, fallback string) string {
	// Preserve database or administrator wording in the source language.
	if language == "zh" && fallback != "" {
		return fallback
	}
	if text, ok := catalog.Lookup(language, MessageID(key)); ok {
		return text
	}
	if fallback != "" {
		return fallback
	}
	return key
}
