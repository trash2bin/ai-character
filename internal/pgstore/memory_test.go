// Тесты схемы памяти: ограничения ловят дубли активных фактов и повторную индексацию.
package pgstore

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/memory"
)

func vectorLiteral(dims int) string {
	parts := make([]string, dims)
	for index := range parts {
		parts[index] = "0.1"
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func insertFact(ctx context.Context, store *Store) error {
	_, err := store.pool.Exec(ctx, `
		insert into memory_facts (user_id, subject_kind, property, value, source_conversation, source_seq)
		values ('u1', 'user', 'работа', 'водит трамвай', 'c1', 1)`)
	return err
}

func TestActiveFactIsUniquePerProperty(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)

	if err := insertFact(ctx, store); err != nil {
		t.Fatalf("first fact: %v", err)
	}
	if err := insertFact(ctx, store); err == nil {
		t.Fatal("second active fact about the same property is accepted")
	}
}

// вытесненный факт не мешает новому активному
func TestSupersededFactDoesNotBlockTheNewOne(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)

	if err := insertFact(ctx, store); err != nil {
		t.Fatalf("first fact: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `update memory_facts set status = 'superseded' where user_id = 'u1'`); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	if err := insertFact(ctx, store); err != nil {
		t.Fatalf("fact after supersede: %v", err)
	}
}

// источник обязателен и должен указывать на существующее сообщение
func TestFactRequiresAnExistingSource(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)

	_, err := store.pool.Exec(ctx, `
		insert into memory_facts (user_id, subject_kind, property, value, source_conversation, source_seq)
		values ('u1', 'user', 'работа', 'водит трамвай', 'c1', 99)`)
	if err == nil {
		t.Fatal("fact with a missing source message is accepted")
	}
}

func TestFactSubjectAndImportanceAreChecked(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)

	cases := map[string]string{
		"subject": `insert into memory_facts (user_id, subject_kind, property, value, importance, source_conversation, source_seq)
			values ('u1', 'stranger', 'работа', 'водит трамвай', 3, 'c1', 1)`,
		"importance": `insert into memory_facts (user_id, subject_kind, property, value, importance, source_conversation, source_seq)
			values ('u1', 'user', 'работа', 'водит трамвай', 9, 'c1', 1)`,
	}
	for name, query := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.pool.Exec(ctx, query); err == nil {
				t.Fatalf("%s outside the allowed values is accepted", name)
			}
		})
	}
}

// повторная индексация того же источника не создаёт вторую запись
func TestIndexRecordIsUniquePerSource(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	embedding := vectorLiteral(1536)
	insert := `insert into memory_index (kind, ref_id, user_id, text, embedding, model, dims)
		values ('lore', 'profile', null, 'Нина Ковалёва', $1::vector, 'test-model', 1536)`

	if _, err := store.pool.Exec(ctx, insert, embedding); err != nil {
		t.Fatalf("first record: %v", err)
	}
	if _, err := store.pool.Exec(ctx, insert, embedding); err == nil {
		t.Fatal("second record for the same source is accepted")
	}
	// другая модель это другая запись: смешивать векторы нельзя
	if _, err := store.pool.Exec(ctx, strings.Replace(insert, "'test-model'", "'other-model'", 1), embedding); err != nil {
		t.Fatalf("record of another model: %v", err)
	}
}

// запись факта с источником, вытеснением и историей в одной транзакции
func TestWriteFactSupersedesAndKeepsHistory(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	writer := &memory.Writer{Store: store, CharacterID: "nina"}

	first, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "работает в кино", Importance: 4,
	})
	if err != nil {
		t.Fatalf("first fact: %v", err)
	}
	// без replaces_id повторная запись того же свойства отклоняется
	if _, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "водит трамвай", Importance: 3,
	}); !errors.Is(err, memory.ErrFactConflict) {
		t.Fatalf("conflict error = %v", err)
	}

	second, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "водит трамвай", Importance: 3,
		Replaces: first.ID,
	})
	if err != nil {
		t.Fatalf("second fact: %v", err)
	}
	if second.Superseded != first.ID {
		t.Fatalf("superseded = %d, want %d", second.Superseded, first.ID)
	}
	facts, err := store.ListFacts(ctx, "u1")
	if err != nil {
		t.Fatalf("list facts: %v", err)
	}
	if len(facts) != 1 || facts[0].Value != "водит трамвай" {
		t.Fatalf("active facts = %+v", facts)
	}
	old, found, err := store.FactByID(ctx, "u1", first.ID)
	if err != nil || !found {
		t.Fatalf("old fact: %v, found %t", err, found)
	}
	if old.Status != memory.FactSuperseded || old.Superseded != second.ID {
		t.Fatalf("old fact = %+v", old)
	}
	history, err := store.ListFactHistory(ctx, "u1", first.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 2 || history[0].Action != "created" || history[1].Action != "superseded" {
		t.Fatalf("history = %+v", history)
	}
}

// человек удаляет факт: он исчезает из поиска и из активных, история остаётся
func TestDeleteFactHidesItFromSearch(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	writer := &memory.Writer{Store: store, CharacterID: "nina"}
	fact, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "работает в кино", Importance: 4,
	})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	embedder := &memory.FakeEmbedder{Name: "fake", Width: 1536}
	vector, err := embedder.Embed(ctx, []string{"работает в кино"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if err := store.UpsertIndexRecord(ctx, memory.Record{
		Kind: memory.KindFact, RefID: strconv.FormatInt(fact.ID, 10), UserID: "u1",
		Text: "работает в кино", Embedding: vector[0], Model: "fake", Dims: 1536,
	}); err != nil {
		t.Fatalf("index fact: %v", err)
	}

	if err := store.DeleteFact(ctx, "u1", fact.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	facts, err := store.ListFacts(ctx, "u1")
	if err != nil {
		t.Fatalf("list facts: %v", err)
	}
	if len(facts) != 0 {
		t.Fatalf("active facts = %+v", facts)
	}
	hits, err := store.SearchIndex(ctx, memory.SearchQuery{
		UserID: "u1", Vector: vector[0], Model: "fake",
		Kinds: []memory.Kind{memory.KindFact}, Limit: 5, MinSimilarity: 0.1,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("deleted fact is still searchable: %+v", hits)
	}
}

// поиск видит только записи своего пользователя и своей модели
func TestSearchIndexScopesByUserAndModel(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	if err := store.CreateConversation(ctx, core.Conversation{ID: "c2", UserID: "u2"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	embedder := &memory.FakeEmbedder{Name: "fake", Width: 1536}
	vectors, err := embedder.Embed(ctx, []string{"любит кофе", "любит кофе"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	for _, record := range []memory.Record{
		{Kind: memory.KindEpisode, RefID: "c1:1-2", UserID: "u1", Text: "любит кофе", Embedding: vectors[0], Model: "fake", Dims: 1536},
		{Kind: memory.KindEpisode, RefID: "c2:1-2", UserID: "u2", Text: "любит кофе", Embedding: vectors[1], Model: "fake", Dims: 1536},
		{Kind: memory.KindLore, RefID: "profile", Text: "любит кофе", Embedding: vectors[0], Model: "fake", Dims: 1536},
		{Kind: memory.KindEpisode, RefID: "c1:3-4", UserID: "u1", Text: "любит кофе", Embedding: vectors[0], Model: "other", Dims: 32},
	} {
		if err := store.UpsertIndexRecord(ctx, record); err != nil {
			t.Fatalf("index %s: %v", record.RefID, err)
		}
	}

	hits, err := store.SearchIndex(ctx, memory.SearchQuery{
		UserID: "u1", Vector: vectors[0], Model: "fake",
		Kinds: []memory.Kind{memory.KindEpisode}, Limit: 5, MinSimilarity: 0.1,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 1 || hits[0].RefID != "c1:1-2" {
		t.Fatalf("hits = %+v, want only the first person's episode of the same model", hits)
	}

	lore, err := store.SearchIndex(ctx, memory.SearchQuery{
		Vector: vectors[0], Model: "fake", Kinds: []memory.Kind{memory.KindLore}, Limit: 5, MinSimilarity: 0.1,
	})
	if err != nil {
		t.Fatalf("lore search: %v", err)
	}
	if len(lore) != 1 || lore[0].Kind != memory.KindLore {
		t.Fatalf("lore hits = %+v", lore)
	}
}
