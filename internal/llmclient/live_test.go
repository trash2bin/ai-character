//go:build live

// Живая проверка адаптера против реального шлюза: запускается только с тегом live
// и переменными LLM_BASE_URL, LLM_API_KEY, LLM_CHAT_MODEL в окружении.
package llmclient

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
)

func liveClient(t *testing.T) (*Client, string) {
	t.Helper()
	base, key, model := os.Getenv("LLM_BASE_URL"), os.Getenv("LLM_API_KEY"), os.Getenv("LLM_CHAT_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("LLM_BASE_URL, LLM_API_KEY and LLM_CHAT_MODEL are required")
	}
	client, err := New(Config{BaseURL: base, APIKey: key, HeaderTimeout: 30 * time.Second})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client, model
}

func TestLiveTextAndUsage(t *testing.T) {
	client, model := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var text strings.Builder
	response, err := client.Stream(ctx, llm.Request{
		Model:          model,
		ThinkingEffort: "low",
		Messages: []core.Message{
			{Role: core.RoleSystem, Parts: []core.Part{{Kind: "text", Text: "Answer in one short sentence."}}},
			{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "Say hello to a cat named Barsik."}}},
		},
	}, func(event llm.StreamEvent) error {
		if event.Kind == core.EventText {
			text.WriteString(event.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	t.Logf("text=%q request_id=%q usage=%+v", text.String(), response.ProviderRequestID, response.Usage)
	if text.Len() == 0 {
		t.Fatal("no text arrived")
	}
	if response.Usage.InputTokens == 0 || response.Usage.OutputTokens == 0 {
		t.Fatalf("usage = %+v, want reported tokens", response.Usage)
	}
}

func TestLiveToolCall(t *testing.T) {
	client, model := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	response, err := client.Stream(ctx, llm.Request{
		Model: model,
		Messages: []core.Message{
			{Role: core.RoleSystem, Parts: []core.Part{{Kind: "text", Text: "Call the tool when the user states a fact about themselves."}}},
			{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "My cat is named Barsik. Remember that."}}},
		},
		Tools: []core.ToolDef{{
			Name:        "remember_fact",
			Description: "Remember a durable fact about the user.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`),
		}},
	}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	for _, part := range response.Message.Parts {
		if part.ToolCall == nil {
			continue
		}
		t.Logf("tool=%q id=%q args=%s", part.ToolCall.Name, part.ToolCall.ID, part.ToolCall.Arguments)
		if part.ToolCall.ID == "" {
			t.Fatal("provider sent a tool call without id")
		}
		if !json.Valid(part.ToolCall.Arguments) {
			t.Fatalf("arguments are not valid JSON: %s", part.ToolCall.Arguments)
		}
		return
	}
	t.Fatalf("no tool call arrived, parts=%+v", response.Message.Parts)
}

func TestLiveFinalTurnForbidsCalls(t *testing.T) {
	client, model := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	response, err := client.Stream(ctx, llm.Request{
		Model: model,
		Final: true,
		Messages: []core.Message{
			{Role: core.RoleSystem, Parts: []core.Part{{Kind: "text", Text: "Answer in one short sentence, do not call tools."}}},
			{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "My cat is named Barsik."}}},
		},
		Tools: []core.ToolDef{{
			Name:        "remember_fact",
			Description: "Remember a durable fact about the user.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		}},
	}, func(llm.StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	for _, part := range response.Message.Parts {
		if part.ToolCall != nil {
			t.Fatalf("final turn returned a tool call: %+v", part.ToolCall)
		}
	}
	t.Logf("final text=%+v usage=%+v", response.Message.Parts, response.Usage)
}
