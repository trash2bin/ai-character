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
	// и в контексте его тоже нет: удаление видно со следующего хода
	prompt, err := store.FactsForPrompt(ctx, "c1", 10)
	if err != nil {
		t.Fatalf("facts for the prompt: %v", err)
	}
	if len(prompt.About) != 0 || prompt.Total != 0 {
		t.Fatalf("deleted fact is still in the context: %v, %d", prompt.About, prompt.Total)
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

// в контекст попадают факты владельца диалога, важные первыми и без чисел
func TestFactsForPromptTakesTheOwnerAndOrdersByImportance(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	writer := &memory.Writer{Store: store, CharacterID: "nina"}
	for _, fact := range []memory.WriteInput{
		{Subject: memory.SubjectUser, Property: "хобби", Value: "собирает пластинки", Importance: 2},
		{Subject: memory.SubjectUser, Property: "работа", Value: "фельдшер на скорой", Importance: 5},
		{Subject: memory.SubjectCharacter, Property: "характер", Value: "упрямая", Importance: 4},
	} {
		if _, err := writer.Write(ctx, "u1", "c1", fact); err != nil {
			t.Fatalf("write %s: %v", fact.Property, err)
		}
	}
	prompt, err := store.FactsForPrompt(ctx, "c1", 10)
	if err != nil {
		t.Fatalf("facts for the prompt: %v", err)
	}
	// счётчик и давление считают только человека, факт о персонаже идёт в отдельную секцию
	if prompt.Total != 2 || len(prompt.About) != 2 {
		t.Fatalf("about = %v, total = %d", prompt.About, prompt.Total)
	}
	if prompt.About[0] != "работа: фельдшер на скорой" || prompt.About[1] != "хобби: собирает пластинки" {
		t.Fatalf("order = %v, want the important ones first", prompt.About)
	}
	if len(prompt.Kin) != 1 || prompt.Kin[0] != "характер: упрямая" {
		t.Fatalf("kin = %v, want the fact about the character", prompt.Kin)
	}
	// лимит блока не влияет на счётчик: он показывает всё, что накопилось
	prompt, err = store.FactsForPrompt(ctx, "c1", 1)
	if err != nil {
		t.Fatalf("limited facts: %v", err)
	}
	if len(prompt.About) != 1 || prompt.Total != 2 {
		t.Fatalf("limited about = %v, total = %d", prompt.About, prompt.Total)
	}
	// чужой диалог ничего не отдаёт
	if prompt, err := store.FactsForPrompt(ctx, "c-unknown", 10); err != nil || len(prompt.About) != 0 || prompt.Total != 0 {
		t.Fatalf("unknown conversation: %v, %d, %v", prompt.About, prompt.Total, err)
	}
}

// удалить можно только факт о человеке и только свой: канон и чужие записи недоступны
func TestDeleteFactRefusesForeignSubjectsAndOwners(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	writer := &memory.Writer{Store: store, CharacterID: "nina"}
	friend, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectCharacter, Property: "характер", Value: "упрямая", Importance: 3,
	})
	if err != nil {
		t.Fatalf("write character fact: %v", err)
	}
	if err := store.DeleteFact(ctx, "u1", friend.ID); !errors.Is(err, memory.ErrNotDeletable) {
		t.Fatalf("character fact deletion error = %v", err)
	}
	// чужой человек не видит факт и не может его удалить
	if err := store.DeleteFact(ctx, "u2", friend.ID); !errors.Is(err, memory.ErrUnknownFact) {
		t.Fatalf("foreign deletion error = %v", err)
	}
	facts, err := store.ListFacts(ctx, "u1")
	if err != nil {
		t.Fatalf("list facts: %v", err)
	}
	if len(facts) != 1 || facts[0].ID != friend.ID {
		t.Fatalf("facts = %+v, want the character fact untouched", facts)
	}
}

// правка человеком: старая версия в истории, новая активна, поиск видит только новую
func TestFixFactKeepsHistoryAndReindexes(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	embedder := &memory.FakeEmbedder{Name: "fake", Width: 1536}
	indexer := &memory.Indexer{Store: store, Embedder: embedder}
	writer := &memory.Writer{Store: store, CharacterID: "nina", Index: indexer}
	written, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "работает в кино", Importance: 4,
	})
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	fixed, err := store.FixFact(ctx, "u1", written.ID, "водит трамвай", 5)
	if err != nil {
		t.Fatalf("fix: %v", err)
	}
	if fixed.Value != "водит трамвай" || fixed.Importance != 5 || fixed.ID == written.ID {
		t.Fatalf("fixed = %+v", fixed)
	}
	history, err := store.ListFactHistory(ctx, "u1", written.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 2 || history[1].Action != "superseded" || history[1].Actor != "human" {
		t.Fatalf("history = %+v", history)
	}
	// старая запись индекса погашена: поиск не должен отдавать вытесненный текст
	vector, err := embedder.Embed(ctx, []string{"работает в кино"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	hits, err := store.SearchIndex(ctx, memory.SearchQuery{
		UserID: "u1", Vector: vector[0], Model: "fake",
		Kinds: []memory.Kind{memory.KindFact}, Limit: 5, MinSimilarity: 0,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	for _, hit := range hits {
		if hit.RefID == strconv.FormatInt(written.ID, 10) {
			t.Fatalf("superseded fact is still searchable: %+v", hits)
		}
	}
	// чужой человек править не может
	if _, err := store.FixFact(ctx, "u2", fixed.ID, "врач", 3); !errors.Is(err, memory.ErrUnknownFact) {
		t.Fatalf("foreign fix error = %v", err)
	}
}

// сброс диалога убирает его текст из поиска, но память о человеке остаётся
func TestResetConversationKeepsFactsAndHidesEpisodes(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	embedder := &memory.FakeEmbedder{Name: "fake", Width: 1536}
	indexer := &memory.Indexer{Store: store, Embedder: embedder}
	writer := &memory.Writer{Store: store, CharacterID: "nina", Index: indexer}
	fact, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectUser, Property: "работа", Value: "фельдшер", Importance: 4,
	})
	if err != nil {
		t.Fatalf("write fact: %v", err)
	}
	for _, record := range []memory.Record{
		{Kind: memory.KindEpisode, RefID: "c1:1-4", UserID: "u1", Text: "личное"},
		{Kind: memory.KindSummary, RefID: "c1:9", UserID: "u1", Text: "сводка"},
	} {
		vector, err := embedder.Embed(ctx, []string{record.Text})
		if err != nil {
			t.Fatalf("embed: %v", err)
		}
		record.Embedding, record.Model, record.Dims = vector[0], "fake", 1536
		if err := store.UpsertIndexRecord(ctx, record); err != nil {
			t.Fatalf("index %s: %v", record.Kind, err)
		}
	}

	if err := store.ResetConversation(ctx, "u1", "c1"); err != nil {
		t.Fatalf("reset: %v", err)
	}

	count, err := store.CountIndexRecords(ctx, "fake")
	if err != nil {
		t.Fatalf("count records: %v", err)
	}
	if count != 1 {
		t.Fatalf("active records = %d, want only the fact record", count)
	}
	// факт пережил удаление переписки: источник обнулён, память осталась
	facts, err := store.ListFacts(ctx, "u1")
	if err != nil {
		t.Fatalf("list facts: %v", err)
	}
	if len(facts) != 1 || facts[0].ID != fact.ID {
		t.Fatalf("facts after reset = %+v", facts)
	}
	if facts[0].Source.ConversationID != "" || facts[0].Source.Seq != 0 {
		t.Fatalf("source after reset = %+v, want it cleared", facts[0].Source)
	}
}

// сводка попадает в архив поиска, а прошлая сводка того же диалога гаснет
func TestIndexSummaryReplacesThePreviousOne(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	indexer := &memory.Indexer{Store: store, Embedder: &memory.FakeEmbedder{Name: "fake", Width: 1536}}

	if err := indexer.IndexSummary(ctx, "c1", 1, "первая сводка"); err != nil {
		t.Fatalf("first summary: %v", err)
	}
	if err := indexer.IndexSummary(ctx, "c1", 2, "вторая сводка"); err != nil {
		t.Fatalf("second summary: %v", err)
	}
	refs, err := store.ListIndexRefs(ctx, memory.KindSummary, "fake")
	if err != nil {
		t.Fatalf("list refs: %v", err)
	}
	if len(refs) != 1 || refs[0] != "c1:2" {
		t.Fatalf("summary refs = %v, want only the last one", refs)
	}
}

// факт о друге читается контекстом с именем друга: иначе модель не поймёт, о ком строка
func TestFriendFactReachesTheContextWithTheName(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	snapshot := loadSeed(t)
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed character: %v", err)
	}
	store.SetCharacter(snapshot.Profile.ID)
	writer := &memory.Writer{Store: store, CharacterID: snapshot.Profile.ID}
	if _, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectFriend, SubjectRef: "marina", Property: "работа", Value: "врач в поликлинике", Importance: 3,
	}); err != nil {
		t.Fatalf("write friend fact: %v", err)
	}
	prompt, err := store.FactsForPrompt(ctx, "c1", 10)
	if err != nil {
		t.Fatalf("facts for the prompt: %v", err)
	}
	if len(prompt.Kin) != 1 || prompt.Kin[0] != "Марина Гусева: работа: врач в поликлинике" {
		t.Fatalf("kin = %v", prompt.Kin)
	}
	// в личный блок и в счётчик факт о друге не попадает
	if len(prompt.About) != 0 || prompt.Total != 0 {
		t.Fatalf("about = %v, total = %d", prompt.About, prompt.Total)
	}
}

// факт об архивном друге выпадает из контекста: канон его больше не знает
func TestArchivedFriendFactLeavesTheContext(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	snapshot := loadSeed(t)
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed character: %v", err)
	}
	store.SetCharacter(snapshot.Profile.ID)
	writer := &memory.Writer{Store: store, CharacterID: snapshot.Profile.ID}
	if _, err := writer.Write(ctx, "u1", "c1", memory.WriteInput{
		Subject: memory.SubjectFriend, SubjectRef: "marina", Property: "работа", Value: "врач в поликлинике", Importance: 3,
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := store.ArchiveFriend(ctx, snapshot.Profile.ID, "marina"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	prompt, err := store.FactsForPrompt(ctx, "c1", 10)
	if err != nil {
		t.Fatalf("facts: %v", err)
	}
	if len(prompt.Kin) != 0 {
		t.Fatalf("archived friend is still in the context: %v", prompt.Kin)
	}
}

// предпочтений в контексте не больше десяти: блок маленький, остальное остаётся в панели
func TestPreferencesInThePromptAreCapped(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	if _, err := store.pool.Exec(ctx,
		"insert into messages (conversation_id, seq, role, parts) values ('c1', 2, 'user', $1)",
		`[{"kind":"text","text":"говори короче"}]`); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	for index := 1; index <= 12; index++ {
		if _, err := store.WriteFact(ctx, memory.Fact{
			UserID: "u1", Subject: memory.SubjectUser,
			Property: "manner:" + strconv.Itoa(index), Value: "просьба " + strconv.Itoa(index),
			Importance: 3, Source: memory.Source{ConversationID: "c1", Seq: 2},
		}, 0); err != nil {
			t.Fatalf("fact %d: %v", index, err)
		}
	}
	facts, err := store.FactsForPrompt(ctx, "c1", 50)
	if err != nil {
		t.Fatalf("facts for prompt: %v", err)
	}
	if len(facts.Manner) != 10 {
		t.Fatalf("preferences = %d, want the ten-line cap", len(facts.Manner))
	}
	// предпочтения не считаются фактами о человеке
	if facts.Total != 0 || len(facts.About) != 0 {
		t.Fatalf("total = %d, about = %v, want preferences kept apart", facts.Total, facts.About)
	}
}
