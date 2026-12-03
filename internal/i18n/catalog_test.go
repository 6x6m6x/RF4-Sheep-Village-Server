package i18n

import "testing"

func TestCatalogFallbackAndStableID(t *testing.T) {
	const title MessageID = "dialog.title"
	catalog := MustLoad(map[string][]byte{
		"zh": []byte(`{"dialog.title":"原文","dialog.body":"正文"}`),
		"ru": []byte(`{"dialog.title":"Заголовок","dialog.body":""}`),
	})
	for _, tc := range []struct {
		language string
		id       MessageID
		want     string
	}{
		{"ru", title, "Заголовок"}, {"ru", "dialog.body", "正文"}, {"en", title, "原文"}, {"ru", "missing.id", "missing.id"},
	} {
		if got := catalog.Text(tc.language, tc.id); got != tc.want {
			t.Errorf("%s/%s: %q, want %q", tc.language, tc.id, got, tc.want)
		}
	}
	catalog["zh"][title] = "原文已更新"
	if catalog.Text("ru", title) != "Заголовок" {
		t.Fatal("source wording changed the translation key")
	}
	if _, ok := catalog.Lookup("ru", "missing.id"); ok {
		t.Fatal("unknown entity must allow its original name as fallback")
	}
}

func TestCatalogRejectsInvalidEmbeddedResource(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("invalid embedded JSON accepted")
		}
	}()
	MustLoad(map[string][]byte{"zh": []byte("not json")})
}
