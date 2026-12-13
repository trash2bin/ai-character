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
		// имя проверяется в схеме теста: public в поиске виден только расширению vector
		probe := "select to_regclass(format('%I.%I', current_schema(), $1::text))::text"
		if err := pool.QueryRow(ctx, probe, table).Scan(&found); err != nil {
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
	if !exists("life_generation") {
		t.Fatal("migrations did not create the life generation journal")
	}
	if !exists("memory_facts") || !exists("memory_fact_history") || !exists("memory_index") {
		t.Fatal("migrations did not create the memory tables")
	}
	// числовой профиль манеры убран: таблиц адаптации быть не должно
	for _, table := range []string{"adaptation_params", "adaptation_topics", "adaptation_history"} {
		if exists(table) {
			t.Fatalf("%s survived the drop migration", table)
		}
	}
	if !exists("message_reactions") {
		t.Fatal("migrations did not create the reactions table")
	}

	if _, err := migrate.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	tables := []string{
		"news_items", "news_sources", "news_source_state", "city_places", "conversation_news",
		"conversation_notes", "conversation_summaries", "compaction_runs",
		"character_rules", "pending_messages", "life_generation",
		"memory_facts", "memory_fact_history", "memory_index", "message_reactions",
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
	if version < 13 {
		t.Fatalf("version = %d, want the current schema back", version)
	}
	for _, table := range []string{
		"news_items", "conversation_notes", "conversation_summaries", "compaction_runs", "memory_index",
		"message_reactions",
	} {
		if !exists(table) {
			t.Fatalf("%s is missing after the second up", table)
		}
	}
}
