// Тесты записи факта: источник, субъект, вытеснение и отказ без replaces_id.
package memory

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeFactStore struct {
	role        string
	owner       string
	found       bool
	lastSeq     int64
	friendOK    bool
	active      Fact
	activeFound bool
	byID        Fact
	byIDFound   bool
	written     []Fact
	replaced    []int64
	conflict    bool
}

func (f *fakeFactStore) MessageSource(_ context.Context, _ string, _ int64) (string, string, bool, error) {
	return f.role, f.owner, f.found, nil
}

func (f *fakeFactStore) LastUserMessage(_ context.Context, _ string) (int64, bool, error) {
	return f.lastSeq, f.lastSeq > 0, nil
}

func (f *fakeFactStore) FriendExists(_ context.Context, _, _ string) (bool, error) {
	return f.friendOK, nil
}

func (f *fakeFactStore) ActiveFact(_ context.Context, _ string, _ SubjectKind, _, _ string) (Fact, bool, error) {
	return f.active, f.activeFound, nil
}

func (f *fakeFactStore) FactByID(_ context.Context, _ string, _ int64) (Fact, bool, error) {
	return f.byID, f.byIDFound, nil
}

func (f *fakeFactStore) WriteFact(_ context.Context, fact Fact, replaces int64) (int64, error) {
	if f.conflict {
		return 0, ErrFactConflict
	}
	f.written = append(f.written, fact)
	if replaces != 0 {
		f.replaced = append(f.replaced, replaces)
	}
	return int64(len(f.written)), nil
}

func validStore() *fakeFactStore {
	return &fakeFactStore{
		role: "user", owner: "u1", found: true, lastSeq: 7, friendOK: true,
	}
}

func validInput() WriteInput {
	return WriteInput{
		Subject: SubjectUser, Property: "работа", Value: "водит трамвай", Importance: 4,
	}
}

func TestWriteAcceptsAFactWithSource(t *testing.T) {
	store := validStore()
	result, err := (&Writer{Store: store, CharacterID: "nina"}).Write(context.Background(), "u1", "c1", validInput())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if result.ID != 1 {
		t.Fatalf("id = %d", result.ID)
	}
	if len(store.written) != 1 || store.written[0].Source.Seq != 7 || store.written[0].Source.ConversationID != "c1" {
		t.Fatalf("written = %+v", store.written)
	}
}

// без названной реплики источником становится последняя реплика человека
func TestWriteFallsBackToTheLastUserMessage(t *testing.T) {
	store := validStore()
	if _, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", validInput()); err != nil {
		t.Fatalf("write: %v", err)
	}
	if store.written[0].Source.Seq != 7 {
		t.Fatalf("source = %+v", store.written[0].Source)
	}
}

func TestWriteRejectsForeignSources(t *testing.T) {
	cases := map[string]func(*fakeFactStore){
		"missing":   func(s *fakeFactStore) { s.found = false },
		"character": func(s *fakeFactStore) { s.role = "assistant" },
		"foreign":   func(s *fakeFactStore) { s.owner = "u2" },
	}
	for name, breakStore := range cases {
		t.Run(name, func(t *testing.T) {
			store := validStore()
			breakStore(store)
			if _, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", validInput()); err == nil {
				t.Fatal("fact with a bad source is accepted")
			}
			if len(store.written) != 0 {
				t.Fatalf("written = %+v", store.written)
			}
		})
	}
}

func TestWriteChecksTheFriend(t *testing.T) {
	store := validStore()
	store.friendOK = false
	input := WriteInput{Subject: SubjectFriend, SubjectRef: "oleg", Property: "работа", Value: "учитель", Importance: 2}
	if _, err := (&Writer{Store: store, CharacterID: "nina"}).Write(context.Background(), "u1", "c1", input); !errors.Is(err, ErrUnknownFriend) {
		t.Fatalf("error = %v, want an unknown friend", err)
	}
}

func TestWriteRejectsAFriendWithoutARef(t *testing.T) {
	store := validStore()
	input := WriteInput{Subject: SubjectFriend, Property: "работа", Value: "учитель", Importance: 2}
	if _, err := (&Writer{Store: store, CharacterID: "nina"}).Write(context.Background(), "u1", "c1", input); err == nil {
		t.Fatal("friend without a reference is accepted")
	}
}

// конфликт без replaces_id отклоняется с подсказкой, а с replaces_id проходит
func TestWriteRequiresReplacesOnConflict(t *testing.T) {
	store := validStore()
	store.activeFound = true
	store.active = Fact{ID: 3, Subject: SubjectUser, Property: "работа", Value: "работает в кино"}

	_, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", validInput())
	if !errors.Is(err, ErrFactConflict) {
		t.Fatalf("error = %v, want a conflict", err)
	}
	if len(store.written) != 0 {
		t.Fatal("conflicting fact was written")
	}

	store.byIDFound = true
	// вытеснять можно только тот же факт: субъект, ссылка и свойство совпадают
	store.byID = Fact{ID: 3, Subject: SubjectUser, Property: "работа", Status: FactActive}
	input := validInput()
	input.Replaces = 3
	result, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", input)
	if err != nil {
		t.Fatalf("write with replaces: %v", err)
	}
	if result.Superseded != 3 || len(store.replaced) != 1 || store.replaced[0] != 3 {
		t.Fatalf("result = %+v, replaced = %v", result, store.replaced)
	}
}

func TestWriteRejectsReplacingAForeignOrStaleFact(t *testing.T) {
	store := validStore()
	store.byIDFound = true
	store.byID = Fact{ID: 3, Status: FactSuperseded}
	input := validInput()
	input.Replaces = 3
	if _, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", input); !errors.Is(err, ErrUnknownFact) {
		t.Fatalf("error = %v, want an unknown fact", err)
	}
}

func TestWriteValidatesImportanceAndText(t *testing.T) {
	store := validStore()
	cases := map[string]WriteInput{
		"importance": {Subject: SubjectUser, Property: "работа", Value: "водит трамвай", Importance: 9},
		"property":   {Subject: SubjectUser, Property: " ", Value: "водит трамвай", Importance: 3},
		"value":      {Subject: SubjectUser, Property: "работа", Value: "", Importance: 3},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", input); err == nil {
				t.Fatalf("%s outside the rules is accepted", name)
			}
		})
	}
}

// поиск без модели выключен: подставной провайдер эмбеддингов отвечает, реальный молчит
func TestSearchIsOffWithoutAModel(t *testing.T) {
	searcher := &Searcher{Store: &fakeSearchStore{}, Embedder: &FakeEmbedder{}}
	if _, err := searcher.Search(context.Background(), "u1", nil, "кофе", 0); !errors.Is(err, ErrSearchDisabled) {
		t.Fatalf("error = %v, want the search to be off", err)
	}
}

type fakeSearchStore struct {
	query SearchQuery
	hits  []Hit
}

func (f *fakeSearchStore) SearchIndex(_ context.Context, query SearchQuery) ([]Hit, error) {
	f.query = query
	return f.hits, nil
}

func TestSearchScopesByUserAndThreshold(t *testing.T) {
	store := &fakeSearchStore{hits: []Hit{{Kind: KindFact, RefID: "1", Text: "любит кофе"}}}
	searcher := &Searcher{
		Store: store, Embedder: &FakeEmbedder{Name: "fake", Width: 32},
		DefaultLimit: 5, MinSimilarity: 0.4,
	}
	hits, err := searcher.Search(context.Background(), "u1", []Kind{KindFact}, "кофе", 0)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits = %v", hits)
	}
	if store.query.UserID != "u1" || store.query.Limit != 5 || store.query.MinSimilarity != 0.4 || store.query.Model != "fake" {
		t.Fatalf("query = %+v", store.query)
	}
	if len(store.query.Kinds) != 1 || store.query.Kinds[0] != KindFact {
		t.Fatalf("kinds = %v", store.query.Kinds)
	}
}

func TestSearchRequiresAQuery(t *testing.T) {
	searcher := &Searcher{Store: &fakeSearchStore{}, Embedder: &FakeEmbedder{Name: "fake", Width: 8}}
	if _, err := searcher.Search(context.Background(), "u1", nil, "  ", 3); err == nil {
		t.Fatal("empty query is accepted")
	}
}

// правка человеком идёт через сервис: новая версия попадает в индекс
func TestServiceIndexesTheFixedFact(t *testing.T) {
	store := &fakeFixStore{}
	index := &recordingIndex{}
	service := &Service{Store: store, Index: index}

	fact, err := service.FixFact(context.Background(), "u1", 7, "водит трамвай", 5)
	if err != nil {
		t.Fatalf("fix: %v", err)
	}
	if fact.Value != "водит трамвай" || fact.ID != 8 {
		t.Fatalf("fact = %+v", fact)
	}
	if len(index.texts) != 1 || index.texts[0] != "работа: водит трамвай" {
		t.Fatalf("indexed = %v", index.texts)
	}
	// отказ хранилища не доходит до индекса
	store.err = ErrNotDeletable
	if _, err := service.FixFact(context.Background(), "u1", 7, "врач", 3); !errors.Is(err, ErrNotDeletable) {
		t.Fatalf("error = %v", err)
	}
	if len(index.texts) != 1 {
		t.Fatalf("indexed after refusal = %v", index.texts)
	}
}

type recordingIndex struct {
	texts []string
}

func (r *recordingIndex) IndexFact(_ context.Context, _ string, _ int64, text string) error {
	r.texts = append(r.texts, text)
	return nil
}

type fakeFixStore struct {
	err error
}

func (f *fakeFixStore) ListFacts(context.Context, string) ([]Fact, error) { return nil, f.err }

func (f *fakeFixStore) CountActiveFacts(context.Context, string) (int, error) { return 0, f.err }

func (f *fakeFixStore) ListFactHistory(context.Context, string, int64) ([]FactEvent, error) {
	return nil, f.err
}

func (f *fakeFixStore) FixFact(_ context.Context, _ string, id int64, value string, importance int) (Fact, error) {
	if f.err != nil {
		return Fact{}, f.err
	}
	return Fact{ID: id + 1, Property: "работа", Value: value, Importance: importance}, nil
}

func (f *fakeFixStore) DeleteFact(context.Context, string, int64) error { return f.err }

// вытеснить чужое свойство нельзя: иначе модель снесёт лор или другой факт
func TestWriteRefusesToReplaceAnotherProperty(t *testing.T) {
	store := validStore()
	store.byIDFound = true
	store.byID = Fact{ID: 4, Subject: SubjectCharacter, Property: "характер", Status: FactActive}
	input := validInput()
	input.Replaces = 4

	if _, err := (&Writer{Store: store}).Write(context.Background(), "u1", "c1", input); !errors.Is(err, ErrFactConflict) {
		t.Fatalf("error = %v, want a conflict", err)
	}
	if len(store.replaced) != 0 {
		t.Fatalf("replaced = %v", store.replaced)
	}
}

type deadlineIndex struct {
	budget time.Duration
}

func (d *deadlineIndex) IndexFact(ctx context.Context, _ string, _ int64, _ string) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		return errors.New("index without a deadline")
	}
	d.budget = time.Until(deadline)
	return nil
}

// индексация идёт внутри тула: её бюджет короче таймаута вызова, иначе медленный провайдер гасит тул
func TestFactIndexingFitsTheToolBudget(t *testing.T) {
	index := &deadlineIndex{}
	writer := &Writer{Store: validStore(), CharacterID: "nina", Index: index}
	if _, err := writer.Write(context.Background(), "u1", "c1", WriteInput{
		Subject: SubjectUser, Property: "работа", Value: "фельдшер", Importance: 4,
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if index.budget <= 0 || index.budget > factIndexBudget {
		t.Fatalf("index budget = %v, want up to %v", index.budget, factIndexBudget)
	}
}
