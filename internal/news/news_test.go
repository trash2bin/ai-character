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
	source := Source{ID: "fontanka", Level: LevelCity, Language: "ru", URL: server.URL}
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
	source := Source{ID: "tass", Level: LevelCountry, Language: "ru", URL: server.URL}
	if _, err := fetcher.Fetch(context.Background(), source, State{}); !errors.Is(err, ErrSource) {
		t.Fatalf("want ErrSource, got %v", err)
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
