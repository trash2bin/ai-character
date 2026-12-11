// Вложенный прогон фоновой задачи: свой экземпляр сервиса ядра, синтетический
// пользователь и ожидание тула-результата вместо видимой переписки.
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	agenttools "github.com/trash2bin/agentygo/tools"

	"github.com/trash2bin/ai-character/internal/busy"
	"github.com/trash2bin/ai-character/internal/tools"
)

const prefix = "job:"

// синтетический владелец задания: по нему ядро держит отдельную сессию,
// а хранилище отличает бюджет задания от диалогового.
func UserID(kind, conversationID string) string {
	return prefix + kind + ":" + conversationID
}

// отвечает, принадлежит ли идентификатор фоновому заданию.
func IsUser(userID string) bool {
	return strings.HasPrefix(userID, prefix)
}

// сводка это задание с собственным бюджетом турнов.
func IsSummaryUser(userID string) bool {
	return strings.HasPrefix(userID, prefix+"compaction")
}

// объявление тула-результата: схема уходит модели, проверка остаётся в приложении.
type ResultSpec struct {
	Name        string
	Description string
	Schema      json.RawMessage
	// TimeoutMillis обязателен: ядро отказывается регистрировать тул без него.
	TimeoutMillis int
	Validate      func(json.RawMessage) error
}

// Decode читает аргументы тула строго: лишние поля отбиваются до проверки значений,
// даже если провайдер модели схему не соблюдает.
func Decode[In any](args json.RawMessage) (In, error) {
	var in In
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, err
	}
	return in, nil
}

// Result объявляет тул-результат из типа аргументов: схема строится тем же
// генератором, что у ядра, поэтому объявление не может разойтись с проверкой.
func Result[In any](name, description string, timeoutMillis int, check func(In) error) (ResultSpec, error) {
	raw, err := agenttools.SchemaOf[In]()
	if err != nil {
		return ResultSpec{}, fmt.Errorf("tool %q schema: %w", name, err)
	}
	spec := ResultSpec{Name: name, Description: description, Schema: raw, TimeoutMillis: timeoutMillis}
	if check == nil {
		return spec, nil
	}
	spec.Validate = func(args json.RawMessage) error {
		in, err := Decode[In](args)
		if err != nil {
			return fmt.Errorf("tool %q arguments: %w", name, err)
		}
		return check(in)
	}
	return spec, nil
}

// вход вложенного прогона.
type Spec struct {
	Kind           string
	ConversationID string
	SystemPrompt   string
	Prompt         string
	Result         ResultSpec
	Extra          []tools.Builder
	// OnSession сообщает идентификатор сессии прогона: по нему считается стоимость
	OnSession func(sessionID string)
}

// хранит единственный принятый результат задания.
type Collector struct {
	mu     sync.Mutex
	result json.RawMessage
	filled bool
}

func (c *Collector) store(args json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.result = append(json.RawMessage(nil), args...)
	c.filled = true
}

func (c *Collector) value() (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.result, c.filled
}

// держит наборы тулов активных заданий: сервис заданий один, задания разные.
type Registry struct {
	mu   sync.Mutex
	sets map[string]*tools.Factory
}

func NewRegistry() *Registry {
	return &Registry{sets: make(map[string]*tools.Factory)}
}

// отдаёт набор тулов задания по адресу сессии.
func (r *Registry) Provider(ref core.SessionRef) agenttools.ToolProvider {
	r.mu.Lock()
	factory, ok := r.sets[ref.UserID]
	r.mu.Unlock()
	if !ok {
		factory = tools.NewFactory()
	}
	return factory.Provider(ref)
}

func (r *Registry) hold(userID string, factory *tools.Factory) func() {
	r.mu.Lock()
	r.sets[userID] = factory
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.sets, userID)
		r.mu.Unlock()
	}
}

// исполняет задания на отдельном экземпляре сервиса.
type Runner struct {
	Service  *agent.Service
	Front    string
	Registry *Registry
	Logger   *slog.Logger
	// Busy помечает видимый диалог на время прогона, чтобы транспорт отклонял реплики.
	Busy *busy.Set
}

func (r *Runner) Run(ctx context.Context, spec Spec) (json.RawMessage, error) {
	if spec.Kind == "" || spec.ConversationID == "" {
		return nil, errors.New("job kind and conversation id are required")
	}
	if r.Busy != nil {
		r.Busy.Enter(spec.ConversationID)
		defer r.Busy.Leave(spec.ConversationID)
	}
	collector := &Collector{}
	builders := append([]tools.Builder{resultBuilder(spec.Result, collector)}, spec.Extra...)
	release := r.Registry.hold(UserID(spec.Kind, spec.ConversationID), tools.NewFactory(builders...))
	defer release()

	session, err := r.Service.Start(ctx, core.StartRequest{
		FrontID:      r.Front,
		UserID:       UserID(spec.Kind, spec.ConversationID),
		SystemPrompt: spec.SystemPrompt,
		Text:         spec.Prompt,
	})
	if err != nil {
		return nil, fmt.Errorf("start job session: %w", err)
	}
	if spec.OnSession != nil {
		spec.OnSession(session.ID)
	}
	if err := drain(ctx, session.Events); err != nil {
		return nil, err
	}
	result, ok := collector.value()
	if !ok {
		return nil, errors.New("job finished without a result")
	}
	r.log(spec).Info("job finished", "conversation_id", spec.ConversationID)
	return result, nil
}

func (r *Runner) log(spec Spec) *slog.Logger {
	if r.Logger == nil {
		return slog.Default()
	}
	return r.Logger.With("job", spec.Kind)
}

// ждёт завершения прогона: результат приходит из тула, а не из событий.
func drain(ctx context.Context, events <-chan core.Event) error {
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return errors.New("job session ended without completion")
			}
			switch event.Kind {
			case core.EventCompleted:
				return nil
			case core.EventFailed:
				return fmt.Errorf("job session failed: %s", event.Error)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func resultBuilder(spec ResultSpec, collector *Collector) tools.Builder {
	return func(core.SessionRef) tools.Handler {
		return resultHandler{spec: spec, collector: collector}
	}
}

type resultHandler struct {
	spec      ResultSpec
	collector *Collector
}

func (h resultHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name:          h.spec.Name,
		Description:   h.spec.Description,
		InputSchema:   h.spec.Schema,
		TimeoutMillis: h.spec.TimeoutMillis,
	}
}

func (h resultHandler) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	if h.spec.Validate != nil {
		if err := h.spec.Validate(args); err != nil {
			return nil, err
		}
	}
	h.collector.store(args)
	return json.RawMessage(`{"ok":true}`), nil
}
