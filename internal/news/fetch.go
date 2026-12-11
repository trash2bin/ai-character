// Разбор лент: поход за источником с условными заголовками и превращение в новости.
package news

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
)

// Feed это ответ источника: новости и заголовки для следующего условного запроса.
type Feed struct {
	Items        []Item
	ETag         string
	LastModified string
	NotModified  bool
}

// ErrSource отдаёт отказ источника: сбор продолжается по остальным.
var ErrSource = errors.New("news source failed")

// Fetcher ходит в сеть за одной лентой.
type Fetcher struct {
	Client *http.Client
	Parser *gofeed.Parser
	// MaxItems ограничивает разбор: свежих новостей всё равно нужно немного
	MaxItems int
}

// NewFetcher собирает клиента с таймаутом из настроек.
func NewFetcher(timeout time.Duration, maxItems int) *Fetcher {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if maxItems <= 0 {
		maxItems = 50
	}
	return &Fetcher{
		Client:   &http.Client{Timeout: timeout},
		Parser:   gofeed.NewParser(),
		MaxItems: maxItems,
	}
}

// Fetch читает ленту и учитывает состояние источника: 304 не тратит трафик.
func (f *Fetcher) Fetch(ctx context.Context, source Source, state State) (Feed, error) {
	if source.Kind != KindRSS {
		return Feed{}, fmt.Errorf("%w: source %s is %s, not rss", ErrSource, source.ID, source.Kind)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return Feed{}, fmt.Errorf("%w: %w", ErrSource, err)
	}
	request.Header.Set("User-Agent", "ai-character/1.0 (+rss)")
	if state.ETag != "" {
		request.Header.Set("If-None-Match", state.ETag)
	}
	if state.LastModified != "" {
		request.Header.Set("If-Modified-Since", state.LastModified)
	}
	response, err := f.Client.Do(request)
	if err != nil {
		return Feed{}, fmt.Errorf("%w: %w", ErrSource, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotModified {
		return Feed{NotModified: true, ETag: state.ETag, LastModified: state.LastModified}, nil
	}
	if response.StatusCode != http.StatusOK {
		return Feed{}, fmt.Errorf("%w: %s answered %d", ErrSource, source.ID, response.StatusCode)
	}
	// ленты бывают большими, но разбор идёт по потоку и ограничен числом записей
	feed, err := f.Parser.Parse(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return Feed{}, fmt.Errorf("%w: parse %s: %w", ErrSource, source.ID, err)
	}
	items := make([]Item, 0, len(feed.Items))
	for _, entry := range feed.Items {
		if len(items) >= f.MaxItems {
			break
		}
		item, ok := itemOf(entry, source)
		if !ok {
			continue
		}
		items = append(items, item)
	}
	return Feed{
		Items:        items,
		ETag:         response.Header.Get("ETag"),
		LastModified: response.Header.Get("Last-Modified"),
	}, nil
}

// itemOf превращает запись ленты в новость, отбрасывая всё без ссылки и заголовка.
func itemOf(entry *gofeed.Item, source Source) (Item, bool) {
	if entry == nil {
		return Item{}, false
	}
	link := strings.TrimSpace(entry.Link)
	if link == "" && entry.GUID != "" && strings.HasPrefix(entry.GUID, "http") {
		link = entry.GUID
	}
	canonical, err := CanonicalURL(link)
	if err != nil {
		return Item{}, false
	}
	title := strings.TrimSpace(entry.Title)
	if title == "" {
		return Item{}, false
	}
	published := time.Now().UTC()
	if entry.PublishedParsed != nil {
		published = entry.PublishedParsed.UTC()
	} else if entry.UpdatedParsed != nil {
		published = entry.UpdatedParsed.UTC()
	}
	return Item{
		SourceID:     source.ID,
		Title:        title,
		Summary:      Summary(entry.Description),
		URL:          link,
		CanonicalURL: canonical,
		Language:     source.Language,
		Level:        source.Level,
		PublishedAt:  published,
	}, true
}

// Summary чистит краткое описание от разметки и обрезает: полный текст статьи не хранится.
func Summary(raw string) string {
	plain := html.UnescapeString(stripTags(raw))
	plain = strings.Join(strings.Fields(plain), " ")
	const limit = 300
	runes := []rune(plain)
	if len(runes) > limit {
		plain = string(runes[:limit]) + "…"
	}
	return plain
}

// stripTags убирает парные теги; одиночная скобка остаётся текстом, иначе описание теряет хвост.
func stripTags(raw string) string {
	var out strings.Builder
	rest := raw
	for {
		open := strings.IndexByte(rest, '<')
		if open < 0 {
			out.WriteString(rest)
			return out.String()
		}
		close := strings.IndexByte(rest[open:], '>')
		if close < 0 {
			out.WriteString(rest)
			return out.String()
		}
		out.WriteString(rest[:open])
		out.WriteByte(' ')
		rest = rest[open+close+1:]
	}
}
