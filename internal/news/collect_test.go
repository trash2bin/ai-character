package news

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	kstore "github.com/trash2bin/agentygo/store"
)

// fakeStore держит источники и новости в памяти: сборщику этого хватает.
type fakeStore struct {
	sources     []Source
	states      map[string]State
	items       []Item
	used        map[string][]int64
	vocab       Vocabulary
	lastSave    time.Time
	lastAttempt time.Time
	owners      map[string]string
	saveCalls   int
}

func newFakeStore(sources ...Source) *fakeStore {
	return &fakeStore{
		sources: sources,
		states:  map[string]State{},
		used:    map[string][]int64{},
		owners:  map[string]string{"conv-1": "user-1"},
		vocab: Vocabulary{
			Places: map[string][]string{"avrora": {"Невский проспект"}},
			Topics: map[string][]string{"cinema": {"кинотеатр", "кино"}},
		},
	}
}

func (f *fakeStore) NewsSources(_ context.Context, onlyActive bool) ([]Source, error) {
	if !onlyActive {
		return f.sources, nil
	}
	active := make([]Source, 0, len(f.sources))
	for _, source := range f.sources {
		if source.Active {
			active = append(active, source)
		}
	}
	return active, nil
}

func (f *fakeStore) NewsSourceState(_ context.Context, sourceID string) (State, error) {
	state := f.states[sourceID]
	state.SourceID = sourceID
	return state, nil
}

func (f *fakeStore) SaveNewsSourceState(_ context.Context, state State) error {
	f.states[state.SourceID] = state
	return nil
}

func (f *fakeStore) LatestNewsSuccess(_ context.Context) (time.Time, error) {
	return f.lastSave, nil
}

func (f *fakeStore) SaveNews(_ context.Context, items []Item) (int, error) {
	f.saveCalls++
	f.items = append(f.items, items...)
	return len(items), nil
}

func (f *fakeStore) RecentNews(_ context.Context, _ time.Time, limit int, level Level) ([]Item, error) {
	items := make([]Item, 0, len(f.items))
	for _, item := range f.items {
		if level != "" && item.Level != level {
			continue
		}
		items = append(items, item)
	}
	if limit > len(items) {
		limit = len(items)
	}
	return items[:limit], nil
}

func (f *fakeStore) LatestNewsAttempt(_ context.Context) (time.Time, error) {
	return f.lastAttempt, nil
}

func (f *fakeStore) ConversationOwner(_ context.Context, conversationID string) (string, error) {
	owner, ok := f.owners[conversationID]
	if !ok {
		return "", kstore.ErrNotFound
	}
	return owner, nil
}

func (f *fakeStore) SaveConversationNews(_ context.Context, conversationID string, selected []Selected) error {
	for _, item := range selected {
		f.used[conversationID] = append(f.used[conversationID], item.ID)
	}
	return nil
}

func (f *fakeStore) ConversationNews(_ context.Context, conversationID string) ([]Used, error) {
	ids := f.used[conversationID]
	used := make([]Used, 0, len(ids))
	for _, item := range f.items {
		for _, id := range ids {
			if item.ID == id {
				used = append(used, Used{ID: item.ID, Title: item.Title, URL: item.URL, SourceName: item.SourceName})
			}
		}
	}
	return used, nil
}

func (f *fakeStore) Vocabulary(_ context.Context) (Vocabulary, error) { return f.vocab, nil }

// feedServer отдаёт одну ленту и считает запросы.
func feedServer(t *testing.T, title string, calls *atomic.Int64) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title><item>`+
			`<title>`+title+`</title><link>https://example.ru/`+title+`</link>`+
			`<description>кратко</description><pubDate>Fri, 06 Mar 2026 10:00:00 +0300</pubDate></item>`+
			`</channel></rss>`)
	}))
	t.Cleanup(server.Close)
	return server
}

func testCollector(store Store, now time.Time) *Collector {
	settings := DefaultSettings()
	return &Collector{
		Store:    store,
		Fetcher:  NewFetcher(2*time.Second, 10),
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:      func() time.Time { return now },
		Settings: settings,
	}
}

func TestRefreshSkipsDisabledSource(t *testing.T) {
	var calls atomic.Int64
	server := feedServer(t, "kino", &calls)
	store := newFakeStore(
		Source{ID: "on", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: server.URL, Active: true},
		Source{ID: "off", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: server.URL, Active: false},
	)
	collector := testCollector(store, time.Now().UTC())
	result, err := collector.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if result.Sources != 1 || calls.Load() != 1 {
		t.Fatalf("sources = %d, requests = %d, want only the active one", result.Sources, calls.Load())
	}
	if _, ok := store.states["off"]; ok {
		t.Fatal("disabled source got a state")
	}
}

func TestRefreshKeepsGoingWhenOneSourceFails(t *testing.T) {
	var calls atomic.Int64
	good := feedServer(t, "kino", &calls)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()

	store := newFakeStore(
		Source{ID: "bad", Level: LevelCountry, Kind: KindRSS, Language: "ru", URL: bad.URL, Active: true},
		Source{ID: "good", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: good.URL, Active: true},
	)
	collector := testCollector(store, time.Now().UTC())
	result, err := collector.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(result.Failed) != 1 || result.Failed[0].Source != "bad" {
		t.Fatalf("failed = %+v", result.Failed)
	}
	if len(store.items) != 1 {
		t.Fatalf("items = %d, want the good source saved", len(store.items))
	}
	if store.states["bad"].LastError == "" || store.states["good"].LastError != "" {
		t.Fatalf("states = %+v", store.states)
	}
	if store.states["good"].LastSuccessAt.IsZero() {
		t.Fatal("successful source has no success time")
	}
}

func TestMaybeRefreshRespectsFreshness(t *testing.T) {
	var calls atomic.Int64
	server := feedServer(t, "kino", &calls)
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(Source{ID: "on", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: server.URL, Active: true})

	// данные свежие: внешних запросов нет
	store.lastSave = now.Add(-time.Minute)
	collector := testCollector(store, now)
	collector.MaybeRefresh(context.Background())
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("fresh news triggered %d requests", calls.Load())
	}

	// данные устарели: запрос есть
	store.lastSave = now.Add(-2 * time.Hour)
	collector.MaybeRefresh(context.Background())
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if calls.Load() == 0 {
		t.Fatal("stale news did not trigger a refresh")
	}
}

func TestNewsLinesCarrySourceAndLink(t *testing.T) {
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.items = []Item{{
		ID: 7, SourceID: "fontanka", SourceName: "Фонтанка", Level: LevelCity,
		Title: "На Невском открыли старый кинотеатр", Summary: "Зал обещают вернуть к весне",
		URL: "https://example.ru/a", CanonicalURL: "https://example.ru/a", PublishedAt: now.Add(-time.Hour),
	}}
	collector := testCollector(store, now)
	lines, err := collector.NewsLines(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("lines: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("lines = %v", lines)
	}
	for _, want := range []string{"кинотеатр", "Фонтанка", "https://example.ru/a"} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("line %q has no %q", lines[0], want)
		}
	}
	// новость запомнена за диалогом: фронт покажет источник
	if len(store.used["conv-1"]) != 1 || store.used["conv-1"][0] != 7 {
		t.Fatalf("used = %v", store.used["conv-1"])
	}
}

func TestEmptyCacheGivesNoLines(t *testing.T) {
	collector := testCollector(newFakeStore(), time.Now().UTC())
	lines, err := collector.NewsLines(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("lines: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("lines = %v", lines)
	}
}

func TestReadNewsToolServesTheCache(t *testing.T) {
	now := time.Now().UTC()
	store := newFakeStore()
	store.items = []Item{
		{
			ID: 1, SourceID: "fontanka", SourceName: "Фонтанка", Level: LevelCity,
			Title: "Кино на Невском", Summary: "коротко", URL: "https://example.ru/1", PublishedAt: now,
		},
		{
			ID: 2, SourceID: "tass", SourceName: "ТАСС", Level: LevelCountry,
			Title: "Новость страны", Summary: "коротко", URL: "https://example.ru/2", PublishedAt: now,
		},
	}
	handler := NewTool(store, 24*time.Hour)(stubRef())
	raw, err := handler.Execute(context.Background(), []byte(`{"level":"city","limit":5}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	answer := string(raw)
	if !strings.Contains(answer, "Кино на Невском") || strings.Contains(answer, "Новость страны") {
		t.Fatalf("answer = %s", answer)
	}
	if !strings.Contains(answer, "https://example.ru/1") || !strings.Contains(answer, "Фонтанка") {
		t.Fatalf("answer has no link or source: %s", answer)
	}

	// пустой кеш это не ошибка
	empty := NewTool(newFakeStore(), time.Hour)(stubRef())
	raw, err = empty.Execute(context.Background(), []byte(`{"level":"any"}`))
	if err != nil {
		t.Fatalf("empty cache: %v", err)
	}
	if !strings.Contains(string(raw), `"count":0`) {
		t.Fatalf("answer = %s", raw)
	}
}

// уровень фильтруется до лимита: чужие новости не должны вытеснять нужные
func TestReadNewsFiltersLevelBeforeTheLimit(t *testing.T) {
	now := time.Now().UTC()
	store := newFakeStore()
	for i := 0; i < 5; i++ {
		store.items = append(store.items, Item{
			ID: int64(i + 1), SourceID: "tass", SourceName: "ТАСС", Level: LevelCountry,
			Title: "Новость страны", URL: "https://example.ru/c" + string(rune('a'+i)), PublishedAt: now,
		})
	}
	store.items = append(store.items, Item{
		ID: 99, SourceID: "fontanka", SourceName: "Фонтанка", Level: LevelCity,
		Title: "Новость города", URL: "https://example.ru/city", PublishedAt: now.Add(-time.Hour),
	})
	handler := NewTool(store, 24*time.Hour)(stubRef())
	raw, err := handler.Execute(context.Background(), []byte(`{"level":"city","limit":1}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(string(raw), "Новость города") {
		t.Fatalf("city news is lost behind country ones: %s", raw)
	}
}

func TestReadNewsRejectsBadArguments(t *testing.T) {
	handler := NewTool(newFakeStore(), time.Hour)(stubRef())
	for _, args := range []string{`{"level":"galaxy"}`, `{"level":"city","extra":1}`, `{}`} {
		if _, err := handler.Execute(context.Background(), []byte(args)); err == nil {
			t.Fatalf("%s passed validation", args)
		}
	}
	if _, err := ParseReadNews([]byte(`{"level":"any","limit":50}`)); err != nil {
		t.Fatalf("limit must be clamped: %v", err)
	}
}

func TestUsedRefusesAnotherUsersConversation(t *testing.T) {
	store := newFakeStore()
	store.items = []Item{{ID: 1, Title: "Кино", URL: "https://example.ru/1", PublishedAt: time.Now().UTC()}}
	store.used["conv-1"] = []int64{1}
	collector := testCollector(store, time.Now().UTC())
	if _, err := collector.Used(context.Background(), "user-2", "conv-1"); !errors.Is(err, kstore.ErrNotFound) {
		t.Fatalf("stranger got the news: %v", err)
	}
	used, err := collector.Used(context.Background(), "user-1", "conv-1")
	if err != nil || len(used) != 1 {
		t.Fatalf("owner read: %v, %d items", err, len(used))
	}
	if _, err := collector.Used(context.Background(), "user-1", "missing"); !errors.Is(err, kstore.ErrNotFound) {
		t.Fatalf("missing conversation: %v", err)
	}
}

// фоновое обновление не запускается дважды, даже если ходы пришли одновременно
func TestMaybeRefreshRunsOnce(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><rss version="2.0"><channel></channel></rss>`)
	}))
	defer server.Close()
	store := newFakeStore(Source{ID: "on", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: server.URL, Active: true})
	collector := testCollector(store, time.Now().UTC())
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			collector.MaybeRefresh(context.Background())
		}()
	}
	wg.Wait()
	time.Sleep(300 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want a single refresh", calls.Load())
	}
}

func stubRef() core.SessionRef {
	return core.SessionRef{SessionID: "sess"}
}

// все источники лежат: переписка продолжается без блока новостей
func TestAllSourcesDownLeaveTheDialogWithoutNews(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer dead.Close()
	store := newFakeStore(
		Source{ID: "a", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: dead.URL, Active: true},
		Source{ID: "b", Level: LevelCountry, Kind: KindRSS, Language: "ru", URL: dead.URL, Active: true},
	)
	collector := testCollector(store, time.Now().UTC())
	result, err := collector.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(result.Failed) != 2 || result.Saved != 0 {
		t.Fatalf("result = %+v", result)
	}
	if len(store.items) != 0 {
		t.Fatalf("items = %d, want nothing from dead sources", len(store.items))
	}
	lines, err := collector.NewsLines(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("lines: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("lines = %v", lines)
	}
}

// после неудачи следующая попытка ждёт RetryAfter, а не идёт на каждом ходе
func TestRetryAfterStopsHammeringDeadSources(t *testing.T) {
	var calls atomic.Int64
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer dead.Close()
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(Source{ID: "a", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: dead.URL, Active: true})
	collector := testCollector(store, now)
	if _, err := collector.Refresh(context.Background()); err != nil {
		t.Fatalf("first refresh: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests = %d", calls.Load())
	}
	// попытка была только что: второй заход не должен трогать сеть
	store.lastAttempt = now.Add(-time.Minute)
	collector.MaybeRefresh(context.Background())
	time.Sleep(150 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("retry came too early: %d requests", calls.Load())
	}
	// прошло больше RetryAfter: попытка повторяется
	store.lastAttempt = now.Add(-2 * collector.RetryAfter)
	collector.MaybeRefresh(context.Background())
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("requests = %d, want a retry after the pause", calls.Load())
	}
}
