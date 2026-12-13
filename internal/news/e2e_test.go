// Сквозной путь новости: лента, сбор, отбор, промпт и чтение следа диалога.
package news_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/news"
	"github.com/trash2bin/ai-character/internal/pgstore"
	"github.com/trash2bin/ai-character/internal/seed"
	"github.com/trash2bin/ai-character/internal/tools"
)

// канон берётся из черновика: тест проверяет путь, а не выдуманные данные
func loadSeed(t *testing.T) character.Snapshot {
	t.Helper()
	snapshot, err := seed.LoadCharacter("../../docs/seed/character.yaml", "../../docs/seed/topics.yaml")
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	return snapshot
}

// лента отдаёт свежую дату: окно отбора считается от текущего времени
func feedOf(now time.Time) string {
	return `<?xml version="1.0"?><rss version="2.0"><channel><title>Фонтанка</title>
<item><title>В Петербурге открыли старый кинотеатр на Невском</title>
<link>https://example.ru/kino?utm_source=rss</link>
<description>&lt;p&gt;Зал обещают вернуть к весне&lt;/p&gt;</description>
<pubDate>` + now.Format(time.RFC1123Z) + `</pubDate></item>
<item><title>Новость без ссылки</title><description>её не должно быть в базе</description></item>
</channel></rss>`
}

func TestNewsReachThePromptAndTheClient(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	store := pgstore.New(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), core.Budget{}, core.Budget{})

	snapshot := loadSeed(t)
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed character: %v", err)
	}
	store.SetCharacter(snapshot.Profile.ID)
	if err := store.SaveCity(ctx, city.Profile{
		Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru",
	}); err != nil {
		t.Fatalf("seed city: %v", err)
	}
	if err := store.SaveCityPlace(ctx, city.Place{ID: "avrora", Name: "Кинотеатр «Аврора», Невский проспект, 60", Kind: "work"}, "spb"); err != nil {
		t.Fatalf("seed place: %v", err)
	}
	if err := store.SaveNewsSource(ctx, news.Source{
		ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity,
		Language: "ru", URL: "https://example.ru/rss", Active: true,
	}, "spb"); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = io.WriteString(w, feedOf(time.Now().UTC()))
	}))
	defer server.Close()
	if err := store.SaveNewsSource(ctx, news.Source{
		ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity,
		Language: "ru", URL: server.URL, Active: true,
	}, "spb"); err != nil {
		t.Fatalf("point source at the stub: %v", err)
	}

	settings := news.DefaultSettings()
	collector := &news.Collector{
		Store:    store,
		Fetcher:  news.NewFetcher(2*time.Second, 10),
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Settings: settings,
	}
	result, err := collector.Refresh(ctx)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if result.Saved != 1 {
		t.Fatalf("saved = %d, want the one item with a link", result.Saved)
	}

	conversation := core.Conversation{ID: "e2e-news", UserID: "e2e-user"}
	if err := store.CreateConversation(ctx, conversation); err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	// блок новостей в промпт не вставляется: модель решает сама, что открыть
	composer := &character.Composer{Reader: store, Writer: store, ID: snapshot.Profile.ID, Limit: 12000}
	prompt, _, err := composer.Prompt(ctx, conversation.ID)
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if strings.Contains(prompt, "Новости города и страны") || strings.Contains(prompt, "старый кинотеатр") {
		t.Fatalf("news reached the prompt without a tool call: %s", prompt)
	}

	// чужой диалог не отдаёт новости
	if _, err := collector.Used(ctx, "stranger", conversation.ID); err == nil {
		t.Fatal("stranger read the dialog news")
	}

	// модель читает кеш того же города, не ходя в сеть: сначала сводка, потом запись
	tools := news.NewTools(store, news.ToolSettings{Window: 24 * time.Hour})
	ref := core.SessionRef{SessionID: "s1", ConversationID: conversation.ID}
	summary, err := handlerNamed(t, tools, ref, "read_news").Execute(ctx, []byte(`{"level":"city","limit":5}`))
	if err != nil {
		t.Fatalf("read_news: %v", err)
	}
	if !strings.Contains(string(summary), "старый кинотеатр") {
		t.Fatalf("tool answer = %s", summary)
	}
	item, err := handlerNamed(t, tools, ref, "read_news_item").Execute(ctx, []byte(`{"id":1}`))
	if err != nil {
		t.Fatalf("read_news_item: %v", err)
	}
	if !strings.Contains(string(item), "https://example.ru/kino") || !strings.Contains(string(item), "Зал обещают вернуть") {
		t.Fatalf("item answer = %s", item)
	}
	// прочитанное инструментом остаётся следом: панель показывает путь новости
	used, err := collector.Used(ctx, "e2e-user", conversation.ID)
	if err != nil {
		t.Fatalf("used after reading: %v", err)
	}
	if len(used) != 1 || used[0].Why != news.WhyReadNews {
		t.Fatalf("used = %+v", used)
	}
	if used[0].URL == "" || used[0].SourceName != "Фонтанка" {
		t.Fatalf("used = %+v", used[0])
	}

	// вторая новость тоже попадает в след, но своей причиной
	older := news.Item{
		SourceID: "fontanka", Title: "Старая новость", Summary: "её не было в контексте",
		URL: "https://example.ru/old", CanonicalURL: "https://example.ru/old", Language: "ru",
		Level: news.LevelCity, PublishedAt: time.Now().UTC().Add(-60 * time.Hour),
	}
	if _, err := store.SaveNews(ctx, []news.Item{older}); err != nil {
		t.Fatalf("save older news: %v", err)
	}
	byTitle, err := store.RecentNews(ctx, time.Now().UTC().Add(-72*time.Hour), 5, news.LevelCity)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	var olderID int64
	for _, found := range byTitle {
		if found.CanonicalURL == older.URL {
			olderID = found.ID
		}
	}
	if olderID == 0 {
		t.Fatal("older news is not in the cache")
	}
	if _, err := handlerNamed(t, tools, ref, "read_news_item").Execute(ctx, []byte(`{"id":`+strconv.FormatInt(olderID, 10)+`}`)); err != nil {
		t.Fatalf("read older news: %v", err)
	}
	used, err = collector.Used(ctx, "e2e-user", conversation.ID)
	if err != nil {
		t.Fatalf("used after the second reading: %v", err)
	}
	if len(used) != 2 || used[0].Why != news.WhyReadOne && used[1].Why != news.WhyReadOne {
		t.Fatalf("used = %+v", used)
	}
}

// handlerNamed достаёт тул по имени: фабрика собирает оба.
func handlerNamed(t *testing.T, builders []tools.Builder, ref core.SessionRef, name string) tools.Handler {
	t.Helper()
	for _, build := range builders {
		handler := build(ref)
		if handler.Def().Name == name {
			return handler
		}
	}
	t.Fatalf("tool %s is not built", name)
	return nil
}
