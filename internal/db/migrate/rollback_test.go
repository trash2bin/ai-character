// Проверка отката схемы: все миграции должны сниматься и накатываться обратно.
package migrate_test

import (
	"context"
	"testing"

	"github.com/trash2bin/ai-character/internal/db/migrate"
	"github.com/trash2bin/ai-character/internal/dbtest"
)

func TestSchemaRollsBackAndUp(t *testing.T) {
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
	if !exists("conversation_notes") || !exists("conversation_summaries") || !exists("compaction_runs") {
		t.Fatal("migrations did not create the compaction tables")
	}
	if !exists("character_rules") || !exists("pending_messages") {
		t.Fatal("migrations did not create the rules and queue tables")
	}

	if _, err := migrate.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	tables := []string{
		"news_items", "news_sources", "news_source_state", "city_places", "conversation_news",
		"conversation_notes", "conversation_summaries", "compaction_runs",
		"character_rules", "pending_messages",
	}
	for _, table := range tables {
		if exists(table) {
			t.Fatalf("%s survived the rollback", table)
		}
	}

	version, err := migrate.Up(ctx, pool)
	if err != nil {
		t.Fatalf("up again: %v", err)
	}
	if version < 6 {
		t.Fatalf("version = %d, want the news schema back", version)
	}
	for _, table := range []string{"news_items", "conversation_notes", "conversation_summaries", "compaction_runs"} {
		if !exists(table) {
			t.Fatalf("%s is missing after the second up", table)
		}
	}
}
