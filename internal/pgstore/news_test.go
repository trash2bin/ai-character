// Интеграционные тесты новостей: дедупликация, состояние источников и след в диалоге.
package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/news"
)

func newsItem(sourceID, canonical string) news.Item {
	return news.Item{
		SourceID:     sourceID,
		Title:        "На Невском открыли старый кинотеатр",
		Summary:      "Зал обещают вернуть к весне",
		URL:          canonical + "?utm_source=rss",
		CanonicalURL: canonical,
		Language:     "ru",
		Level:        news.LevelCity,
		PublishedAt:  time.Now().UTC().Add(-time.Hour),
	}
}

func seededNews(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	seedCity(t, s)
	for _, source := range []news.Source{
		{ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity, Language: "ru", URL: "https://example.ru/a.rss", Active: true},
		{ID: "tass", Name: "ТАСС", Level: news.LevelCountry, Language: "ru", URL: "https://example.ru/b.rss", Active: false},
	} {
		if err := s.SaveNewsSource(ctx, source, "spb"); err != nil {
			t.Fatalf("save source %s: %v", source.ID, err)
		}
	}
	if err := s.SaveCityPlace(ctx, city.Place{ID: "avrora", Name: "Кинотеатр «Аврора»", Kind: "work", District: "centralny"}, "spb"); err != nil {
		t.Fatalf("save place: %v", err)
	}
}

func TestOnlyActiveSourcesArePolled(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	active, err := store.NewsSources(ctx, true)
	if err != nil {
		t.Fatalf("active sources: %v", err)
	}
	if len(active) != 1 || active[0].ID != "fontanka" || active[0].Name != "Фонтанка" {
		t.Fatalf("active = %+v", active)
	}
	all, err := store.NewsSources(ctx, false)
	if err != nil {
		t.Fatalf("all sources: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("all = %d, want both sources for the admin view", len(all))
	}
}

func TestSameNewsFromTwoSourcesIsStoredOnce(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	canonical := "https://example.ru/news/1"
	saved, err := store.SaveNews(ctx, []news.Item{newsItem("fontanka", canonical)})
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	if saved != 1 {
		t.Fatalf("saved = %d, want one row", saved)
	}
	// повторный сбор и второй источник с той же ссылкой не создают копий
	again, err := store.SaveNews(ctx, []news.Item{newsItem("fontanka", canonical), newsItem("tass", canonical)})
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if again != 0 {
		t.Fatalf("saved %d duplicates", again)
	}
	items, err := store.RecentNews(ctx, time.Now().UTC().Add(-24*time.Hour), 10, "")
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(items) != 1 || items[0].SourceID != "fontanka" {
		t.Fatalf("items = %+v", items)
	}
	if items[0].SourceName != "Фонтанка" {
		t.Fatalf("source name = %q", items[0].SourceName)
	}
}

func TestSourceStateRemembersFailureAndSuccess(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	attempt := time.Now().UTC().Truncate(time.Second)
	// первый сбор успешен, следующий упал: время удачи остаётся, ошибка видна
	if err := store.SaveNewsSourceState(ctx, news.State{
		SourceID: "fontanka", LastAttemptAt: attempt, LastSuccessAt: attempt,
	}); err != nil {
		t.Fatalf("save success: %v", err)
	}
	if err := store.SaveNewsSourceState(ctx, news.State{
		SourceID: "fontanka", LastAttemptAt: attempt.Add(time.Minute), LastError: "timeout",
	}); err != nil {
		t.Fatalf("save failure: %v", err)
	}
	state, err := store.NewsSourceState(ctx, "fontanka")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if state.LastError != "timeout" || state.LastSuccessAt.IsZero() {
		t.Fatalf("state = %+v", state)
	}
	// успех чистит ошибку и запоминает время, а последняя удача остаётся
	if err := store.SaveNewsSourceState(ctx, news.State{SourceID: "fontanka", LastAttemptAt: attempt.Add(time.Minute), LastSuccessAt: attempt.Add(time.Minute)}); err != nil {
		t.Fatalf("save success: %v", err)
	}
	state, err = store.NewsSourceState(ctx, "fontanka")
	if err != nil {
		t.Fatalf("load again: %v", err)
	}
	if state.LastError != "" || state.LastSuccessAt.IsZero() {
		t.Fatalf("state = %+v", state)
	}
	latest, err := store.LatestNewsSuccess(ctx)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if latest.IsZero() {
		t.Fatal("latest success is zero")
	}
}

func TestRecentNewsFiltersByLevel(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	city := newsItem("fontanka", "https://example.ru/city")
	country := newsItem("fontanka", "https://example.ru/country")
	country.Level = news.LevelCountry
	if _, err := store.SaveNews(ctx, []news.Item{city, country}); err != nil {
		t.Fatalf("save news: %v", err)
	}
	since := time.Now().UTC().Add(-24 * time.Hour)
	cityOnly, err := store.RecentNews(ctx, since, 10, news.LevelCity)
	if err != nil {
		t.Fatalf("city news: %v", err)
	}
	if len(cityOnly) != 1 || cityOnly[0].Level != news.LevelCity {
		t.Fatalf("city news = %+v", cityOnly)
	}
	anyLevel, err := store.RecentNews(ctx, since, 10, "")
	if err != nil {
		t.Fatalf("any level: %v", err)
	}
	if len(anyLevel) != 2 {
		t.Fatalf("any level = %d, want both", len(anyLevel))
	}
}

func TestConversationNewsKeepSourceAndLink(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	conversation := core.Conversation{ID: "news-conv", UserID: "news-user"}
	if err := store.CreateConversation(ctx, conversation); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if _, err := store.SaveNews(ctx, []news.Item{newsItem("fontanka", "https://example.ru/news/7")}); err != nil {
		t.Fatalf("save news: %v", err)
	}
	items, err := store.RecentNews(ctx, time.Now().UTC().Add(-24*time.Hour), 5, "")
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	selected := []news.Selected{{Item: items[0], Why: news.WhyReadNews}}
	if err := store.SaveConversationNews(ctx, conversation.ID, selected); err != nil {
		t.Fatalf("save used: %v", err)
	}
	// повтор не создаёт второй записи
	if err := store.SaveConversationNews(ctx, conversation.ID, selected); err != nil {
		t.Fatalf("save used again: %v", err)
	}
	used, err := store.ConversationNews(ctx, conversation.ID)
	if err != nil {
		t.Fatalf("used: %v", err)
	}
	if len(used) != 1 {
		t.Fatalf("used = %+v", used)
	}
	// клиент получает ссылку без меток слежения
	if used[0].URL != "https://example.ru/news/7" || used[0].SourceName != "Фонтанка" {
		t.Fatalf("used = %+v", used[0])
	}
	// причина отбора хранится вместе со следом: по ней видно, почему новость в контексте
	if used[0].Why != news.WhyReadNews {
		t.Fatalf("why = %q", used[0].Why)
	}
}

// чтение одной новости идёт по номеру: неизвестный номер это не пустая запись
func TestNewsItemIsReadByID(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seededNews(t, store)
	if _, err := store.SaveNews(ctx, []news.Item{newsItem("fontanka", "https://example.ru/news/9")}); err != nil {
		t.Fatalf("save news: %v", err)
	}
	items, err := store.RecentNews(ctx, time.Now().UTC().Add(-24*time.Hour), 5, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("recent: %v, %d items", err, len(items))
	}
	item, err := store.NewsItem(ctx, items[0].ID)
	if err != nil {
		t.Fatalf("news item: %v", err)
	}
	if item.Title == "" || item.SourceName != "Фонтанка" || item.CanonicalURL != "https://example.ru/news/9" {
		t.Fatalf("item = %+v", item)
	}
	if _, err := store.NewsItem(ctx, items[0].ID+1000); !errors.Is(err, news.ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}
