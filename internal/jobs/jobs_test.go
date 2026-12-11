package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
	"github.com/trash2bin/agentygo/meter"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/tools"
)

func budget(maxTurns int) core.Budget {
	return core.Budget{
		MaxTurns:          maxTurns,
		MaxToolCalls:      10,
		MaxCostUSD:        1,
		MaxDurationMillis: 60000,
		Model:             "job-model",
		Pool:              "paid",
	}
}

func newRunner(t *testing.T, client llm.Client, maxTurns int) *Runner {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	storage := store.NewMemory(budget(maxTurns))
	registry := NewRegistry()
	service, err := agent.NewService(agent.Dependencies{
		LLM:           client,
		Tools:         registry.Provider,
		Sessions:      storage,
		Plans:         storage,
		SessionSink:   storage,
		UsageSink:     storage,
		Conversations: storage,
		Guard:         agent.NilGuard{},
		Meter:         meter.NewMemory(),
		Logger:        log,
	})
	if err != nil {
		t.Fatalf("assemble service: %v", err)
	}
	if err := service.RegisterFront("web"); err != nil {
		t.Fatalf("register front: %v", err)
	}
	return &Runner{Service: service, Front: "web", Registry: registry, Logger: log}
}

func resultSpec() ResultSpec {
	return ResultSpec{
		Name:          "submit_summary",
		Description:   "Отдать готовую сводку.",
		Schema:        json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
		TimeoutMillis: 5000,
		Validate: func(args json.RawMessage) error {
			var parsed struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(args, &parsed); err != nil {
				return err
			}
			if strings.TrimSpace(parsed.Text) == "" {
				return errEmptyText
			}
			return nil
		},
	}
}

var errEmptyText = &jsonError{"text must not be empty"}

type jsonError struct{ message string }

func (e *jsonError) Error() string { return e.message }

func call(name, id, args string) core.Part {
	return core.Part{Kind: "tool_call", ToolCall: &core.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}}
}

func answer(text string) core.Part {
	return core.Part{Kind: "text", Text: text}
}

func spec() Spec {
	return Spec{
		Kind:           "summary",
		ConversationID: "c-1",
		Prompt:         "Собери сводку.",
		Result:         resultSpec(),
	}
}

func TestRunReturnsValidatedResult(t *testing.T) {
	client := &llm.ScriptedClient{Responses: []llm.Response{
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("submit_summary", "c1", `{"text":"кратко"}`)}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{answer("готово")}}},
	}}
	runner := newRunner(t, client, 4)
	result, err := runner.Run(context.Background(), spec())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if string(result) != `{"text":"кратко"}` {
		t.Fatalf("result = %s", result)
	}
	if len(client.Requests) != 2 {
		t.Fatalf("provider calls = %d, want the call and the closing turn", len(client.Requests))
	}
	messages := client.Requests[0].Messages
	if last := messages[len(messages)-1]; last.Parts[0].Text != "Собери сводку." {
		t.Fatalf("prompt = %q", last.Parts[0].Text)
	}
	if got := UserID("summary", "c-1"); got != "job:summary:c-1" {
		t.Fatalf("job addressed as %q", got)
	}
}

func TestRunLetsModelFixArguments(t *testing.T) {
	client := &llm.ScriptedClient{Responses: []llm.Response{
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("submit_summary", "c1", `{"text":""}`)}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("submit_summary", "c2", `{"text":"исправлено"}`)}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{answer("готово")}}},
	}}
	runner := newRunner(t, client, 4)
	result, err := runner.Run(context.Background(), spec())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if string(result) != `{"text":"исправлено"}` {
		t.Fatalf("result = %s", result)
	}
	if len(client.Requests) != 3 {
		t.Fatalf("provider calls = %d, want a retry after the rejected arguments", len(client.Requests))
	}
	second := client.Requests[1].Messages
	last := second[len(second)-1]
	if last.Parts[0].ToolResult == nil || last.Parts[0].ToolResult.Error == "" {
		t.Fatalf("model did not receive the validation error: %+v", last.Parts[0])
	}
}

func TestRunFailsWhenTurnsRunOut(t *testing.T) {
	note := func(core.SessionRef) tools.Handler { return recorder{} }
	client := &llm.ScriptedClient{Responses: []llm.Response{
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("note", "c1", `{}`)}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("note", "c2", `{}`)}}},
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{call("note", "c3", `{}`)}}},
	}}
	runner := newRunner(t, client, 2)
	run := spec()
	run.Extra = []tools.Builder{note}
	result, err := runner.Run(context.Background(), run)
	if err == nil {
		t.Fatal("job without a result was reported as successful")
	}
	if result != nil {
		t.Fatalf("result = %s, want none", result)
	}
}

func TestRunFailsWithoutResultTool(t *testing.T) {
	client := &llm.ScriptedClient{Responses: []llm.Response{
		{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{answer("не буду")}}},
	}}
	runner := newRunner(t, client, 2)
	if _, err := runner.Run(context.Background(), spec()); err == nil {
		t.Fatal("job without a result was reported as successful")
	}
}

type recorder struct{}

func (recorder) Def() core.ToolDef {
	return core.ToolDef{
		Name:          "note",
		Description:   "Заметка.",
		InputSchema:   json.RawMessage(`{"type":"object"}`),
		TimeoutMillis: 5000,
	}
}

func (recorder) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

// объявление тула строится из типа, а не из рукописной схемы
func TestResultSchemaComesFromTheType(t *testing.T) {
	type args struct {
		Text  string `json:"text" jsonschema:"description=Что сказать"`
		Level string `json:"level" jsonschema:"enum=low,enum=high"`
		Count int    `json:"count" jsonschema:"minimum=1"`
	}
	spec, err := Result[args]("probe", "проверка", 1000, func(in args) error {
		if in.Text == "" {
			return errors.New("text is empty")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("result spec: %v", err)
	}
	for _, want := range []string{
		`"additionalProperties":false`,
		`"required":["text","level","count"]`,
		`"enum":["low","high"]`,
		`"minimum":1`,
	} {
		if !strings.Contains(string(spec.Schema), want) {
			t.Fatalf("schema misses %s: %s", want, spec.Schema)
		}
	}
	if err := spec.Validate(json.RawMessage(`{"text":"привет","level":"high","count":2}`)); err != nil {
		t.Fatalf("valid arguments refused: %v", err)
	}
	if err := spec.Validate(json.RawMessage(`{"text":"","level":"high","count":2}`)); err == nil {
		t.Fatal("empty text accepted")
	}
}
