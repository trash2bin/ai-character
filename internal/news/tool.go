// Тулы чтения новостей: сводка и одна новость из кеша, в сеть во время хода не ходим.
package news

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

const (
	readNewsName    = "read_news"
	readNewsTimeout = 5_000
	readOneName     = "read_news_item"
)

// ограничивает ответ сводки: заголовков в контексте должно быть немного.
const MaxToolItems = 10

// отдаёт модели ошибку аргументов, которую она может исправить.
var ErrInvalidArgs = errors.New("news tool arguments are invalid")

// номера нет в базе: модель должна взять номер из сводки, а не выдумать.
var (
	ErrNotFound   = errors.New("news item is not found")
	ErrNoSuchNews = errors.New("news item with this id is not stored")
)

//go:embed prompts/*.tmpl
var prompts embed.FS

// инструкции модели лежат файлами на английском: в коде их нет.
const (
	readNewsPromptFile = "prompts/read_news.tmpl"
	readOnePromptFile  = "prompts/read_news_item.tmpl"
)

// что тулы читают: сохранённые новости и след в диалоге.
type Cache interface {
	RecentNews(ctx context.Context, since time.Time, limit int, level Level) ([]Item, error)
	NewsItem(ctx context.Context, id int64) (Item, error)
	SaveConversationNews(ctx context.Context, conversationID string, selected []Selected) error
}

// пределы тулов: окно свежести, календарь города и журнал сбоев следа.
type ToolSettings struct {
	Window   time.Duration
	Location *time.Location
	Log      *slog.Logger
}

// собирает оба тула: дата считается по городу, а не по серверу.
func NewTools(cache Cache, settings ToolSettings) []tools.Builder {
	if settings.Window <= 0 {
		settings.Window = 72 * time.Hour
	}
	if settings.Location == nil {
		settings.Location = time.UTC
	}
	return []tools.Builder{
		func(ref core.SessionRef) tools.Handler {
			return &readNewsHandler{cache: cache, settings: settings, conversationID: ref.ConversationID}
		},
		func(ref core.SessionRef) tools.Handler {
			return &readOneHandler{cache: cache, settings: settings, conversationID: ref.ConversationID}
		},
	}
}

// помнит прочитанное: панель показывает то же, что видел персонаж.
func (s ToolSettings) remember(ctx context.Context, cache Cache, conversationID string, items []Item, why string) {
	if conversationID == "" || len(items) == 0 {
		return
	}
	selected := make([]Selected, 0, len(items))
	for _, item := range items {
		selected = append(selected, Selected{Item: item, Why: why})
	}
	if err := cache.SaveConversationNews(ctx, conversationID, selected); err != nil && s.Log != nil {
		s.Log.Warn("read news are not remembered for the dialog", "conversation", conversationID, "error", err)
	}
}

type readNewsHandler struct {
	cache          Cache
	settings       ToolSettings
	conversationID string
}

func (h *readNewsHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name:          readNewsName,
		Description:   readNewsDescription,
		InputSchema:   readNewsSchema,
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
	items, err := h.cache.RecentNews(ctx, time.Now().UTC().Add(-h.settings.Window), parsed.Limit, level)
	if err != nil {
		return nil, fmt.Errorf("read news: %w", err)
	}
	if len(items) > parsed.Limit {
		items = items[:parsed.Limit]
	}
	h.settings.remember(ctx, h.cache, h.conversationID, items, WhyReadNews)
	found := make([]newsAnswer, 0, len(items))
	for _, item := range items {
		found = append(found, newsAnswer{
			ID:     item.ID,
			Title:  item.Title,
			Lead:   item.Summary,
			Source: sourceOf(item),
			Date:   item.PublishedAt.In(h.settings.Location).Format("02.01 15:04"),
			Level:  string(item.Level),
		})
	}
	answer := struct {
		News  []newsAnswer `json:"news"`
		Count int          `json:"count"`
		Note  string       `json:"note,omitempty"`
	}{News: found, Count: len(found)}
	if len(found) == 0 {
		answer.Note = "no stored news at all"
		if level != "" {
			answer.Note = "no stored news at this level"
		}
	}
	return json.Marshal(answer)
}

type readOneHandler struct {
	cache          Cache
	settings       ToolSettings
	conversationID string
}

func (h *readOneHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name:          readOneName,
		Description:   readOneDescription,
		InputSchema:   readOneSchema,
		TimeoutMillis: readNewsTimeout,
	}
}

func (h *readOneHandler) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	parsed, err := ParseReadNewsItem(args)
	if err != nil {
		return nil, err
	}
	item, err := h.cache.NewsItem(ctx, parsed.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: %d", ErrNoSuchNews, parsed.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("read news item: %w", err)
	}
	h.settings.remember(ctx, h.cache, h.conversationID, []Item{item}, WhyReadOne)
	return json.Marshal(oneAnswer{
		ID:      item.ID,
		Title:   item.Title,
		Summary: item.Summary,
		Source:  sourceOf(item),
		Date:    item.PublishedAt.In(h.settings.Location).Format("02.01 15:04"),
		Level:   string(item.Level),
		URL:     linkOf(item),
	})
}

type newsAnswer struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Lead   string `json:"lead"`
	Source string `json:"source"`
	Date   string `json:"date"`
	Level  string `json:"level"`
}

type oneAnswer struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Source  string `json:"source"`
	Date    string `json:"date"`
	Level   string `json:"level"`
	URL     string `json:"url"`
}

func sourceOf(item Item) string {
	if item.SourceName != "" {
		return item.SourceName
	}
	return item.SourceID
}

// аргументы сводки: уровень и предел необязательны, предел ограничен сверху.
type readNewsArgs struct {
	Level string `json:"level,omitempty" jsonschema:"enum=city,enum=country,enum=any,description=city это новости города, country это новости страны, any это и то и другое"`
	Limit int    `json:"limit,omitempty" jsonschema:"minimum=1,maximum=10,description=сколько новостей вернуть"`
}

// аргументы чтения: номер берётся из сводки.
type readNewsItemArgs struct {
	ID int64 `json:"id" jsonschema:"minimum=1,description=номер новости из сводки"`
}

var (
	readNewsSchema      = tools.MustSchema[readNewsArgs]()
	readOneSchema       = tools.MustSchema[readNewsItemArgs]()
	readNewsDescription = mustPrompt(readNewsPromptFile)
	readOneDescription  = mustPrompt(readOnePromptFile)
)

// разобранные аргументы сводки.
type ReadNewsArgs readNewsArgs

// разобранные аргументы чтения одной новости.
type ReadNewsItemArgs readNewsItemArgs

// проверяет аргументы сводки: неизвестные поля и лишние значения отклоняются.
func ParseReadNews(raw json.RawMessage) (ReadNewsArgs, error) {
	body, err := tools.Decode[readNewsArgs](raw)
	if err != nil {
		return ReadNewsArgs{}, fmt.Errorf("%w: %w", ErrInvalidArgs, err)
	}
	switch Level(body.Level) {
	case LevelCity, LevelCountry, "any", "":
	default:
		return ReadNewsArgs{}, fmt.Errorf("%w: level %q", ErrInvalidArgs, body.Level)
	}
	if body.Level == "" {
		body.Level = "any"
	}
	if body.Limit <= 0 {
		body.Limit = 5
	}
	if body.Limit > MaxToolItems {
		body.Limit = MaxToolItems
	}
	return ReadNewsArgs(body), nil
}

// проверяет аргументы чтения: номер обязателен и положителен.
func ParseReadNewsItem(raw json.RawMessage) (ReadNewsItemArgs, error) {
	body, err := tools.Decode[readNewsItemArgs](raw)
	if err != nil {
		return ReadNewsItemArgs{}, fmt.Errorf("%w: %w", ErrInvalidArgs, err)
	}
	if body.ID <= 0 {
		return ReadNewsItemArgs{}, fmt.Errorf("%w: id %d", ErrInvalidArgs, body.ID)
	}
	return ReadNewsItemArgs(body), nil
}

// инструкция тула приходит из файла: встроенный файл не читается только при сломанной сборке.
func mustPrompt(name string) string {
	text, err := prompts.ReadFile(name)
	if err != nil {
		panic(fmt.Sprintf("read tool prompt %s: %v", name, err))
	}
	return strings.TrimSpace(string(text))
}
