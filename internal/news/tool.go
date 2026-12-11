// Тул read_news: модель читает собранные новости из кеша, в сеть во время хода не ходит.
package news

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

const (
	readNewsName    = "read_news"
	readNewsTimeout = 5_000
)

// MaxToolItems ограничивает ответ тула: заголовков в контексте должно быть немного.
const MaxToolItems = 10

// ErrInvalidArgs отдаёт модели ошибку аргументов, которую она может исправить.
var ErrInvalidArgs = errors.New("read_news arguments are invalid")

// Cache это то, что тул читает: сохранённые новости.
type Cache interface {
	RecentNews(ctx context.Context, since time.Time, limit int, level Level) ([]Item, error)
}

// NewTool собирает тул чтения новостей с пределом по объявленному окну свежести.
func NewTool(cache Cache, window time.Duration) tools.Builder {
	if window <= 0 {
		window = 72 * time.Hour
	}
	return func(core.SessionRef) tools.Handler {
		return &readNewsHandler{cache: cache, window: window}
	}
}

type readNewsHandler struct {
	cache  Cache
	window time.Duration
}

func (h *readNewsHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name: readNewsName,
		Description: "Последние сохранённые новости города и страны. Отвечает только тем, что уже собрано, " +
			"в сеть не ходит. Используй, когда человек спрашивает о новостях, и называй источник.",
		InputSchema:   NewsSchema(),
		TimeoutMillis: readNewsTimeout,
	}
}

func (h *readNewsHandler) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	parsed, err := ParseReadNews(args)
	if err != nil {
		return nil, err
	}
	level := Level(parsed.Level)
	if parsed.Level == "any" {
		level = ""
	}
	// уровень фильтруется в базе: иначе чужие новости вытесняют нужные ещё до отбора
	items, err := h.cache.RecentNews(ctx, time.Now().UTC().Add(-h.window), parsed.Limit, level)
	if err != nil {
		return nil, fmt.Errorf("read news: %w", err)
	}
	found := make([]newsAnswer, 0, parsed.Limit)
	for _, item := range items {
		if len(found) >= parsed.Limit {
			break
		}
		source := item.SourceName
		if source == "" {
			source = item.SourceID
		}
		found = append(found, newsAnswer{
			Title:       item.Title,
			Summary:     item.Summary,
			Source:      source,
			URL:         linkOf(item),
			PublishedAt: item.PublishedAt.UTC().Format(time.RFC3339),
		})
	}
	answer := struct {
		News  []newsAnswer `json:"news"`
		Count int          `json:"count"`
		Note  string       `json:"note,omitempty"`
	}{News: found, Count: len(found)}
	if len(found) == 0 {
		answer.Note = "сохранённых новостей этого уровня нет"
	}
	return json.Marshal(answer)
}

type newsAnswer struct {
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	Source      string `json:"source"`
	URL         string `json:"url"`
	PublishedAt string `json:"published_at"`
}

// NewsSchema описывает аргументы тула: уровень и предел.
func NewsSchema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["level"],
  "properties": {
    "level": {"type": "string", "enum": ["city", "country", "any"], "description": "город, страна или любые"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 10, "description": "сколько новостей вернуть"}
  }
}`)
}

// ReadNewsArgs это разобранные аргументы тула.
type ReadNewsArgs struct {
	Level string
	Limit int
}

// ParseReadNews проверяет аргументы: неизвестные поля и лишние значения отклоняются.
func ParseReadNews(raw json.RawMessage) (ReadNewsArgs, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var body struct {
		Level string `json:"level"`
		Limit int    `json:"limit"`
	}
	if err := decoder.Decode(&body); err != nil {
		return ReadNewsArgs{}, fmt.Errorf("%w: %w", ErrInvalidArgs, err)
	}
	switch Level(body.Level) {
	case LevelCity, LevelCountry:
	case "any":
	default:
		return ReadNewsArgs{}, fmt.Errorf("%w: level %q", ErrInvalidArgs, body.Level)
	}
	if body.Limit <= 0 {
		body.Limit = 5
	}
	if body.Limit > MaxToolItems {
		body.Limit = MaxToolItems
	}
	return ReadNewsArgs{Level: body.Level, Limit: body.Limit}, nil
}
