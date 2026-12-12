// Канон в живом приложении: сессия стартует с собранным промптом, первая реплика не дублируется.
package app

import (
	"context"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
)

func TestSessionStartsWithCharacterPrompt(t *testing.T) {
	model := &llm.ScriptedClient{
		Responses: []llm.Response{{
			Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "ладно"}}},
		}},
		Events: [][]llm.StreamEvent{{{Kind: core.EventText, Text: "ладно"}}},
	}
	built := newTestApp(t, model)
	snapshot := seedCanon(t, built)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-1", "c-1", "привет")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	waitForTurn(t, built, turn.SessionID)

	if len(model.Requests) == 0 {
		t.Fatal("provider was not called")
	}
	prompt := systemPrompt(model.Requests[0].Messages)
	for _, marker := range []string{"Ты живой человек", snapshot.Profile.Name, "Марина Гусева", "Правила, которые ты держишь"} {
		if !strings.Contains(prompt, marker) {
			t.Fatalf("prompt has no %q:\n%s", marker, prompt)
		}
	}
	version, err := built.Store.SessionProfileVersion(ctx, turn.SessionID)
	if err != nil {
		t.Fatalf("session version: %v", err)
	}
	if version == 0 {
		t.Fatal("session has no profile version")
	}
}

func TestOpeningComesFromCanonOnce(t *testing.T) {
	built := newTestApp(t, &llm.ScriptedClient{})
	snapshot := seedCanon(t, built)
	ctx := context.Background()

	first, err := built.Chat.Opening(ctx, "u-1", "c-open")
	if err != nil {
		t.Fatalf("opening: %v", err)
	}
	if first.Text != snapshot.Profile.Greeting {
		t.Fatalf("opening = %q, want the canon greeting", first.Text)
	}
	again, err := built.Chat.Opening(ctx, "u-1", "c-open")
	if err != nil {
		t.Fatalf("opening again: %v", err)
	}
	if again.Seq != first.Seq || again.Text != first.Text {
		t.Fatalf("second opening = %+v, want %+v", again, first)
	}
	page, err := built.Chat.History(ctx, "u-1", "c-open", "", 0)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("history has %d messages, want 1", len(page.Messages))
	}
}

func TestOpeningBelongsToOwner(t *testing.T) {
	built := newTestApp(t, &llm.ScriptedClient{})
	seedCanon(t, built)
	ctx := context.Background()

	if _, err := built.Chat.Opening(ctx, "u-1", "c-open"); err != nil {
		t.Fatalf("opening: %v", err)
	}
	if _, err := built.Chat.Opening(ctx, "u-2", "c-open"); err == nil {
		t.Fatal("another user opened someone else's conversation")
	}
}

func systemPrompt(messages []core.Message) string {
	for _, message := range messages {
		if message.Role != core.RoleSystem {
			continue
		}
		var text strings.Builder
		for _, part := range message.Parts {
			text.WriteString(part.Text)
		}
		return text.String()
	}
	return ""
}
