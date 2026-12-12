// Сквозной сценарий памяти: модель пишет факт, в следующей сессии он в контексте и находится поиском.
package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/memory"
)

// подставной провайдер эмбеддингов: один и тот же вектор на любой текст
func embeddingServer(t *testing.T) *httptest.Server {
	t.Helper()
	vector := make([]float64, 1536)
	vector[0] = 1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode embedding request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := make([]map[string]any, 0, len(request.Input))
		for index := range request.Input {
			items = append(items, map[string]any{"index": index, "embedding": vector})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": items})
	}))
	t.Cleanup(server.Close)
	return server
}

func memoryConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := testConfig()
	cfg.Embedding = config.Embedding{
		BaseURL: embeddingServer(t).URL, Model: "test-embed", Dims: 1536, Timeout: 5 * time.Second,
	}
	cfg.Memory = config.Memory{
		MaxCallsPerSession: 5, MaxFacts: 50, SearchLimit: 5, MinSimilarity: 0.25, EpisodeMessages: 6,
	}
	return cfg
}

func toolCallClient(calls ...core.ToolCall) *llm.ScriptedClient {
	model := &llm.ScriptedClient{}
	for _, call := range calls {
		model.Responses = append(model.Responses, llm.Response{Message: core.Message{
			Role:  core.RoleAssistant,
			Parts: []core.Part{{Kind: "tool_call", ToolCall: &call}},
		}})
	}
	return model
}

func callOf(t *testing.T, name string, args any) core.ToolCall {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("encode arguments: %v", err)
	}
	return core.ToolCall{ID: "call-" + name, Name: name, Arguments: raw}
}

// человек рассказал о себе, в новой сессии персонаж это помнит и находит поиском
func TestMemoryReachesTheNextSessionAndSearch(t *testing.T) {
	model := toolCallClient(callOf(t, "memory_fact_write", map[string]any{
		"subject": "user", "property": "работа", "value": "фельдшер на скорой", "importance": 4,
	}))
	model.Responses = append(model.Responses, llm.Response{Message: core.Message{
		Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "Запомнила."}},
	}})
	// вторая сессия: модель ищет в памяти, потом отвечает
	search := callOf(t, "memory_search", map[string]any{"query": "кем я работаю"})
	model.Responses = append(model.Responses, llm.Response{Message: core.Message{
		Role: core.RoleAssistant, Parts: []core.Part{{Kind: "tool_call", ToolCall: &search}},
	}})
	model.Responses = append(model.Responses, llm.Response{Message: core.Message{
		Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "Ты фельдшер."}},
	}})

	built, err := New(Deps{
		Config: memoryConfig(t), Pool: dbtest.Pool(t), Log: slog.New(slog.DiscardHandler), Client: model,
	})
	if err != nil {
		t.Fatalf("assemble app: %v", err)
	}
	seedCanon(t, built)
	ctx := context.Background()

	first, err := built.Chat.Send(ctx, "u-memory", "c-memory-1", "я работаю фельдшером на скорой")
	if err != nil {
		t.Fatalf("send first: %v", err)
	}
	waitForTurn(t, built, first.SessionID)

	facts, err := built.Store.ListFacts(ctx, "u-memory")
	if err != nil {
		t.Fatalf("list facts: %v", err)
	}
	if len(facts) != 1 || facts[0].Value != "фельдшер на скорой" || facts[0].Subject != memory.SubjectUser {
		t.Fatalf("facts = %+v", facts)
	}

	second, err := built.Chat.Send(ctx, "u-memory", "c-memory-2", "напомни, кем я работаю")
	if err != nil {
		t.Fatalf("send second: %v", err)
	}
	waitForTurn(t, built, second.SessionID)

	// факт попал в контекст новой сессии до реплики человека
	request, found := findRequest(model.Requests, "напомни, кем я работаю")
	if !found {
		t.Fatal("the second turn never reached the provider")
	}
	if !strings.Contains(systemPromptOf(request), "фельдшер на скорой") {
		t.Fatalf("the fact is not in the context:\n%s", systemPromptOf(request))
	}
	// и поиск его нашёл: результат тула уходит в следующем запросе
	answer := model.Requests[len(model.Requests)-1]
	if !toolResultsContain(answer, "фельдшер на скорой") {
		t.Fatalf("the search returned nothing:\n%s", dumpRequest(answer))
	}
}

func systemPromptOf(request llm.Request) string {
	var text strings.Builder
	for _, message := range request.Messages {
		if message.Role != core.RoleSystem {
			continue
		}
		for _, part := range message.Parts {
			if part.Kind == "text" {
				text.WriteString(part.Text)
			}
		}
	}
	return text.String()
}

func toolResultsContain(request llm.Request, want string) bool {
	for _, message := range request.Messages {
		for _, part := range message.Parts {
			if part.Kind != "tool_result" || part.ToolResult == nil {
				continue
			}
			if strings.Contains(string(part.ToolResult.Output), want) || strings.Contains(part.ToolResult.Error, want) {
				return true
			}
		}
	}
	return false
}

func dumpRequest(request llm.Request) string {
	raw, _ := json.Marshal(request.Messages)
	return string(raw)
}

// эмбеддинги недоступны: поиск отдаёт ошибку, а ответ всё равно формируется
func TestSearchFailsWithoutEmbeddingsAndTheTurnSurvives(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	cfg := testConfig()
	cfg.Embedding = config.Embedding{BaseURL: broken.URL, Model: "test-embed", Dims: 1536, Timeout: 5 * time.Second}
	cfg.Memory = config.Memory{
		MaxCallsPerSession: 5, MaxFacts: 50, SearchLimit: 5, MinSimilarity: 0.25, EpisodeMessages: 6,
	}

	model := toolCallClient(callOf(t, "memory_search", map[string]any{"query": "кем я работаю"}))
	model.Responses = append(model.Responses, llm.Response{Message: core.Message{
		Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "Не получилось вспомнить, но я здесь."}},
	}})
	built, err := New(Deps{Config: cfg, Pool: dbtest.Pool(t), Log: slog.New(slog.DiscardHandler), Client: model})
	if err != nil {
		t.Fatalf("assemble app: %v", err)
	}
	seedCanon(t, built)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-broken", "c-broken", "кем я работаю?")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	history, err := built.Store.LoadHistory(ctx, turn.ConversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	lines := dialogMessages(history)
	last := lines[len(lines)-1]
	if last.Role != core.RoleAssistant || !strings.Contains(textOf(last), "Не получилось вспомнить") {
		t.Fatalf("the turn did not survive: %+v", lines)
	}
	// модель увидела отказ тула, а не пустую тишину
	if !toolResultsContain(model.Requests[len(model.Requests)-1], "embedding") {
		t.Fatalf("the tool did not report the failure:\n%s", dumpRequest(model.Requests[len(model.Requests)-1]))
	}
}

func textOf(message core.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		if part.Kind == "text" {
			text.WriteString(part.Text)
		}
	}
	return text.String()
}
