// Проверка отката схемы: миграция новостей должна сниматься и накатываться обратно.
package migrate_test

import (
	"context"
	"testing"

	"github.com/trash2bin/ai-character/internal/db/migrate"
	"github.com/trash2bin/ai-character/internal/dbtest"
)

func TestCityNewsMigrationRollsBackAndUp(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()

	exists := func(table string) bool {
		var found *string
		// имя без схемы: пул смотрит только в схему теста, а не в public
		if err := pool.QueryRow(ctx, "select to_regclass($1)::text", table).Scan(&found); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		return found != nil
	}
	if !exists("news_items") || !exists("news_sources") || !exists("conversation_news") {
		t.Fatal("migrations did not create the news tables")
	}

	if _, err := migrate.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	for _, table := range []string{"news_items", "news_sources", "news_source_state", "city_places", "conversation_news"} {
		if exists(table) {
			t.Fatalf("%s survived the rollback", table)
		}
	}

	version, err := migrate.Up(ctx, pool)
	if err != nil {
		t.Fatalf("up again: %v", err)
	}
	if version < 5 {
		t.Fatalf("version = %d, want the news schema back", version)
	}
	if !exists("news_items") {
		t.Fatal("news_items is missing after the second up")
	}
}
