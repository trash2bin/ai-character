// Тесты границ: хвост без последней реплики и «сжатие поможет» на пороге.
package compaction

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"
)

func callMessage(id string) core.Message {
	return core.Message{Role: core.RoleAssistant, Parts: []core.Part{{
		Kind: "tool_call", ToolCall: &core.ToolCall{ID: id, Name: "set_mood"},
	}}}
}

func resultMessage(id string) core.Message {
	return core.Message{Role: core.RoleTool, Parts: []core.Part{{
		Kind: "tool_result", ToolResult: &core.ToolResult{CallID: id, Name: "set_mood"},
	}}}
}

// хвост не может оказаться пустым: последняя реплика остаётся всегда, даже если это
// результат инструмента, и тогда в хвост попадает его вызов
func TestTailIsNeverEmpty(t *testing.T) {
	cases := []struct {
		name     string
		messages []core.Message
		count    int
		budget   int
		want     []core.Role
	}{
		{
			name:     "count keeps only the tool result",
			messages: []core.Message{message(core.RoleUser, "старое"), callMessage("1"), resultMessage("1")},
			count:    1, budget: 1000,
			want: []core.Role{core.RoleAssistant, core.RoleTool},
		},
		{
			name:     "budget keeps only the tool result",
			messages: []core.Message{message(core.RoleUser, "старое"), callMessage("1"), resultMessage("1")},
			count:    20, budget: 1,
			want: []core.Role{core.RoleAssistant, core.RoleTool},
		},
		{
			name:     "single message dialog",
			messages: []core.Message{message(core.RoleUser, "привет")},
			count:    1, budget: 1000,
			want: []core.Role{core.RoleUser},
		},
	}
	for _, c := range cases {
		tail := Tail(c.messages, c.count, c.budget)
		if len(tail) == 0 {
			t.Fatalf("%s: tail is empty, the model gets no newest reply", c.name)
		}
		if len(tail) != len(c.want) {
			t.Fatalf("%s: tail = %d messages, want %d", c.name, len(tail), len(c.want))
		}
		for i, role := range c.want {
			if tail[i].Role != role {
				t.Fatalf("%s: tail[%d] role = %q, want %q", c.name, i, tail[i].Role, role)
			}
		}
	}
}

// сжатие пропускается, когда промпт, хвост и предел сводки не влезают в мягкий порог:
// ровно на пороге уже бесполезно, на токен ниже — ещё полезно
func TestCompactionStopsAtTheSoftThreshold(t *testing.T) {
	settings := testSettings()
	// filledStore: десять реплик по 150 символов, хвост из двух даёт 100 токенов
	tailTokens := 2 * Tokens(strings.Repeat("я", 150))
	reserve := SummaryReserve(settings)
	cases := []struct {
		name       string
		promptToks int
		skipped    bool
	}{
		{"prompt fills the threshold exactly", settings.SoftTokens - tailTokens - reserve, true},
		{"prompt one token below", settings.SoftTokens - tailTokens - reserve - 1, false},
	}
	for _, c := range cases {
		store := filledStore(t)
		service := newService(store, &fakeRunner{summary: "жили были"}, settings)
		service.Prompter = fixedPrompt{text: strings.Repeat("я", c.promptToks*runesPerToken)}
		err := service.Compact(context.Background(), "c1", TriggerHard)
		if c.skipped {
			if !errors.Is(err, ErrNotNeeded) {
				t.Fatalf("%s: %v", c.name, err)
			}
			if store.summary != nil {
				t.Fatalf("%s: summary is written although the reserve does not fit", c.name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if store.summary == nil {
			t.Fatal("summary is not written below the threshold")
		}
		// обещанный гистерезис: после сжатия оценка ниже мягкого порога
		if after := Estimate(service.Prompter.(fixedPrompt).text, store.summary, nil); after >= settings.SoftTokens {
			t.Fatalf("%s: estimate after compaction = %d, want below %d", c.name, after, settings.SoftTokens)
		}
	}
}
