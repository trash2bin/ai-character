// Интеграционный тест сборки: сессия проходит на подставном провайдере и пишется в базу.
package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/dbtest"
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
	}
}

func newTestApp(t *testing.T, client llm.Client) *App {
	t.Helper()
	built, err := New(Deps{
		Config: testConfig(),
		Pool:   dbtest.Pool(t),
		Log:    slog.New(slog.DiscardHandler),
		Client: client,
	})
	if err != nil {
		t.Fatalf("assemble app: %v", err)
	}
	return built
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
