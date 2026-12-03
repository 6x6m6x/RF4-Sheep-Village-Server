package i18n

import "testing"

func TestEntityNamesUseTheirCatalog(t *testing.T) {
	for _, entity := range []struct {
		name    string
		lookup  func(string, string, string) string
		catalog Catalog
		key     string
	}{
		{"fish", FishName, fishCatalog, "g_carp"},
		{"items", ItemName, itemCatalog, "worm_01"},
	} {
		t.Run(entity.name, func(t *testing.T) {
			for language, messages := range entity.catalog {
				t.Run(language, func(t *testing.T) {
					want := messages[MessageID(entity.key)]
					if want == "" {
						t.Fatalf("missing test entity: %s", entity.key)
					}
					if got := entity.lookup(language, entity.key, ""); got != want {
						t.Errorf("name = %q, want %q", got, want)
					}
				})
			}
		})
	}
}

func TestEntityNameFallbacks(t *testing.T) {
	catalog := Catalog{
		"zh":   {"known": "Base name", "missing-translation": "Base fallback"},
		"test": {"known": "Translated name"},
	}
	for _, tc := range []struct{ name, language, key, fallback, want string }{
		{"translation ignores source wording", "test", "known", "Changed source", "Translated name"},
		{"base preserves source wording", "zh", "known", "Custom source", "Custom source"},
		{"base without source", "zh", "known", "", "Base name"},
		{"missing translation", "test", "missing-translation", "Database name", "Base fallback"},
		{"unknown language", "unknown", "known", "Database name", "Base name"},
		{"unknown entity preserves source", "test", "custom-id", "Custom name", "Custom name"},
		{"unknown entity without source", "test", "custom-id", "", "custom-id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := entityName(catalog, tc.language, tc.key, tc.fallback); got != tc.want {
				t.Errorf("name = %q, want %q", got, tc.want)
			}
		})
	}
}
