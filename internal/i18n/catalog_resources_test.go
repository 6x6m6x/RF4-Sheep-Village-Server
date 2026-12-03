package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCatalogResources(t *testing.T) {
	directives := regexp.MustCompile(`%[-+ #0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z%]`)
	for _, source := range []struct{ directory, prefix, ids string }{
		{"gameserver", "chat", "chat_ids.go"},
		{"i18n", "fish", ""},
		{"i18n", "items", ""},
	} {
		t.Run(source.prefix, func(t *testing.T) {
			directory := filepath.Join("..", source.directory)
			paths, err := filepath.Glob(filepath.Join(directory, "locales", source.prefix+".*.json"))
			if err != nil {
				t.Fatal(err)
			}
			resources := map[string][]byte{}
			for _, path := range paths {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				language := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), source.prefix+"."), ".json")
				resources[language] = data
			}
			catalog := MustLoad(resources)
			base := catalog["zh"]
			if len(base) == 0 {
				t.Fatal("missing base resource")
			}
			for language, messages := range catalog {
				for id, original := range base {
					translated := messages[id]
					if translated == "" {
						t.Errorf("missing %s translation: %s", language, id)
					}
					args := directives.FindAllString(original, -1)
					// Only base templates with directives use fmt; prose may contain literal percentages.
					if len(args) > 0 && !slices.Equal(args, directives.FindAllString(translated, -1)) {
						t.Errorf("format arguments differ for %s/%s", language, id)
					}
				}
				for id := range messages {
					if base[id] == "" {
						t.Errorf("unknown %s message ID: %s", language, id)
					}
				}
			}
			if source.ids != "" {
				checkMessageConstants(t, filepath.Join(directory, source.ids), base)
			}
		})
	}
}

func checkMessageConstants(t *testing.T, path string, base map[MessageID]string) {
	t.Helper()
	tree, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[MessageID]bool{}
	for _, decl := range tree.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			for _, value := range spec.(*ast.ValueSpec).Values {
				literal, ok := value.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					t.Fatalf("message IDs must be string constants: %s", path)
				}
				key, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				id := MessageID(key)
				if seen[id] {
					t.Errorf("duplicate message ID: %s", id)
				}
				seen[id] = true
				if base[id] == "" {
					t.Errorf("message ID without base translation: %s", id)
				}
			}
		}
	}
	if len(seen) == 0 {
		t.Fatalf("no message IDs checked: %s", path)
	}
}
