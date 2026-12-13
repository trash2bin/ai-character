package news

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCanonicalURLStripsTrackingAndAnchor(t *testing.T) {
	cases := map[string]string{
		"https://example.ru/news/1?utm_source=tg&utm_medium=social#top": "https://example.ru/news/1",
		"http://Example.ru/news/1":                                      "https://example.ru/news/1",
		"https://example.ru/news/1?fbclid=abc&id=7":                     "https://example.ru/news/1?id=7",
		"https://example.ru":                                            "https://example.ru/",
	}
	for raw, want := range cases {
		got, err := CanonicalURL(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s = %s, want %s", raw, got, want)
		}
	}
}

func TestCanonicalURLRejectsNewsWithoutALink(t *testing.T) {
	for _, raw := range []string{"", "   ", "не ссылка", "ftp://example.ru/x", "/news/1"} {
		if _, err := CanonicalURL(raw); !errors.Is(err, ErrNoURL) {
			t.Fatalf("%q: want ErrNoURL, got %v", raw, err)
		}
	}
}

func TestSameLinkFromTwoSourcesCollapses(t *testing.T) {
	first, err := CanonicalURL("https://example.ru/news/1?utm_source=rss")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := CanonicalURL("https://example.ru/news/1#comments")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first != second {
		t.Fatalf("one news gave two keys: %s and %s", first, second)
	}
}

func TestSelectWeighsPlaceOverTopicAndFreshnessOverBoth(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	vocabulary := Vocabulary{
		Places: map[string][]string{"avrora": {"Аврора", "Невский проспект"}},
		Topics: map[string][]string{"kino": {"кино", "плёночное"}},
	}
	items := []Item{
		{ID: 1, Title: "В городе открыли новый сквер", URL: "https://example.ru/1", PublishedAt: now.Add(-time.Hour)},
		{ID: 2, Title: "Кинотеатр «Аврора» показал плёночное кино", URL: "https://example.ru/2", PublishedAt: now.Add(-5 * time.Hour)},
		{ID: 3, Title: "Фестиваль плёночного кино пройдёт в июне", URL: "https://example.ru/3", PublishedAt: now.Add(-2 * time.Hour)},
		{ID: 4, Title: "Ремонт на Невском проспекте закончили", URL: "https://example.ru/4", PublishedAt: now.Add(-30 * time.Hour)},
	}
	selected := Select(items, vocabulary, now, 3)
	if len(selected) != 3 {
		t.Fatalf("selected %d", len(selected))
	}
	if selected[0].ID != 2 {
		t.Fatalf("place match is not first: %+v", selected[0])
	}
	if !strings.Contains(selected[0].Why, "место") {
		t.Fatalf("why = %q", selected[0].Why)
	}
	// тема без места идёт после места, свежесть решает внутри группы
	if selected[1].ID != 3 || selected[2].ID != 4 {
		t.Fatalf("order = %d, %d", selected[1].ID, selected[2].ID)
	}
	for _, item := range selected {
		if item.ID == 1 {
			t.Fatal("news without a match made it into the context")
		}
	}
}

func TestSelectDropsItemsWithoutALink(t *testing.T) {
	now := time.Now()
	items := []Item{{ID: 1, Title: "Кино без ссылки", PublishedAt: now}}
	vocabulary := Vocabulary{Topics: map[string][]string{"kino": {"кино"}}}
	if selected := Select(items, vocabulary, now, 5); len(selected) != 0 {
		t.Fatalf("selected %+v", selected)
	}
}

func TestTagsMarkPlaceAndTopic(t *testing.T) {
	places, topics := Tags("На Невском проспекте снова пробки", Vocabulary{
		Places: map[string][]string{"avrora": {"Невский проспект"}},
		Topics: map[string][]string{"kino": {"кино"}},
	})
	if len(places) != 1 || places[0] != "avrora" {
		t.Fatalf("places = %v", places)
	}
	if len(topics) != 0 {
		t.Fatalf("topics = %v", topics)
	}
}

func TestFetchReadsFeedAndSkipsEntriesWithoutLink(t *testing.T) {
	const feed = `<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
	<item><title>Кинотеатр «Аврора» открылся после ремонта</title><link>https://example.ru/a?utm_source=rss</link>
	<description>&lt;p&gt;В зале &lt;b&gt;заменили&lt;/b&gt; экран&lt;/p&gt;</description>
	<pubDate>Fri, 06 Mar 2026 10:00:00 +0300</pubDate></item>
	<item><title>Новость без ссылки</title><description>нет ссылки</description></item>
	</channel></rss>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(feed))
	}))
	defer server.Close()

	fetcher := NewFetcher(2*time.Second, 10)
	source := Source{ID: "fontanka", Level: LevelCity, Kind: KindRSS, Language: "ru", URL: server.URL}
	result, err := fetcher.Fetch(context.Background(), source, State{})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %d, want only the one with a link", len(result.Items))
	}
	item := result.Items[0]
	if item.CanonicalURL != "https://example.ru/a" {
		t.Fatalf("canonical = %s", item.CanonicalURL)
	}
	if strings.Contains(item.Summary, "<") || !strings.Contains(item.Summary, "заменили") {
		t.Fatalf("summary = %q", item.Summary)
	}
	if item.PublishedAt.Hour() != 7 {
		t.Fatalf("published = %s, want it in UTC", item.PublishedAt)
	}

	// повторный запрос с ETag не тратит тело
	again, err := fetcher.Fetch(context.Background(), source, State{ETag: `"v1"`})
	if err != nil {
		t.Fatalf("fetch again: %v", err)
	}
	if !again.NotModified || len(again.Items) != 0 {
		t.Fatalf("second fetch = %+v", again)
	}
}

func TestFetchReportsSourceFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	fetcher := NewFetcher(time.Second, 5)
	source := Source{ID: "tass", Level: LevelCountry, Kind: KindRSS, Language: "ru", URL: server.URL}
	if _, err := fetcher.Fetch(context.Background(), source, State{}); !errors.Is(err, ErrSource) {
		t.Fatalf("want ErrSource, got %v", err)
	}
	// источник с ручным вводом в сеть не ходит
	manual := Source{ID: "afisha", Level: LevelCity, Kind: KindManual, Language: "ru", URL: server.URL}
	if _, err := fetcher.Fetch(context.Background(), manual, State{}); !errors.Is(err, ErrSource) {
		t.Fatalf("manual source: %v", err)
	}
}

func TestSummaryTruncatesLongText(t *testing.T) {
	long := strings.Repeat("слово ", 200)
	summary := Summary("<p>" + long + "</p>")
	if len([]rune(summary)) > 302 {
		t.Fatalf("summary is %d runes", len([]rune(summary)))
	}
	if strings.Contains(summary, "<p>") {
		t.Fatalf("summary keeps markup: %q", summary)
	}
}
