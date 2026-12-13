// Тулы памяти: запись факта и два поиска, скоуп берётся из сессии и в аргументах его нет.
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

const (
	writeName    = "memory_fact_write"
	archiveName  = "memory_search"
	loreName     = "lore_search"
	writeTimeout = 5_000
	// поиск упирается в сеть провайдера эмбеддингов, а не в базу
	searchTimeout   = 20_000
	maxArguments    = 2_048
	searchKindsHint = "episode, summary или fact"
)

// writeArgs это аргументы записи: субъект, свойство, значение, важность и замена.
type writeArgs struct {
	Subject    string `json:"subject" jsonschema:"enum=user,enum=character,enum=friend,description=о ком факт"`
	SubjectRef string `json:"subject_ref,omitempty" jsonschema:"description=slug друга если факт о друге"`
	Property   string `json:"property" jsonschema:"description=короткое имя свойства например работа или любимый фильм"`
	Value      string `json:"value" jsonschema:"description=значение факта одной фразой"`
	Importance int    `json:"importance" jsonschema:"minimum=1,maximum=5,description=насколько это важно помнить"`
	SourceSeq  int64  `json:"source_seq,omitempty" jsonschema:"description=номер реплики человека если он известен"`
	ReplacesID int64  `json:"replaces_id,omitempty" jsonschema:"description=идентификатор факта который этот заменяет"`
}

// searchArgs это аргументы поиска: только запрос, виды и лимит.
type searchArgs struct {
	Query string   `json:"query" jsonschema:"description=что вспомнить"`
	Kinds []string `json:"kinds,omitempty" jsonschema:"enum=episode,enum=summary,enum=fact,description=виды записей"`
	Limit int      `json:"limit,omitempty" jsonschema:"minimum=1,maximum=20,description=сколько записей вернуть"`
}

// loreArgs это аргументы поиска по миру: тот же запрос без видов, потому что лор один.
type loreArgs struct {
	Query string `json:"query" jsonschema:"description=что вспомнить о мире и персонаже"`
	Limit int    `json:"limit,omitempty" jsonschema:"minimum=1,maximum=20,description=сколько записей вернуть"`
}

var (
	writeSchema  = tools.MustSchema[writeArgs]()
	searchSchema = tools.MustSchema[searchArgs]()
	loreSchema   = tools.MustSchema[loreArgs]()
)

// FactWriter это то, что нужно тулу записи.
type FactWriter interface {
	Write(ctx context.Context, userID, conversationID string, input WriteInput) (WriteResult, error)
}

// NewWriteTool собирает тул записи: лимит вызовов считается ядром на сессию.
func NewWriteTool(writer FactWriter, callLimit int) tools.Builder {
	limit := callLimit
	return func(ref core.SessionRef) tools.Handler {
		return &writeHandler{writer: writer, userID: ref.UserID, conversationID: ref.ConversationID, limit: &limit}
	}
}

type writeHandler struct {
	writer         FactWriter
	userID         string
	conversationID string
	limit          *int
}

func (h *writeHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name: writeName,
		Description: "Запомнить факт о человеке, о себе или о друге. Записывай, когда человек сообщает о себе что-то " +
			"устойчивое: привычку, работу, отношение, важное событие. Если такой факт уже есть и он изменился, " +
			"передай его идентификатор в replaces_id.",
		InputSchema:       writeSchema,
		TimeoutMillis:     writeTimeout,
		CallLimit:         h.limit,
		MaxArgumentsBytes: maxArguments,
	}
}

func (h *writeHandler) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	parsed, err := tools.Decode[writeArgs](args)
	if err != nil {
		return nil, fmt.Errorf("arguments are not valid: %w", err)
	}
	if h.userID == "" || h.conversationID == "" {
		return nil, fmt.Errorf("memory is not available outside a dialog")
	}
	result, err := h.writer.Write(ctx, h.userID, h.conversationID, WriteInput{
		Subject:    SubjectKind(parsed.Subject),
		SubjectRef: parsed.SubjectRef,
		Property:   parsed.Property,
		Value:      parsed.Value,
		Importance: parsed.Importance,
		SourceSeq:  parsed.SourceSeq,
		Replaces:   parsed.ReplacesID,
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true, "id": result.ID, "superseded_id": result.Superseded})
}

// SearchEngine это то, что нужно тулам поиска.
type SearchEngine interface {
	Search(ctx context.Context, userID string, kinds []Kind, query string, limit int) ([]Hit, error)
}

// NewSearchTool собирает личный архив: только записи человека из этой сессии.
func NewSearchTool(searcher SearchEngine, callLimit int) tools.Builder {
	limit := callLimit
	return func(ref core.SessionRef) tools.Handler {
		return &searchHandler{
			searcher: searcher, scope: ref.UserID, limit: &limit,
			inDialog: ref.UserID != "" && ref.ConversationID != "",
			kinds:    []Kind{KindEpisode, KindSummary, KindFact},
		}
	}
}

// NewLoreTool собирает поиск по общему миру: профиль, друзья, город и события жизни.
func NewLoreTool(searcher SearchEngine, callLimit int) tools.Builder {
	limit := callLimit
	return func(ref core.SessionRef) tools.Handler {
		// лор общий: скоупа пользователя здесь нет вовсе, иначе записи мира не находятся
		return &searchHandler{searcher: searcher, scope: "", inDialog: ref.UserID != "", limit: &limit, kinds: []Kind{KindLore}, lore: true}
	}
}

type searchHandler struct {
	searcher SearchEngine
	// scope пуст у лора: общий мир не принадлежит человеку
	scope    string
	inDialog bool
	limit    *int
	kinds    []Kind
	lore     bool
}

func (h *searchHandler) Def() core.ToolDef {
	if h.lore {
		return core.ToolDef{
			Name:              loreName,
			Description:       "Вспомнить общее: биографию, друзей, город и прошлые события жизни. Личных данных человека здесь нет.",
			InputSchema:       loreSchema,
			TimeoutMillis:     searchTimeout,
			CallLimit:         h.limit,
			MaxArgumentsBytes: maxArguments,
		}
	}
	return core.ToolDef{
		Name: archiveName,
		Description: "Вспомнить, что человек рассказывал раньше: эпизоды разговоров, сводки и запомненные факты. " +
			"Перед заменой факта найди старый здесь и передай его идентификатор в replaces_id.",
		InputSchema:       searchSchema,
		TimeoutMillis:     searchTimeout,
		CallLimit:         h.limit,
		MaxArgumentsBytes: maxArguments,
	}
}

func (h *searchHandler) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if !h.inDialog {
		return nil, fmt.Errorf("memory is not available outside a dialog")
	}
	query, limit := "", 0
	kinds := h.kinds
	if h.lore {
		parsed, err := tools.Decode[loreArgs](args)
		if err != nil {
			return nil, fmt.Errorf("arguments are not valid: %w", err)
		}
		query, limit = parsed.Query, parsed.Limit
	} else {
		parsed, err := tools.Decode[searchArgs](args)
		if err != nil {
			return nil, fmt.Errorf("arguments are not valid: %w", err)
		}
		query, limit = parsed.Query, parsed.Limit
		if len(parsed.Kinds) > 0 {
			kinds, err = kindsOf(parsed.Kinds)
			if err != nil {
				return nil, err
			}
		}
	}
	hits, err := h.searcher.Search(ctx, h.scope, kinds, query, limit)
	if err != nil {
		return nil, err
	}
	answers := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		answers = append(answers, map[string]any{
			"kind": hit.Kind, "ref_id": hit.RefID, "text": hit.Text,
			"score": hit.Score, "at": hit.At.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return json.Marshal(map[string]any{"ok": true, "hits": answers})
}

// виды приходят строкой: неизвестный вид это ошибка модели, а не пустой результат.
func kindsOf(names []string) ([]Kind, error) {
	kinds := make([]Kind, 0, len(names))
	for _, name := range names {
		switch Kind(strings.TrimSpace(name)) {
		case KindEpisode, KindSummary, KindFact:
			kinds = append(kinds, Kind(strings.TrimSpace(name)))
		default:
			return nil, fmt.Errorf("unknown record kind %q, use %s", name, searchKindsHint)
		}
	}
	return kinds, nil
}
