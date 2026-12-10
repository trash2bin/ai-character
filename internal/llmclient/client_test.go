// Тесты адаптера на поддельном провайдере: поток, ошибки, форма запроса и границы диалекта.
package llmclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	return newTestClientWithLogger(t, handler, slog.New(slog.DiscardHandler))
}

func newTestClientWithLogger(t *testing.T, handler http.HandlerFunc, logger *slog.Logger) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(Config{BaseURL: server.URL, APIKey: "test-key", HTTPClient: server.Client(), Logger: logger})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func serveStream(t *testing.T, body string, sink *map[string]any) *Client {
	t.Helper()
	return newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if sink != nil {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, sink)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	})
}

func TestStreamAssemblesTextThinkingAndToolCall(t *testing.T) {
	var body map[string]any
	client := serveStream(t, streamBody, &body)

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
	if messages, _ := body["messages"].([]any); len(messages) != 2 {
		t.Fatalf("messages = %v, want system and user", messages)
	}
	if thinking.String() != "думаю" || text.String() != "Привет, мир" {
		t.Fatalf("thinking = %q, text = %q", thinking.String(), text.String())
	}
	if len(kinds) < 2 || kinds[0] != core.EventThinking || kinds[1] != core.EventText {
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
	var reported interface{ ProviderWait() time.Duration }
	if !errors.As(err, &reported) || reported.ProviderWait() != 7*time.Second {
		t.Fatalf("provider wait = %v, want 7s", err)
	}
}

func TestFinalRequestKeepsToolsButForbidsCalls(t *testing.T) {
	var body map[string]any
	client := serveStream(t, "data: {\"id\":\"req-2\",\"choices\":[{\"delta\":{\"content\":\"готово\"}}]}\n\ndata: [DONE]\n\n", &body)
	_, err := client.Stream(context.Background(), llm.Request{
		Model:    "m",
		Final:    true,
		Messages: []core.Message{{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "итог"}}}},
		Tools:    []core.ToolDef{{Name: "kept", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if body["tool_choice"] != "none" {
		t.Fatalf("tool_choice = %v, want none", body["tool_choice"])
	}
	if _, ok := body["tools"]; !ok {
		t.Fatal("final request lost the tools list")
	}
}

func TestStreamSynthesizesMissingToolCallID(t *testing.T) {
	client := serveStream(t, `data: {"id":"req-3","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"recall","arguments":"{}"}}]}}]}

data: [DONE]

`, nil)
	response, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	call := response.Message.Parts[0].ToolCall
	if call == nil || call.ID != "call_req-3_0" {
		t.Fatalf("tool call = %+v, want a synthesized id", call)
	}
}

func TestStreamRejectsTruncatedResponse(t *testing.T) {
	for _, reason := range []string{"length", "content_filter"} {
		client := serveStream(t, `data: {"id":"req-4","choices":[{"delta":{"content":"обрыв"},"finish_reason":"`+reason+`"}]}

data: [DONE]

`, nil)
		_, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("finish reason %s gave error %v, want the reason named", reason, err)
		}
	}
}

func TestStreamWarnsWhenUsageIsMissing(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	client := newTestClientWithLogger(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {\"id\":\"req-5\",\"choices\":[{\"delta\":{\"content\":\"ответ\"}}]}\n\ndata: [DONE]\n\n")
	}, logger)
	response, err := client.Stream(context.Background(), llm.Request{Model: "m", SessionID: "s-1"}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if response.Usage.InputTokens != 0 || response.Usage.OutputTokens != 0 {
		t.Fatalf("usage = %+v, want zeros", response.Usage)
	}
	if !strings.Contains(logged.String(), "did not report usage") {
		t.Fatalf("log = %s, want a usage warning", logged.String())
	}
}

func TestStreamJoinsMultilinePayload(t *testing.T) {
	client := serveStream(t, "data: {\"id\":\"req-6\",\ndata: \"choices\":[{\"delta\":{\"content\":\"склейка\"}}]}\n\ndata: [DONE]\n\n", nil)
	response, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if got := response.Message.Parts[0].Text; got != "склейка" {
		t.Fatalf("text = %q, want the joined payload", got)
	}
}

func TestStreamUsesFirstChoiceOnly(t *testing.T) {
	client := serveStream(t, `data: {"id":"req-7","choices":[{"delta":{"content":"A"}},{"delta":{"content":"B"}}]}

data: [DONE]

`, nil)
	response, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if got := response.Message.Parts[0].Text; got != "A" {
		t.Fatalf("text = %q, want the first choice", got)
	}
}

func TestStreamSkipsGarbageLines(t *testing.T) {
	client := serveStream(t, "data: not json\n\ndata: {\"id\":\"req-8\",\"choices\":[{\"delta\":{\"content\":\"ок\"}}]}\n\ndata: [DONE]\n\n", nil)
	response, err := client.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if got := response.Message.Parts[0].Text; got != "ок" {
		t.Fatalf("text = %q", got)
	}
}

func TestStreamRejectsThinkingBudget(t *testing.T) {
	client := serveStream(t, "", nil)
	_, err := client.Stream(context.Background(), llm.Request{Model: "m", ThinkingBudget: 512}, func(llm.StreamEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "thinking budget") {
		t.Fatalf("error = %v, want a thinking budget refusal", err)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	cases := []struct {
		name   string
		config Config
		want   string
	}{
		{"relative url", Config{BaseURL: "/v1", APIKey: "k"}, "not absolute"},
		{"no key", Config{BaseURL: "https://host/v1"}, "API key"},
		{"client and timeout", Config{BaseURL: "https://host", APIKey: "k", HTTPClient: http.DefaultClient, HeaderTimeout: time.Second}, "not both"},
	}
	for _, test := range cases {
		_, err := New(test.config)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: error = %v, want %q", test.name, err, test.want)
		}
	}
}

func TestChatEndpointKeepsPrefix(t *testing.T) {
	cases := map[string]string{
		"https://polza.ai/api/v1":                  "https://polza.ai/api/v1/chat/completions",
		"https://polza.ai/api/v1/":                 "https://polza.ai/api/v1/chat/completions",
		"https://polza.ai/api/v1/chat/completions": "https://polza.ai/api/v1/chat/completions",
		"https://gateway.local":                    "https://gateway.local/chat/completions",
	}
	for base, want := range cases {
		got, err := chatEndpoint(base)
		if err != nil {
			t.Fatalf("endpoint %s: %v", base, err)
		}
		if got != want {
			t.Fatalf("endpoint %s = %s, want %s", base, got, want)
		}
	}
}

func TestEncodeMessagesSplitsToolResults(t *testing.T) {
	encoded := encodeMessages([]core.Message{
		{Role: core.RoleAssistant, Parts: []core.Part{
			{Kind: "text", Text: "запоминаю"},
			{Kind: "tool_call", ToolCall: &core.ToolCall{ID: "call-1", Name: "remember_fact", Arguments: json.RawMessage(`{"text":"кот"}`)}},
		}},
		{Role: core.RoleTool, Parts: []core.Part{
			{Kind: "tool_result", ToolResult: &core.ToolResult{CallID: "call-1", Output: json.RawMessage(`"готово"`)}},
		}},
	})
	if len(encoded) != 2 {
		t.Fatalf("encoded = %d messages, want assistant and tool", len(encoded))
	}
	assistant, _ := encoded[0].(map[string]any)
	if assistant["role"] != "assistant" || assistant["content"] != "запоминаю" {
		t.Fatalf("assistant = %v", assistant)
	}
	if calls, _ := assistant["tool_calls"].([]any); len(calls) != 1 {
		t.Fatalf("tool calls = %v", assistant["tool_calls"])
	}
	result, _ := encoded[1].(map[string]any)
	if result["role"] != "tool" || result["tool_call_id"] != "call-1" || result["content"] != "готово" {
		t.Fatalf("tool result = %v, want the unwrapped text", result)
	}
}

func TestEncodeToolCallAndResultContent(t *testing.T) {
	call := encodeToolCall(&core.ToolCall{ID: "c", Name: "n"})
	function, _ := call["function"].(map[string]any)
	if function["arguments"] != "{}" {
		t.Fatalf("empty arguments = %v, want {}", function["arguments"])
	}
	if got := resultContent(&core.ToolResult{Output: json.RawMessage(`{"a":1}`)}); got != `{"a":1}` {
		t.Fatalf("object content = %q", got)
	}
	if got := resultContent(&core.ToolResult{Error: "сбой", Output: json.RawMessage(`"ok"`)}); got != "сбой" {
		t.Fatalf("error content = %q, want the error", got)
	}
	if got := resultContent(&core.ToolResult{}); got != "" {
		t.Fatalf("empty content = %q", got)
	}
}
