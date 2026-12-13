// Тесты индексации: границы эпизодов, отказ от хвоста и идемпотентность.
package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func dialogue(count int) []Message {
	messages := make([]Message, 0, count)
	for index := 1; index <= count; index++ {
		role := "user"
		if index%2 == 0 {
			role = "assistant"
		}
		messages = append(messages, Message{Seq: int64(index), Role: role, Text: "реплика " + string(rune('0'+index))})
	}
	return messages
}

func TestEpisodesOverlapByOneMessage(t *testing.T) {
	episodes := Episodes("c1", dialogue(7), 4)
	if len(episodes) != 2 {
		t.Fatalf("episodes = %d, want two complete chunks of four", len(episodes))
	}
	if episodes[0].RefID != "c1:1-4" || episodes[1].RefID != "c1:4-7" {
		t.Fatalf("refs = %q, %q", episodes[0].RefID, episodes[1].RefID)
	}
	if !strings.Contains(episodes[1].Text, "реплика 4") {
		t.Fatalf("second chunk does not overlap: %q", episodes[1].Text)
	}
}

// хвост не индексируется: иначе каждая новая реплика переписывала бы последний эпизод
func TestEpisodesSkipTheTail(t *testing.T) {
	if episodes := Episodes("c1", dialogue(3), 4); len(episodes) != 0 {
		t.Fatalf("episodes = %d, want none while the chunk is not full", len(episodes))
	}
}

// результаты инструментов в эпизод не попадают
func TestEpisodesSkipToolMessages(t *testing.T) {
	messages := []Message{
		{Seq: 1, Role: "user", Text: "привет"},
		{Seq: 2, Role: "tool", Text: "tool result"},
		{Seq: 3, Role: "assistant", Text: "привет"},
	}
	episodes := Episodes("c1", messages, 3)
	if len(episodes) != 1 {
		t.Fatalf("episodes = %d", len(episodes))
	}
	if strings.Contains(episodes[0].Text, "tool result") {
		t.Fatalf("tool result is indexed: %q", episodes[0].Text)
	}
}

type fakeIndexStore struct {
	// owner это владелец диалога: сводка индексируется в его скоупе
	owner     string
	records   map[string]Record
	existing  map[string]string
	refs      []string
	upserts   int
	deactives int
}

func (f *fakeIndexStore) ConversationOwner(context.Context, string) (string, error) {
	return f.owner, nil
}

func newFakeIndexStore() *fakeIndexStore {
	return &fakeIndexStore{records: map[string]Record{}, existing: map[string]string{}}
}

func (f *fakeIndexStore) IndexRecordMatches(_ context.Context, kind Kind, refID, model, text string) (bool, error) {
	return f.existing[string(kind)+"/"+refID+"/"+model] == text, nil
}

func (f *fakeIndexStore) UpsertIndexRecord(_ context.Context, record Record) error {
	f.records[record.RefID] = record
	f.existing[string(record.Kind)+"/"+record.RefID+"/"+record.Model] = record.Text
	f.upserts++
	return nil
}

func (f *fakeIndexStore) DeactivateIndexRecord(_ context.Context, _ Kind, refID, _ string) error {
	f.deactives++
	delete(f.records, refID)
	return nil
}

func (f *fakeIndexStore) DeactivateIndexByPrefix(_ context.Context, kind Kind, prefix, keep string) error {
	for ref := range f.records {
		if strings.HasPrefix(ref, prefix) && ref != keep {
			delete(f.records, ref)
		}
	}
	return nil
}

func (f *fakeIndexStore) EpisodeRefs(_ context.Context, conversationID, _ string) ([]string, error) {
	refs := make([]string, 0, len(f.records))
	for ref := range f.records {
		if strings.HasPrefix(ref, conversationID+":") {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func (f *fakeIndexStore) ListIndexRefs(_ context.Context, _ Kind, _ string) ([]string, error) {
	return f.refs, nil
}

func TestReindexLoreIsIdempotent(t *testing.T) {
	store := newFakeIndexStore()
	indexer := &Indexer{Store: store, Embedder: &FakeEmbedder{Name: "fake", Width: 16}}
	documents := []Document{{RefID: "profile", Text: "Нина Ковалёва"}, {RefID: "friend:marina", Text: "Марина"}}

	if _, err := indexer.ReindexLore(context.Background(), documents); err != nil {
		t.Fatalf("first reindex: %v", err)
	}
	if store.upserts != 2 {
		t.Fatalf("upserts = %d, want two", store.upserts)
	}
	if _, err := indexer.ReindexLore(context.Background(), documents); err != nil {
		t.Fatalf("second reindex: %v", err)
	}
	if store.upserts != 2 {
		t.Fatalf("upserts = %d after the repeated run, want no new records", store.upserts)
	}
}

// изменённый источник переиндексируется, исчезнувший гасится
func TestReindexLoreUpdatesAndDeactivates(t *testing.T) {
	store := newFakeIndexStore()
	indexer := &Indexer{Store: store, Embedder: &FakeEmbedder{Name: "fake", Width: 16}}
	if _, err := indexer.ReindexLore(context.Background(), []Document{
		{RefID: "profile", Text: "Нина Ковалёва"},
		{RefID: "event:remont", Text: "Вывезли кресла"},
	}); err != nil {
		t.Fatalf("first reindex: %v", err)
	}
	store.refs = []string{"profile", "event:remont"}
	if _, err := indexer.ReindexLore(context.Background(), []Document{
		{RefID: "profile", Text: "Нина Ковалёва, помощник киномеханика"},
	}); err != nil {
		t.Fatalf("second reindex: %v", err)
	}
	if store.records["profile"].Text != "Нина Ковалёва, помощник киномеханика" {
		t.Fatalf("profile record = %+v", store.records["profile"])
	}
	if store.deactives != 1 {
		t.Fatalf("deactivated = %d, want the removed event", store.deactives)
	}
}

func TestIndexEpisodesWritesOnlyNewChunks(t *testing.T) {
	store := newFakeIndexStore()
	indexer := &Indexer{Store: store, Embedder: &FakeEmbedder{Name: "fake", Width: 16}, EpisodeSize: 4}
	written, err := indexer.IndexEpisodes(context.Background(), "u1", "c1", dialogue(7))
	if err != nil {
		t.Fatalf("index episodes: %v", err)
	}
	if written != 2 {
		t.Fatalf("written = %d, want two chunks", written)
	}
	again, err := indexer.IndexEpisodes(context.Background(), "u1", "c1", dialogue(7))
	if err != nil {
		t.Fatalf("second index: %v", err)
	}
	if again != 0 {
		t.Fatalf("written = %d on the repeated run", again)
	}
	if store.records["c1:1-4"].UserID != "u1" {
		t.Fatalf("episode record = %+v", store.records["c1:1-4"])
	}
}

func TestIndexWithoutAModelIsOff(t *testing.T) {
	indexer := &Indexer{Store: newFakeIndexStore(), Embedder: &FakeEmbedder{}}
	if _, err := indexer.ReindexLore(context.Background(), nil); !errors.Is(err, ErrSearchDisabled) {
		t.Fatalf("error = %v", err)
	}
}

// изменённые документы считаются одной пачкой: провайдер принимает список текстов
func TestReindexLoreEmbedsChangedDocumentsInOneCall(t *testing.T) {
	store := newFakeIndexStore()
	embedder := &countingEmbedder{name: "fake"}
	indexer := &Indexer{Store: store, Embedder: embedder}
	documents := []Document{
		{RefID: "profile", Text: "Нина Ковалёва"},
		{RefID: "friend:marina", Text: "Марина, напарница"},
		{RefID: "event:remont", Text: "Вывезли кресла"},
	}
	if _, err := indexer.ReindexLore(context.Background(), documents); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if embedder.calls != 1 || embedder.texts != 3 {
		t.Fatalf("embedding calls = %d for %d texts, want one call of three", embedder.calls, embedder.texts)
	}
	if _, err := indexer.ReindexLore(context.Background(), documents); err != nil {
		t.Fatalf("second reindex: %v", err)
	}
	if embedder.calls != 1 {
		t.Fatalf("embedding calls = %d on the repeated run, want no new vectors", embedder.calls)
	}
}

// правка одного события не тянет полный переиндексации: считается только его текст
func TestReindexLoreEmbedsOnlyTheChangedEvent(t *testing.T) {
	store := newFakeIndexStore()
	embedder := &countingEmbedder{name: "fake"}
	indexer := &Indexer{Store: store, Embedder: embedder}
	if _, err := indexer.ReindexLore(context.Background(), []Document{
		{RefID: "profile", Text: "Нина Ковалёва"},
		{RefID: "event:remont", Text: "Вывезли кресла"},
	}); err != nil {
		t.Fatalf("first reindex: %v", err)
	}
	if _, err := indexer.ReindexLore(context.Background(), []Document{
		{RefID: "profile", Text: "Нина Ковалёва"},
		{RefID: "event:remont", Text: "Кресла вернули в квартиру"},
	}); err != nil {
		t.Fatalf("second reindex: %v", err)
	}
	if embedder.calls != 2 || embedder.texts != 3 {
		t.Fatalf("embedding calls = %d for %d texts, want one new text", embedder.calls, embedder.texts)
	}
	if store.records["event:remont"].Text != "Кресла вернули в квартиру" {
		t.Fatalf("event record = %+v", store.records["event:remont"])
	}
}

// сводка принадлежит человеку: личный поиск находит её по владельцу диалога
func TestSummaryIsIndexedForTheOwnerOfTheConversation(t *testing.T) {
	store := newFakeIndexStore()
	store.owner = "u1"
	indexer := &Indexer{Store: store, Embedder: &FakeEmbedder{Name: "m", Width: 8}}
	if err := indexer.IndexSummary(context.Background(), "c1", 7, "жили были"); err != nil {
		t.Fatalf("index: %v", err)
	}
	record, ok := store.records["c1:7"]
	if !ok {
		t.Fatalf("record is missing: %v", store.records)
	}
	if record.UserID != "u1" {
		t.Fatalf("summary owner = %q, want u1", record.UserID)
	}
}
