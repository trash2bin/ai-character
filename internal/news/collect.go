// Сбор новостей: обновление по устареванию и по запросу, кеш, след прочитанного, статус для приёмки.
package news

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/trash2bin/agentygo/store"
)

// что сборщику нужно от базы.
type Store interface {
	NewsSources(ctx context.Context, onlyActive bool) ([]Source, error)
	NewsSourceState(ctx context.Context, sourceID string) (State, error)
	SaveNewsSourceState(ctx context.Context, state State) error
	LatestNewsSuccess(ctx context.Context) (time.Time, error)
	SaveNews(ctx context.Context, items []Item) (int, error)
	RecentNews(ctx context.Context, since time.Time, limit int, level Level) ([]Item, error)
	SaveConversationNews(ctx context.Context, conversationID string, selected []Selected) error
	ConversationOwner(ctx context.Context, conversationID string) (string, error)
	LatestNewsAttempt(ctx context.Context) (time.Time, error)
	ConversationNews(ctx context.Context, conversationID string) ([]Used, error)
	// TryLockNewsRefresh не даёт двум процессам опрашивать ленты одновременно
	TryLockNewsRefresh(ctx context.Context) (release func(), acquired bool, err error)
}

// пределы сбора: окно свежести, размер пачки и повторы после сбоя.
type Settings struct {
	TTL      time.Duration
	Timeout  time.Duration
	Window   time.Duration
	Sources  int
	MaxItems int
	// RetryAfter не даёт ходить в упавшие источники на каждом ходе
	RetryAfter time.Duration
}

// держит умолчания в одном месте: конфиг может их переопределить.
func DefaultSettings() Settings {
	return Settings{
		TTL:        30 * time.Minute,
		Timeout:    10 * time.Second,
		Window:     72 * time.Hour,
		Sources:    40,
		MaxItems:   50,
		RetryAfter: 5 * time.Minute,
	}
}

// это след одного обновления: сколько источников ответило и что сохранилось.
type Result struct {
	Sources int
	Failed  []Failure
	Saved   int
}

// это отказ источника с причиной: человек видит, кто молчит.
type Failure struct {
	Source string
	Error  string
}

type Collector struct {
	Store   Store
	Fetcher *Fetcher
	Log     *slog.Logger
	Now     func() time.Time
	Settings

	// refresh сериализует сбор: ручное обновление и фон не должны ходить в ленты одновременно
	refresh sync.Mutex
	mu      sync.Mutex
	running bool
}

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now().UTC()
}

// запускает обновление в фоне, если данные устарели: ответ не ждёт ленты.
func (c *Collector) MaybeRefresh(ctx context.Context) {
	last, err := c.Store.LatestNewsSuccess(ctx)
	if err != nil {
		c.Log.Warn("news age is unknown", "error", err)
		return
	}
	if c.now().Sub(last) < c.TTL {
		return
	}
	// после неудачи пауза: иначе лежащие источники опрашиваются на каждом ходе
	attempt, err := c.Store.LatestNewsAttempt(ctx)
	if err != nil {
		c.Log.Warn("news attempt time is unknown", "error", err)
		return
	}
	if c.now().Sub(attempt) < c.RetryAfter {
		return
	}
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return
	}
	c.running = true
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			c.running = false
			c.mu.Unlock()
		}()
		// свой контекст: обрыв запроса человека не должен отменять сбор
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.budget())
		defer cancel()
		result, err := c.Refresh(runCtx)
		if err != nil {
			c.Log.Warn("news refresh failed", "error", err)
			return
		}
		c.Log.Info("news refreshed", "sources", result.Sources, "failed", len(result.Failed), "saved", result.Saved)
	}()
}

// считает худший случай по числу источников: один общий таймаут их не покрывает.
func (c *Collector) budget() time.Duration {
	sources := c.Sources
	if sources <= 0 {
		sources = 10
	}
	return time.Duration(sources)*c.Timeout + time.Minute
}

// опрашивает источники и пишет новости и состояние; отказ одного не мешает остальным.
func (c *Collector) Refresh(ctx context.Context) (Result, error) {
	c.refresh.Lock()
	defer c.refresh.Unlock()
	release, acquired, err := c.Store.TryLockNewsRefresh(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("lock news refresh: %w", err)
	}
	if !acquired {
		c.Log.Info("news refresh is taken by another process")
		return Result{}, nil
	}
	defer release()
	sources, err := c.Store.NewsSources(ctx, true)
	if err != nil {
		return Result{}, fmt.Errorf("load news sources: %w", err)
	}
	if c.Sources > 0 && len(sources) > c.Sources {
		sources = sources[:c.Sources]
	}
	result := Result{}
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		state, err := c.Store.NewsSourceState(ctx, source.ID)
		if err != nil {
			return result, fmt.Errorf("load state %s: %w", source.ID, err)
		}
		result.Sources++
		attemptedAt := c.now()
		feed, err := c.Fetcher.Fetch(ctx, source, state)
		if err != nil {
			result.Failed = append(result.Failed, Failure{Source: source.ID, Error: err.Error()})
			state.LastAttemptAt = attemptedAt
			state.LastError = err.Error()
			if saveErr := c.Store.SaveNewsSourceState(ctx, state); saveErr != nil {
				c.Log.Warn("news state is not saved", "source", source.ID, "error", saveErr)
			}
			continue
		}
		state.LastAttemptAt = attemptedAt
		state.LastError = ""
		state.ETag = feed.ETag
		state.LastModified = feed.LastModified
		if feed.NotModified {
			state.LastSuccessAt = attemptedAt
			if err := c.Store.SaveNewsSourceState(ctx, state); err != nil {
				c.Log.Warn("news state is not saved", "source", source.ID, "error", err)
			}
			continue
		}
		saved, err := c.Store.SaveNews(ctx, feed.Items)
		if err != nil {
			result.Failed = append(result.Failed, Failure{Source: source.ID, Error: err.Error()})
			state.LastError = err.Error()
			if saveErr := c.Store.SaveNewsSourceState(ctx, state); saveErr != nil {
				c.Log.Warn("news state is not saved", "source", source.ID, "error", saveErr)
			}
			continue
		}
		result.Saved += saved
		state.LastSuccessAt = attemptedAt
		if err := c.Store.SaveNewsSourceState(ctx, state); err != nil {
			c.Log.Warn("news state is not saved", "source", source.ID, "error", err)
		}
	}
	return result, nil
}

// отдаёт ссылку без меток слежения: её видит человек и модель
func linkOf(item Item) string {
	if item.CanonicalURL != "" {
		return item.CanonicalURL
	}
	return item.URL
}

// отдаёт новости диалога, только если он принадлежит этому человеку.
func (c *Collector) Used(ctx context.Context, userID, conversationID string) ([]Used, error) {
	owner, err := c.Store.ConversationOwner(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if owner != userID {
		return nil, fmt.Errorf("%w: conversation belongs to another user", store.ErrNotFound)
	}
	return c.Store.ConversationNews(ctx, conversationID)
}

// состояние сбора для приёмки: когда собирали и что ответил каждый источник.
type Status struct {
	LastSuccessAt time.Time
	Sources       []SourceStatus
}

// источник с последней попыткой: по нему видно, кто отвалился.
type SourceStatus struct {
	Source
	LastSuccessAt time.Time
	LastError     string
}

// собирает состояние источников: ошибки видны человеку, а не только в логе.
func (c *Collector) Status(ctx context.Context) (Status, error) {
	sources, err := c.Store.NewsSources(ctx, false)
	if err != nil {
		return Status{}, fmt.Errorf("load news sources: %w", err)
	}
	last, err := c.Store.LatestNewsSuccess(ctx)
	if err != nil {
		return Status{}, fmt.Errorf("latest news success: %w", err)
	}
	status := Status{LastSuccessAt: last, Sources: make([]SourceStatus, 0, len(sources))}
	for _, source := range sources {
		state, err := c.Store.NewsSourceState(ctx, source.ID)
		if err != nil {
			return Status{}, fmt.Errorf("load state %s: %w", source.ID, err)
		}
		status.Sources = append(status.Sources, SourceStatus{
			Source:        source,
			LastSuccessAt: state.LastSuccessAt,
			LastError:     state.LastError,
		})
	}
	return status, nil
}
