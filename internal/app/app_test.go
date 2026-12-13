// Интеграционный тест сборки: сессия проходит на подставном провайдере и пишется в базу.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/seed"
)

func testConfig() config.Config {
	return config.Config{
		LLM: config.LLM{
			BaseURL:         "https://gateway.invalid",
			APIKey:          "test-key",
			ChatModel:       "test-model",
			BackgroundModel: "test-model",
			Timeout:         30 * time.Second,
		},
		Budget: config.Budget{
			MaxTurns:     5,
			MaxToolCalls: 5,
			MaxCostUSD:   1,
			MaxDuration:  time.Minute,
			Thinking:     "medium",
		},
		Jobs:      config.Jobs{MaxTurns: 2},
		Character: config.Character{ID: "nina", PromptBytes: 12000},
		// генерация подробности выключена: ходы в этих тестах не платят за второй прогон
		Life: config.Life{
			MaxPublications: 3, MaxCatchUpSlots: 168,
			GenerationTimeout: 5 * time.Second,
		},
	}
}

func newTestApp(t *testing.T, client llm.Client) *App {
	t.Helper()
	return newTestAppWith(t, testConfig(), client)
}

func newTestAppWith(t *testing.T, cfg config.Config, client llm.Client) *App {
	t.Helper()
	built, err := New(Deps{
		Config: cfg,
		Pool:   dbtest.Pool(t),
		Log:    slog.New(slog.DiscardHandler),
		Client: client,
	})
	if err != nil {
		t.Fatalf("assemble app: %v", err)
	}
	// канон есть в каждом тесте: без него ход не собирает промпт
	seedCanon(t, built)
	return built
}

// читает черновик канона из репозитория и загружает его в базу теста.
func seedCanon(t *testing.T, built *App) character.Snapshot {
	t.Helper()
	snapshot, err := seed.LoadCharacter(
		filepath.Join("..", "..", "docs", "seed", "character.yaml"),
		filepath.Join("..", "..", "docs", "seed", "topics.yaml"),
	)
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	if _, _, err := built.Store.SaveCharacter(context.Background(), snapshot); err != nil {
		t.Fatalf("seed canon: %v", err)
	}
	return snapshot
}

func TestSessionRunsOnScriptedProvider(t *testing.T) {
	model := &llm.ScriptedClient{
		Responses: []llm.Response{{
			Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "здравствуй"}}},
		}},
		Events: [][]llm.StreamEvent{{{Kind: core.EventText, Text: "здравствуй"}}},
	}
	built := newTestApp(t, model)
	ctx := context.Background()
	session, err := built.Service.Start(ctx, core.StartRequest{
		FrontID: FrontID,
		UserID:  "u-1",
		Text:    "здравствуй",
	})
	if err != nil {
		t.Fatalf("start session: %v", err)
	}
	waitForCompletion(t, session.Events)

	state, err := built.Store.LoadState(ctx, session.ID)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if state.Status != core.StatusSucceeded {
		t.Fatalf("status = %s, want succeeded", state.Status)
	}
	if state.Turns != 1 {
		t.Fatalf("turns = %d, want one", state.Turns)
	}
	history, err := built.Store.LoadHistory(ctx, session.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history = %d messages, want the user line and the answer", len(history))
	}
	if history[0].Role != core.RoleUser || history[1].Role != core.RoleAssistant {
		t.Fatalf("history roles = %s, %s", history[0].Role, history[1].Role)
	}
	if len(model.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	for _, definition := range model.Requests[0].Tools {
		if definition.Name == "ask_user" {
			t.Fatal("ask_user reached the model although it is disabled")
		}
	}
	if model.Requests[0].Model != "test-model" {
		t.Fatalf("model = %q, want the configured one", model.Requests[0].Model)
	}
}

func waitForCompletion(t *testing.T, events <-chan core.Event) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("event stream closed before completion")
			}
			if event.Kind == core.EventCompleted {
				return
			}
			if event.Kind == core.EventFailed {
				t.Fatalf("session failed: %s %+v", event.Error, event.Result)
			}
		case <-timeout:
			t.Fatal("session did not finish in time")
		}
	}
}

func TestJobRunLeavesVisibleConversationAlone(t *testing.T) {
	model := &llm.ScriptedClient{
		Responses: []llm.Response{
			{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "здравствуй"}}}},
			{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{
				Kind:     "tool_call",
				ToolCall: &core.ToolCall{ID: "c1", Name: "submit_summary", Arguments: json.RawMessage(`{"text":"кратко"}`)},
			}}}},
			{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "готово"}}}},
		},
	}
	built := newTestApp(t, model)
	ctx := context.Background()
	session, err := built.Service.Start(ctx, core.StartRequest{FrontID: FrontID, UserID: "u-1", Text: "здравствуй"})
	if err != nil {
		t.Fatalf("start session: %v", err)
	}
	waitForCompletion(t, session.Events)
	before, err := built.Store.LoadHistory(ctx, session.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}

	result, err := built.Jobs.Run(ctx, jobs.Spec{
		Kind:           "summary",
		ConversationID: session.ConversationID,
		Prompt:         "Собери сводку.",
		Result: jobs.ResultSpec{
			Name:          "submit_summary",
			Description:   "Отдать готовую сводку.",
			Schema:        json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			TimeoutMillis: 5000,
		},
	})
	if err != nil {
		t.Fatalf("run job: %v", err)
	}
	if string(result) != `{"text":"кратко"}` {
		t.Fatalf("result = %s", result)
	}
	after, err := built.Store.LoadHistory(ctx, session.ConversationID)
	if err != nil {
		t.Fatalf("load history after the job: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("visible history grew from %d to %d messages", len(before), len(after))
	}
	jobUser := jobs.UserID("summary", session.ConversationID)
	conversations, err := built.Store.ListConversations(ctx, jobUser)
	if err != nil {
		t.Fatalf("list job conversations: %v", err)
	}
	if len(conversations) != 1 {
		t.Fatalf("job conversations = %d, want its own one", len(conversations))
	}
}

// blockingClient держит провайдер, пока тест не убедится, что реплика уже в истории.
type blockingClient struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *blockingClient) Stream(ctx context.Context, _ llm.Request, _ func(llm.StreamEvent) error) (llm.Response, error) {
	c.once.Do(func() { close(c.started) })
	select {
	case <-c.release:
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	}
	return llm.Response{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "привет"}}}}, nil
}

func TestChatTurnSavesReplyBeforeGeneration(t *testing.T) {
	model := &blockingClient{started: make(chan struct{}), release: make(chan struct{})}
	built := newTestApp(t, model)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-chat", "c-chat", "здравствуй")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(10 * time.Second):
		t.Fatal("provider was never called")
	}
	history, err := built.Store.LoadHistory(ctx, turn.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if lines := dialogMessages(history); len(lines) != 1 || lines[0].Role != core.RoleUser {
		t.Fatalf("history while generating = %+v, want the user line only", lines)
	}

	close(model.release)
	waitForTurn(t, built, turn.SessionID)
	history, err = built.Store.LoadHistory(ctx, turn.ConversationID)
	if err != nil {
		t.Fatalf("load history after the turn: %v", err)
	}
	if lines := dialogMessages(history); len(lines) != 2 || lines[1].Role != core.RoleAssistant {
		t.Fatalf("history after the turn = %+v", lines)
	}
}

func TestChatTurnKeepsReplyWhenProviderFails(t *testing.T) {
	built := newTestApp(t, &llm.ScriptedClient{})
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-fail", "c-fail", "здравствуй")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)
	history, err := built.Store.LoadHistory(ctx, turn.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if lines := dialogMessages(history); len(lines) != 1 || lines[0].Role != core.RoleUser {
		t.Fatalf("history = %+v, want the reply kept", lines)
	}
}

// реплика во время вложенного прогона встаёт в очередь и получает ответ после него
func TestChatTurnWaitsWhileJobRuns(t *testing.T) {
	model := &llm.ScriptedClient{Responses: []llm.Response{{Message: core.Message{
		Role:  core.RoleAssistant,
		Parts: []core.Part{{Kind: "text", Text: "ответ на очередь"}},
	}}}}
	built := newTestApp(t, model)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	built.Chat.QueueTick = 20 * time.Millisecond
	go built.Chat.RunQueue(ctx)

	built.Jobs.Busy.Enter("c-busy")
	turn, err := built.Chat.Send(ctx, "u-1", "c-busy", "привет")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if !turn.Queued {
		t.Fatalf("turn = %+v, want the reply queued", turn)
	}
	built.Jobs.Busy.Leave("c-busy")

	deadline := time.Now().Add(10 * time.Second)
	for {
		history, err := built.Store.LoadHistory(ctx, "c-busy")
		if err != nil {
			t.Fatalf("load history: %v", err)
		}
		if len(dialogMessages(history)) == 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued reply was not answered: %+v", dialogMessages(history))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// оставляет реплики диалога: системный промпт в истории тоже лежит, но клиенту его не видно.
func dialogMessages(history []core.Message) []core.Message {
	lines := make([]core.Message, 0, len(history))
	for _, message := range history {
		if message.Role == core.RoleUser || message.Role == core.RoleAssistant {
			lines = append(lines, message)
		}
	}
	return lines
}

// ищет запрос провайдеру, в котором человек сказал эту реплику.
func findRequest(requests []llm.Request, text string) (llm.Request, bool) {
	for _, request := range requests {
		for _, message := range request.Messages {
			for _, part := range message.Parts {
				if part.Kind == "text" && strings.Contains(part.Text, text) {
					return request, true
				}
			}
		}
	}
	return llm.Request{}, false
}

// noteReachedThePrompt отвечает, стоит ли системное сообщение с заметкой до последней реплики человека:
// ядро дописывает промпт после загруженной истории, поэтому порядок и есть доказательство доставки.
func noteReachedThePrompt(request llm.Request, note string) bool {
	system, user := -1, -1
	for index, message := range request.Messages {
		if message.Role == core.RoleSystem && len(message.Parts) > 0 && strings.Contains(message.Parts[0].Text, note) {
			system = index
		}
		if message.Role == core.RoleUser {
			user = index
		}
	}
	return system >= 0 && system < user
}

func waitForTurn(t *testing.T, built *App, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		// запись состояния появляется чуть позже старта сессии: ждём её, а не падаем
		state, err := built.Store.LoadState(context.Background(), sessionID)
		if err == nil && state.Status != core.StatusRunning && state.Status != core.StatusWaiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not finish: %v", sessionID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChatReadsRestoreConversation(t *testing.T) {
	model := &llm.ScriptedClient{
		Responses: []llm.Response{{
			Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "привет"}}},
		}},
		Events: [][]llm.StreamEvent{{{Kind: core.EventText, Text: "привет"}}},
	}
	built := newTestApp(t, model)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-read", "c-read", "здравствуй")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	page, err := built.Chat.History(ctx, "u-read", "c-read", "", 0)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Text != "здравствуй" || page.Messages[1].Text != "привет" {
		t.Fatalf("page = %+v", page)
	}

	state, err := built.Chat.State(ctx, "u-read", "c-read")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.SessionID != turn.SessionID || state.Status != string(core.StatusSucceeded) {
		t.Fatalf("state = %+v", state)
	}

	if _, err := built.Chat.History(ctx, "u-other", "c-read", "", 0); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("foreign history err = %v", err)
	}
	if _, err := built.Chat.State(ctx, "u-other", "c-read"); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("foreign state err = %v", err)
	}
}

// blockingRunner держит вложенный прогон сводки, пока тест не отпустит его.
type blockingRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingRunner) Run(ctx context.Context, spec jobs.Spec) (json.RawMessage, error) {
	r.once.Do(func() { close(r.started) })
	select {
	case <-r.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if spec.Kind == "compaction-hint" {
		return json.RawMessage(`{"important":["обещала рассказать про кино"]}`), nil
	}
	return json.RawMessage(`{"narrative":"жили были","open_threads":[]}`), nil
}

// реплика во время сжатия встаёт в очередь, а не получает отказ
func TestReplyDuringCompactionIsNotRejected(t *testing.T) {
	built := newTestApp(t, &llm.ScriptedClient{})
	ctx := context.Background()
	for i, text := range []string{"здравствуй", "как дела"} {
		turn, err := built.Chat.Send(ctx, "u-compact", "c-compact", text)
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		waitForTurn(t, built, turn.SessionID)
	}

	runner := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	built.Compaction.Runner = runner
	built.Compaction.Settings = compaction.Settings{
		SoftTokens: 4000, HardTokens: 5000, TailMessages: 1, TailBudgetTokens: 200,
		MaxNotes: 20, MaxThreads: 2, MaxNarrative: 60,
		Idle: time.Minute, Tick: time.Minute,
	}
	done := make(chan error, 1)
	go func() { done <- built.Compaction.Compact(ctx, "c-compact", compaction.TriggerHard) }()
	select {
	case <-runner.started:
	case <-time.After(10 * time.Second):
		t.Fatal("compaction never started")
	}

	// реплика во время сжатия встаёт в очередь и не держит запрос
	turn, err := built.Chat.Send(ctx, "u-compact", "c-compact", "а пока поговорим")
	if err != nil {
		t.Fatalf("reply during compaction: %v", err)
	}
	if !turn.Queued {
		t.Fatalf("turn = %+v, want the reply queued while compaction runs", turn)
	}
	close(runner.release)
	if err := <-done; err != nil && !errors.Is(err, compaction.ErrNotNeeded) {
		t.Fatalf("compaction: %v", err)
	}

	// после сжатия очередь разбирается: реплика попадает в лог и получает ответ
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := built.Chat.State(ctx, "u-compact", "c-compact"); err != nil {
			t.Fatalf("state: %v", err)
		}
		history, err := built.Store.LoadHistory(ctx, "c-compact")
		if err != nil {
			t.Fatalf("load history: %v", err)
		}
		lines := dialogMessages(history)
		queued := 0
		for _, line := range lines {
			if line.Role == core.RoleUser && line.Parts[0].Text == "а пока поговорим" {
				queued++
			}
		}
		// реплика ушла из очереди в лог ровно один раз
		if queued == 1 {
			pending, err := built.Store.PendingCount(ctx, "c-compact")
			if err != nil {
				t.Fatalf("pending count: %v", err)
			}
			if pending == 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued reply was not answered: %+v", lines)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// провайдер собирается из конфигурации без сети: адаптер ядра плюс свой транспорт
func TestGatewayClientIsBuiltFromConfig(t *testing.T) {
	client, err := gatewayClient(config.LLM{
		BaseURL: "https://gateway.example/v1",
		APIKey:  config.Secret("key"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("gateway client: %v", err)
	}
	if client == nil {
		t.Fatal("gateway client is nil")
	}
}

// подробность приходит в контекст того же хода: прогон генерации идёт до сборки промпта
func TestQuietConversationGetsAGeneratedDetail(t *testing.T) {
	model := &llm.ScriptedClient{Responses: []llm.Response{
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{
			Kind: "tool_call",
			ToolCall: &core.ToolCall{
				ID: "gen-1", Name: "create_life_event",
				Arguments: json.RawMessage(`{"text":"Весь вечер разбирала коробки.","mood_impact":{"valence":0.1}}`),
			},
		}}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "принято"}}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "разбирала коробки"}}}},
	}}
	cfg := testConfig()
	cfg.Life.QuietHours = 2
	built := newTestAppWith(t, cfg, model)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-gen", "c-gen", "чем занималась")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	notes, err := built.Store.NoteLines(ctx, turn.ConversationID, 20)
	if err != nil {
		t.Fatalf("note lines: %v", err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "Весь вечер разбирала коробки.") {
		t.Fatalf("note lines = %v, want the generated detail", notes)
	}
	// второй прогон модели получил заметку в системном промпте этого же хода
	requests := model.Requests
	if len(requests) < 2 {
		t.Fatalf("provider calls = %d, want the generation run and the turn", len(requests))
	}
	turnRequest, found := findRequest(requests, "чем занималась")
	if !found {
		t.Fatalf("the turn never reached the provider: %d calls", len(requests))
	}
	if !strings.Contains(turnRequest.Messages[0].Parts[0].Text, "Весь вечер разбирала коробки.") {
		t.Fatalf("system prompt of the turn does not carry the note: %+v", turnRequest.Messages[0])
	}
	page, _, err := built.Store.LoadHistoryPage(ctx, turn.ConversationID, "", 50)
	if err != nil {
		t.Fatalf("load history page: %v", err)
	}
	for _, message := range page {
		if message.Source == "machine" {
			t.Fatalf("generated detail is published: %+v", message)
		}
	}
}

// модель, которая не зовёт тул, оставляет ход без заметки и без падения переписки
func TestGenerationWithoutAToolCallLeavesNoNote(t *testing.T) {
	model := &llm.ScriptedClient{Responses: []llm.Response{
		spoken("сначала подумаю"),
		spoken("и ещё подумаю"),
		spoken("разбирала коробки"),
	}}
	cfg := testConfig()
	cfg.Life.QuietHours = 2
	built := newTestAppWith(t, cfg, model)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-silent", "c-silent", "чем занималась")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	notes, err := built.Store.NoteLines(ctx, turn.ConversationID, 20)
	if err != nil {
		t.Fatalf("note lines: %v", err)
	}
	if len(notes) != 0 {
		t.Fatalf("note lines = %v, want none without a tool call", notes)
	}
	history, err := built.Store.LoadHistory(ctx, turn.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history = %d messages, want the answer to reach the dialog", len(history))
	}
	// прогон генерации был и упёрся в лимит турнов: иначе тест ничего не проверяет
	generationRuns := 0
	for _, request := range model.Requests {
		for _, message := range request.Messages {
			if message.Role == core.RoleSystem && strings.HasPrefix(message.Parts[0].Text, "You invent what happened") {
				generationRuns++
				break
			}
		}
	}
	if generationRuns != 1 {
		t.Fatalf("generation runs = %d, want the job to have run and ended without a result", generationRuns)
	}
}

// сквозной сценарий: событие выпало, опубликовано, и модель отвечает уже с заметкой
func TestPublishedEventReachesTheAnswer(t *testing.T) {
	model := &llm.ScriptedClient{Responses: []llm.Response{spoken("кресла вывезли, стало гулко")}}
	built := newTestApp(t, model)
	ctx := context.Background()
	// событие ссылается на место по идентификатору: справочник нужен до публикации
	if err := built.Store.SaveCity(ctx, city.Profile{
		Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru",
	}); err != nil {
		t.Fatalf("seed city: %v", err)
	}
	if err := built.Store.SaveCityPlace(ctx, city.Place{ID: "avrora", Name: "Кинотеатр «Аврора»", Kind: "work"}, "spb"); err != nil {
		t.Fatalf("seed place: %v", err)
	}
	snapshot := life.Snapshot{
		Arcs: []life.Arc{{ID: "turn-arc", Title: "Ремонт", Active: true}},
		Events: []life.Event{{
			ID: "turn-event", ArcID: "turn-arc", Kind: life.KindWork,
			Text: "Во втором зале вывезли кресла.", PlaceSlug: "avrora",
			ChancePerHour: 1, Active: true, TellUser: true,
		}},
	}
	if err := built.Store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed life: %v", err)
	}
	// диалог и прошлый слот нужны до хода: пустой слот в прошлом часе даёт событию выпасть
	if err := built.Store.CreateConversation(ctx, core.Conversation{ID: "c-life", UserID: "u-life"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	anchor := life.SlotOf(time.Now(), time.UTC).Add(-time.Hour)
	if _, _, err := built.Store.RecordLifeSlot(ctx, "c-life", life.Decision{SlotAt: anchor, Outcome: life.OutcomeNone}); err != nil {
		t.Fatalf("anchor slot: %v", err)
	}

	turn, err := built.Chat.Send(ctx, "u-life", "c-life", "что нового дома")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	page, _, err := built.Store.LoadHistoryPage(ctx, turn.ConversationID, "", 50)
	if err != nil {
		t.Fatalf("load history page: %v", err)
	}
	published := false
	for _, message := range page {
		if message.Source != "machine" {
			continue
		}
		published = true
		if !strings.Contains(message.Message.Parts[0].Text, "Во втором зале вывезли кресла.") {
			t.Fatalf("machine message = %+v", message)
		}
	}
	if !published {
		t.Fatal("event was never published")
	}

	turnRequest, found := findRequest(model.Requests, "что нового дома")
	if !found {
		t.Fatalf("the turn never reached the provider: %d calls", len(model.Requests))
	}
	if !noteReachedThePrompt(turnRequest, "Во втором зале вывезли кресла.; место: avrora") {
		t.Fatalf("the note did not reach the prompt before the reply: %+v", turnRequest.Messages)
	}
}
