// Сквозной путь новости: лента, сбор, отбор, промпт и чтение следа диалога.
package news_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/news"
	"github.com/trash2bin/ai-character/internal/pgstore"
	"github.com/trash2bin/ai-character/internal/seed"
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
	if err := store.SaveCityPlace(ctx, news.Place{ID: "avrora", Name: "Кинотеатр «Аврора», Невский проспект, 60", Kind: "work"}); err != nil {
		t.Fatalf("seed place: %v", err)
	}
	if err := store.SaveNewsSource(ctx, news.Source{
		ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity, Kind: news.KindRSS,
		Language: "ru", URL: "https://example.ru/rss", Active: true,
	}); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = io.WriteString(w, feedOf(time.Now().UTC()))
	}))
	defer server.Close()
	if err := store.SaveNewsSource(ctx, news.Source{
		ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity, Kind: news.KindRSS,
		Language: "ru", URL: server.URL, Active: true,
	}); err != nil {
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

	composer := &character.Composer{Reader: store, Writer: store, News: collector, ID: snapshot.Profile.ID, Limit: 12000}
	prompt, _, err := composer.Prompt(ctx, conversation.ID)
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for _, want := range []string{"Новости города", "старый кинотеатр", "Фонтанка", "https://example.ru/kino"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt has no %q", want)
		}
	}
	// описание приходит из ленты с разметкой и метками: в контекст они попасть не должны
	if strings.Contains(prompt, "<p>") || strings.Contains(prompt, "&lt;") || strings.Contains(prompt, "utm_source") {
		at := strings.Index(prompt, "Новости города")
		t.Fatalf("prompt carries markup or tracking: %s", prompt[max(at, 0):])
	}

	// тот же след читается клиентом: ссылка и причина отбора
	used, err := collector.Used(ctx, "e2e-user", conversation.ID)
	if err != nil {
		t.Fatalf("used: %v", err)
	}
	if len(used) != 1 || used[0].URL == "" || used[0].SourceName != "Фонтанка" {
		t.Fatalf("used = %+v", used)
	}
	if used[0].Why == "" {
		t.Fatal("news has no reason of selection")
	}
	// чужой диалог не отдаёт новости
	if _, err := collector.Used(ctx, "stranger", conversation.ID); err == nil {
		t.Fatal("stranger read the dialog news")
	}

	// модель читает кеш того же города, не ходя в сеть
	tool := news.NewTool(store, 24*time.Hour)(core.SessionRef{SessionID: "s1"})
	raw, err := tool.Execute(ctx, []byte(`{"level":"city","limit":5}`))
	if err != nil {
		t.Fatalf("read_news: %v", err)
	}
	if !strings.Contains(string(raw), "https://example.ru/kino") {
		t.Fatalf("tool answer = %s", raw)
	}
}
