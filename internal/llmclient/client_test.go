// Тесты адаптера на поддельном провайдере: поток, ошибка и форма запроса.
package llmclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
)

const streamBody = `data: {"id":"req-1","choices":[{"delta":{"reasoning_content":"думаю"}}]}

data: {"id":"req-1","choices":[{"delta":{"content":"Привет"}}]}

data: {"id":"req-1","choices":[{"delta":{"content":", мир"}}]}

data: {"id":"req-1","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call-1","function":{"name":"remember_fact","arguments":"{\"text\":"}}]}}]}

data: {"id":"req-1","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"кот\"}"}}]}}]}

data: {"id":"req-1","choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":3},"completion_tokens_details":{"reasoning_tokens":2}}}

data: [DONE]

`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(Config{BaseURL: server.URL, APIKey: "test-key", HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func TestStreamAssemblesTextThinkingAndToolCall(t *testing.T) {
	var body map[string]any
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Path; got != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization = %q", got)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, streamBody)
	})

	var kinds []core.EventKind
	var thinking, text strings.Builder
	response, err := client.Stream(context.Background(), llm.Request{
		Model:          "test-model",
		ThinkingEffort: "medium",
		Messages: []core.Message{
			{Role: core.RoleSystem, Parts: []core.Part{{Kind: "text", Text: "ты персонаж"}}},
			{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "запомни про кота"}}},
		},
		Tools: []core.ToolDef{{
			Name:        "remember_fact",
			Description: "запомнить факт",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		}},
	}, func(event llm.StreamEvent) error {
		kinds = append(kinds, event.Kind)
		switch event.Kind {
		case core.EventThinking:
			thinking.WriteString(event.Text)
		case core.EventText:
			text.WriteString(event.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}

	if body["model"] != "test-model" || body["stream"] != true {
		t.Fatalf("request = %v, want model and stream", body)
	}
	if body["reasoning_effort"] != "medium" {
		t.Fatalf("reasoning_effort = %v, want medium", body["reasoning_effort"])
	}
	if _, ok := body["tools"]; !ok {
		t.Fatal("request carries no tools")
	}
	messages, _ := body["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %v, want system and user", messages)
	}

	if thinking.String() != "думаю" || text.String() != "Привет, мир" {
		t.Fatalf("thinking = %q, text = %q", thinking.String(), text.String())
	}
	if len(kinds) == 0 || kinds[0] != core.EventThinking || kinds[1] != core.EventText {
		t.Fatalf("event order = %v", kinds)
	}
	if response.ProviderRequestID != "req-1" {
		t.Fatalf("request id = %q", response.ProviderRequestID)
	}
	if response.Usage.InputTokens != 11 || response.Usage.OutputTokens != 7 ||
		response.Usage.ReasoningTokens != 2 || response.Usage.CacheReadTokens != 3 {
		t.Fatalf("usage = %+v", response.Usage)
	}
	if len(response.Message.Parts) != 2 {
		t.Fatalf("message parts = %+v, want text and tool call", response.Message.Parts)
	}
	call := response.Message.Parts[1].ToolCall
	if call == nil || call.Name != "remember_fact" || call.ID != "call-1" {
		t.Fatalf("tool call = %+v", call)
	}
	if string(call.Arguments) != `{"text":"кот"}` {
		t.Fatalf("arguments = %s", call.Arguments)
	}
}

func TestStreamReportsProviderError(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
	})
	_, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "rate limited") || !strings.Contains(err.Error(), "429") {
		t.Fatalf("error = %v, want status and provider message", err)
	}
}

func TestFinalRequestDropsTools(t *testing.T) {
	var body map[string]any
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = io.WriteString(w, "data: {\"id\":\"req-2\",\"choices\":[{\"delta\":{\"content\":\"готово\"}}]}\n\ndata: [DONE]\n\n")
	})
	_, err := client.Stream(context.Background(), llm.Request{
		Model:    "m",
		Final:    true,
		Messages: []core.Message{{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "итог"}}}},
		Tools:    []core.ToolDef{{Name: "ignored", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if _, ok := body["tools"]; ok {
		t.Fatalf("final request carries tools: %v", body["tools"])
	}
	if body["tool_choice"] != "none" {
		t.Fatalf("tool_choice = %v, want none", body["tool_choice"])
	}
}
