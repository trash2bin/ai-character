// Проверка отката схемы: все миграции должны сниматься и накатываться обратно.
package migrate_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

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
	if !exists("cities") {
		t.Fatal("migrations did not create the city profile table")
	}
	// теги места и темы убраны вместе с разбором текста: их не должно быть в схеме
	if columnExists(ctx, t, pool, "news_items", "places") || columnExists(ctx, t, pool, "news_items", "topics") {
		t.Fatal("news items still carry the tags of the removed matcher")
	}
	if columnExists(ctx, t, pool, "news_sources", "kind") {
		t.Fatal("news sources still declare a kind of access")
	}

	// город с местом: откат должен вернуть его строкой места, а накат обратно профилем
	if _, err := pool.Exec(ctx, `insert into cities (slug, name, country, timezone, language)
		values ('spb', 'Санкт-Петербург', 'Россия', 'Europe/Moscow', 'ru')`); err != nil {
		t.Fatalf("insert city: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into city_places (id, city_id, name, kind)
		values ('avrora', 'spb', 'Аврора', 'work')`); err != nil {
		t.Fatalf("insert place: %v", err)
	}

	// откат одного шага возвращает город строкой места: проверяем до полного сноса схемы
	if _, err := migrate.DownTo(ctx, pool, 13); err != nil {
		t.Fatalf("down to the previous version: %v", err)
	}
	var kind string
	if err := pool.QueryRow(ctx, "select kind from city_places where id = 'spb'").Scan(&kind); err != nil {
		t.Fatalf("city row is not restored: %v", err)
	}
	if kind != "city" {
		t.Fatalf("restored row kind = %q, want city", kind)
	}
	if exists("cities") {
		t.Fatal("the city profile table survived the rollback")
	}
	if !columnExists(ctx, t, pool, "news_items", "places") {
		t.Fatal("the rollback did not restore the tag columns")
	}
	if _, err := migrate.Up(ctx, pool); err != nil {
		t.Fatalf("up after the partial rollback: %v", err)
	}
	if columnExists(ctx, t, pool, "news_items", "places") {
		t.Fatal("the tag columns survived the second up")
	}
	// город снова профиль, а места снова ссылаются на него
	if err := pool.QueryRow(ctx, "select name from cities where slug = 'spb'").Scan(&kind); err != nil {
		t.Fatalf("city profile is not restored: %v", err)
	}

	if _, err := migrate.Down(ctx, pool); err != nil {
		t.Fatalf("down: %v", err)
	}
	tables := []string{
		"news_items", "news_sources", "news_source_state", "city_places", "conversation_news",
		"conversation_notes", "conversation_summaries", "compaction_runs",
		"character_rules", "pending_messages", "life_generation",
		"memory_facts", "memory_fact_history", "memory_index", "message_reactions", "cities",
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
	if version < 15 {
		t.Fatalf("version = %d, want the current schema back", version)
	}
	for _, table := range []string{
		"news_items", "conversation_notes", "conversation_summaries", "compaction_runs", "memory_index",
		"message_reactions", "cities",
	} {
		if !exists(table) {
			t.Fatalf("%s is missing after the second up", table)
		}
	}
}

// columnExists проверяет колонку в схеме теста: миграции живут там же, где и таблицы.
func columnExists(ctx context.Context, t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table, column string,
) bool {
	t.Helper()
	probe := `select exists (select 1 from information_schema.columns
		where table_schema = current_schema() and table_name = $1 and column_name = $2)`
	var found bool
	if err := pool.QueryRow(ctx, probe, table, column).Scan(&found); err != nil {
		t.Fatalf("check %s.%s: %v", table, column, err)
	}
	return found
}
