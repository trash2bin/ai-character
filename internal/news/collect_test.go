package news

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	kstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/tools"
)

// fakeStore держит источники и новости в памяти: сборщику и тулам этого хватает.
type fakeStore struct {
	sources     []Source
	states      map[string]State
	items       []Item
	used        map[string][]string
	reasons     map[string][]string
	lastSave    time.Time
	lastAttempt time.Time
	owners      map[string]string
	saveCalls   int
	// busy изображает блокировку, взятую другим процессом
	busy bool
}

func newFakeStore(sources ...Source) *fakeStore {
	return &fakeStore{
		sources: sources,
		states:  map[string]State{},
		used:    map[string][]string{},
		reasons: map[string][]string{},
		owners:  map[string]string{"conv-1": "user-1"},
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

func (f *fakeStore) RecentNews(_ context.Context, since time.Time, limit int, level Level) ([]Item, error) {
	items := make([]Item, 0, len(f.items))
	for _, item := range f.items {
		if level != "" && item.Level != level {
			continue
		}
		if item.PublishedAt.Before(since) {
			continue
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].PublishedAt.After(items[j].PublishedAt) })
	if limit > len(items) {
		limit = len(items)
	}
	return items[:limit], nil
}

func (f *fakeStore) NewsItem(_ context.Context, id int64) (Item, error) {
	for _, item := range f.items {
		if item.ID == id {
			return item, nil
		}
	}
	return Item{}, ErrNotFound
}

func (f *fakeStore) LatestNewsAttempt(_ context.Context) (time.Time, error) {
	return f.lastAttempt, nil
}

func (f *fakeStore) TryLockNewsRefresh(_ context.Context) (func(), bool, error) {
	if f.busy {
		return nil, false, nil
	}
	return func() {}, true, nil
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
		f.used[conversationID] = append(f.used[conversationID], item.Title)
		f.reasons[conversationID] = append(f.reasons[conversationID], item.Why)
	}
	return nil
}

func (f *fakeStore) ConversationNews(_ context.Context, conversationID string) ([]Used, error) {
	titles := f.used[conversationID]
	used := make([]Used, 0, len(titles))
	for _, title := range titles {
		used = append(used, Used{Title: title})
	}
	return used, nil
}

// feedServer отдаёт одну ленту и считает запросы.
func feedServer(t *testing.T, calls *atomic.Int64) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title><item>`+
			`<title>kino</title><link>https://example.ru/kino</link>`+
			`<description>кратко</description><pubDate>Fri, 06 Mar 2026 10:00:00 +0300</pubDate></item>`+
			`</channel></rss>`)
	}))
	t.Cleanup(server.Close)
	return server
}

func testCollector(store Store, now time.Time) *Collector {
	return &Collector{
		Store:    store,
		Fetcher:  NewFetcher(2*time.Second, 10),
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:      func() time.Time { return now },
		Settings: DefaultSettings(),
	}
}

func testTools(location *time.Location) ToolSettings {
	return ToolSettings{Window: 24 * time.Hour, Location: location, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// handlerOf собирает тул по имени: фабрика сортирует их, поэтому ищем по объявлению.
func handlerOf(t *testing.T, cache Cache, settings ToolSettings, ref core.SessionRef, name string) tools.Handler {
	t.Helper()
	for _, build := range NewTools(cache, settings) {
		handler := build(ref)
		if handler.Def().Name == name {
			return handler
		}
	}
	t.Fatalf("tool %s is not built", name)
	return nil
}

func TestRefreshSkipsDisabledSource(t *testing.T) {
	var calls atomic.Int64
	server := feedServer(t, &calls)
	store := newFakeStore(
		Source{ID: "on", Level: LevelCity, Language: "ru", URL: server.URL, Active: true},
		Source{ID: "off", Level: LevelCity, Language: "ru", URL: server.URL, Active: false},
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

// сбор запускает один процесс: второй видит занятую блокировку и не ходит в ленты
func TestRefreshSkipsWhenAnotherProcessHoldsTheLock(t *testing.T) {
	var calls atomic.Int64
	server := feedServer(t, &calls)
	store := newFakeStore(Source{ID: "on", Level: LevelCity, Language: "ru", URL: server.URL, Active: true})
	store.busy = true
	collector := testCollector(store, time.Now().UTC())
	result, err := collector.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if result.Sources != 0 || calls.Load() != 0 {
		t.Fatalf("sources = %d, requests = %d, want a silent skip", result.Sources, calls.Load())
	}
}

func TestRefreshKeepsGoingWhenOneSourceFails(t *testing.T) {
	var calls atomic.Int64
	good := feedServer(t, &calls)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()

	store := newFakeStore(
		Source{ID: "bad", Level: LevelCountry, Language: "ru", URL: bad.URL, Active: true},
		Source{ID: "good", Level: LevelCity, Language: "ru", URL: good.URL, Active: true},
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
	server := feedServer(t, &calls)
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(Source{ID: "on", Level: LevelCity, Language: "ru", URL: server.URL, Active: true})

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
	settings := testTools(time.UTC)
	handler := handlerOf(t, store, settings, core.SessionRef{ConversationID: "conv-1"}, readNewsName)
	raw, err := handler.Execute(context.Background(), []byte(`{"level":"city","limit":5}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	answer := string(raw)
	if !strings.Contains(answer, "Кино на Невском") || strings.Contains(answer, "Новость страны") {
		t.Fatalf("answer = %s", answer)
	}
	if !strings.Contains(answer, `"id":1`) || !strings.Contains(answer, "Фонтанка") {
		t.Fatalf("answer has no id or source: %s", answer)
	}

	// сводка помнит прочитанное: панель показывает то же, что видел персонаж
	if len(store.reasons["conv-1"]) != 1 || store.reasons["conv-1"][0] != WhyReadNews {
		t.Fatalf("reasons = %v", store.reasons["conv-1"])
	}

	// пустой кеш это не ошибка
	empty := newFakeStore()
	emptyHandler := handlerOf(t, empty, settings, core.SessionRef{}, readNewsName)
	raw, err = emptyHandler.Execute(context.Background(), []byte(`{}`))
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
	settings := testTools(time.UTC)
	handler := handlerOf(t, store, settings, core.SessionRef{}, readNewsName)
	raw, err := handler.Execute(context.Background(), []byte(`{"level":"city","limit":1}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(string(raw), "Новость города") {
		t.Fatalf("city news is lost behind country ones: %s", raw)
	}
}

func TestReadNewsRejectsBadArguments(t *testing.T) {
	store := newFakeStore()
	settings := testTools(time.UTC)
	handler := handlerOf(t, store, settings, core.SessionRef{}, readNewsName)
	for _, args := range []string{`{"level":"galaxy"}`, `{"level":"city","extra":1}`} {
		if _, err := handler.Execute(context.Background(), []byte(args)); err == nil {
			t.Fatalf("%s passed validation", args)
		}
	}
	// уровень необязателен, предел ограничен сверху
	parsed, err := ParseReadNews([]byte(`{"limit":50}`))
	if err != nil {
		t.Fatalf("level must be optional: %v", err)
	}
	if parsed.Level != "any" || parsed.Limit != MaxToolItems {
		t.Fatalf("parsed = %+v", parsed)
	}
}

func TestReadNewsItemOpensTheRecord(t *testing.T) {
	now := time.Date(2026, 3, 6, 22, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.items = []Item{{
		ID: 42, SourceID: "fontanka", SourceName: "Фонтанка", Level: LevelCity,
		Title: "Кино на Невском", Summary: "Зал вернули к весне",
		URL: "https://example.ru/42?utm_source=rss", CanonicalURL: "https://example.ru/42",
		PublishedAt: now,
	}}
	settings := testTools(time.FixedZone("MSK", 3*60*60))
	handler := handlerOf(t, store, settings, core.SessionRef{ConversationID: "conv-1"}, readOneName)
	raw, err := handler.Execute(context.Background(), []byte(`{"id":42}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	answer := string(raw)
	for _, want := range []string{"Кино на Невском", "Зал вернули к весне", "Фонтанка", "https://example.ru/42", "07.03 01:30"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("answer %s has no %q", answer, want)
		}
	}
	if strings.Contains(answer, "utm_source") {
		t.Fatalf("answer keeps tracking: %s", answer)
	}
	if len(store.reasons["conv-1"]) != 1 || store.reasons["conv-1"][0] != WhyReadOne {
		t.Fatalf("reasons = %v", store.reasons["conv-1"])
	}
}

func TestReadNewsItemRejectsUnknownID(t *testing.T) {
	store := newFakeStore()
	settings := testTools(time.UTC)
	handler := handlerOf(t, store, settings, core.SessionRef{}, readOneName)
	if _, err := handler.Execute(context.Background(), []byte(`{"id":777}`)); !errors.Is(err, ErrNoSuchNews) {
		t.Fatalf("unknown id: %v", err)
	}
	for _, args := range []string{`{}`, `{"id":0}`, `{"id":"42"}`} {
		if _, err := handler.Execute(context.Background(), []byte(args)); !errors.Is(err, ErrInvalidArgs) {
			t.Fatalf("%s: %v", args, err)
		}
	}
}

// дата в ответе тула считается по городу, а не по серверу
func TestToolDateFollowsTheCityClock(t *testing.T) {
	store := newFakeStore()
	location := time.FixedZone("MSK", 3*60*60)
	published := time.Date(2026, 3, 5, 22, 30, 0, 0, time.UTC)
	store.items = []Item{{
		ID: 5, SourceID: "fontanka", SourceName: "Фонтанка", Level: LevelCity, Title: "Новость",
		URL: "https://example.ru/5", PublishedAt: published,
	}}
	settings := testTools(location)
	settings.Window = 100000 * time.Hour
	handler := handlerOf(t, store, settings, core.SessionRef{}, readNewsName)
	raw, err := handler.Execute(context.Background(), []byte(`{"level":"city"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := published.In(location).Format("02.01 15:04")
	if !strings.Contains(string(raw), want) {
		t.Fatalf("answer %s has no city date %s", raw, want)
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
	store := newFakeStore(Source{ID: "on", Level: LevelCity, Language: "ru", URL: server.URL, Active: true})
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

// после неудачи следующая попытка ждёт RetryAfter, а не идёт на каждом ходе
func TestRetryAfterStopsHammeringDeadSources(t *testing.T) {
	var calls atomic.Int64
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer dead.Close()
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(Source{ID: "a", Level: LevelCity, Language: "ru", URL: dead.URL, Active: true})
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
