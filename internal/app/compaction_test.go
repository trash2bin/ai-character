// Тест вложенного прогона сводки: без вызова тула сводка не применяется, причина в журнале.
package app

import (
	"context"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/compaction"
)

func spoken(text string) llm.Response {
	return llm.Response{Message: core.Message{
		Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: text}},
	}}
}

func TestCompactionWithoutASummaryCallLeavesNoSummary(t *testing.T) {
	// модель отвечает текстом и ни разу не зовёт save_summary или note_important
	model := &llm.ScriptedClient{Responses: []llm.Response{
		spoken("раз"), spoken("два"), spoken("три"), spoken("размышляю"), spoken("размышляю"),
	}}
	built := newTestApp(t, model)
	ctx := context.Background()
	built.Compaction.Settings = compaction.Settings{
		SoftTokens: 20000, HardTokens: 25000, TailMessages: 1, TailBudgetTokens: 2000,
		MaxNotes: 20, MaxThreads: 2, MaxNarrative: 60, Idle: time.Minute, Tick: time.Minute,
	}
	for _, phrase := range []string{"первое", "второе", "третье"} {
		turn, err := built.Chat.Send(ctx, "u-summary", "c-summary", phrase)
		if err != nil {
			t.Fatalf("send %q: %v", phrase, err)
		}
		waitForTurn(t, built, turn.SessionID)
	}
	// два турна вложенного прогона и ни одного вызова тула-результата
	built.Store.SetSummaryBudget(core.Budget{
		MaxTurns: 2, MaxCostUSD: 1, MaxToolCalls: 5, MaxDurationMillis: time.Minute.Milliseconds(),
		Thinking: core.ThinkingMedium, Model: "test-model", Pool: "paid",
	})
	if err := built.Compaction.Compact(ctx, "c-summary", compaction.TriggerHard); err == nil {
		t.Fatal("compaction without a summary call is reported as success")
	}
	if _, ok, err := built.Store.ActiveSummary(ctx, "c-summary"); err != nil || ok {
		t.Fatalf("summary appeared without a call: ok = %v, err = %v", ok, err)
	}
	runs, err := built.Compaction.Runs(ctx, "c-summary", 10)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 1 || runs[0].Error == "" {
		t.Fatalf("runs = %+v, want one failed run with a reason", runs)
	}
	// переписка цела: сообщения на месте, следующая сессия собирает контекст из хвоста
	page, err := built.Chat.History(ctx, "u-summary", "c-summary", "", 50)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 6 {
		t.Fatalf("visible log = %d messages, want six", len(page.Messages))
	}
}
