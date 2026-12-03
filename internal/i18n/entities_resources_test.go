package i18n

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestEntityResourcesMatchStaticCatalog(t *testing.T) {
	db, err := sql.Open("sqlite", "file:../../server_data/static.sqlite3?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, entity := range []struct {
		name                    string
		catalog                 Catalog
		allQuery, requiredQuery string
	}{
		{"fish", fishCatalog, `SELECT DISTINCT fish_key FROM loc_wiki_fish`, ""},
		{"items", itemCatalog, `SELECT item_id FROM item_catalog`,
			// Keep the catalog award checks and cover all statuettes. Fixed reward
			// tables are checked by TestChatItemCoverageByConsumer in gameserver.
			`SELECT c.item_id FROM item_catalog c JOIN item_def d ON d.item_id=c.item_id
             WHERE d.category=72 AND (c.name<>'' OR c.item_id LIKE 'trophy_level_%')
             UNION
             SELECT item_id FROM item_catalog WHERE item_id LIKE 'statuette_%'`},
	} {
		t.Run(entity.name, func(t *testing.T) {
			all := readStaticEntityIDs(t, db, entity.allQuery)
			required := all
			if entity.requiredQuery != "" {
				required = readStaticEntityIDs(t, db, entity.requiredQuery)
			}
			// Resource parity across languages is checked by TestCatalogResources.
			base := entity.catalog["zh"]
			for id := range base {
				if !all[id] {
					t.Errorf("unknown translated entity: %s", id)
				}
			}
			for id := range required {
				if base[id] == "" {
					t.Errorf("missing required entity name: %s", id)
				}
			}
		})
	}
}

func readStaticEntityIDs(t *testing.T, db *sql.DB, query string) map[MessageID]bool {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := map[MessageID]bool{}
	for rows.Next() {
		var id MessageID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[id] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		t.Fatalf("static query returned no entities: %s", query)
	}
	return ids
}
