// Сквозной сценарий долгого диалога: два сжатия, откат и продолжение без потери лога.
package compaction_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/pgstore"
)

type stubRunner struct {
	narrative string
	fail      bool
	calls     int
	prompts   []string
}

func (s *stubRunner) Run(_ context.Context, spec jobs.Spec) (json.RawMessage, error) {
	s.calls++
	s.prompts = append(s.prompts, spec.Prompt)
	if s.fail {
		return nil, errGateway
	}
	if spec.Kind == "compaction-hint" {
		return json.RawMessage(`{"important":["обещала рассказать про кино"]}`), nil
	}
	return json.Marshal(map[string]any{
		"narrative":    s.narrative,
		"open_threads": []map[string]any{{"text": "обещала рассказать про кино", "status": "open", "since_seq": 1}},
	})
}

type gatewayError struct{}

func (gatewayError) Error() string { return "gateway is down" }

var errGateway = gatewayError{}

func e2eStore(t *testing.T, settings compaction.Settings) *pgstore.Store {
	t.Helper()
	store := pgstore.New(dbtest.Pool(t), slog.New(slog.NewTextHandler(io.Discard, nil)), core.Budget{MaxTurns: 5}, core.Budget{MaxTurns: 2})
	store.SetCompactionSettings(settings)
	return store
}

func e2eSettings() compaction.Settings {
	return compaction.Settings{
		SoftTokens: 400, HardTokens: 800,
		TailMessages: 4, TailBudgetTokens: 200,
		MaxNotes: 20, MaxThreads: 2, MaxNarrative: 60,
		Idle: 30 * time.Minute, Tick: time.Minute,
	}
}

// appendMessages пишет реплики в лог так же, как это делает ход.
func appendMessages(t *testing.T, store *pgstore.Store, conversationID string, from, to int) {
	t.Helper()
	ctx := context.Background()
	for i := from; i < to; i++ {
		role := core.RoleUser
		if i%2 == 1 {
			role = core.RoleAssistant
		}
		state := core.SessionState{
			ID:             "s-" + conversationID + "-" + itoa(i),
			ConversationID: conversationID,
			UserID:         "u1",
			Status:         core.StatusSucceeded,
			CommitSeq:      int64(i + 1),
			UpdatedAtUnix:  time.Now().Unix(),
		}
		message := core.Message{Role: role, Parts: []core.Part{{Kind: "text", Text: strings.Repeat("слово ", 20) + itoa(i)}}}
		if err := store.CommitTurn(ctx, state, []core.Message{message}); err != nil {
			t.Fatalf("commit %d: %v", i, err)
		}
	}
}

func itoa(value int) string {
	const digits = "0123456789"
	if value == 0 {
		return "0"
	}
	var out []byte
	for value > 0 {
		out = append([]byte{digits[value%10]}, out...)
		value /= 10
	}
	return string(out)
}

func TestLongDialogIsCompactedTwiceAndRolledBack(t *testing.T) {
	ctx := context.Background()
	settings := e2eSettings()
	store := e2eStore(t, settings)
	const conversationID = "c-long"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	appendMessages(t, store, conversationID, 0, 200)
	runner := &stubRunner{narrative: "первая сводка"}
	service := &compaction.Service{Store: store, Runner: runner, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Settings: settings}

	if err := service.MaybeCompact(ctx, conversationID); err != nil {
		t.Fatalf("first compaction: %v", err)
	}
	first, ok, err := store.ActiveSummary(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("active summary: %v, ok = %v", err, ok)
	}
	if first.CoversUntilSeq != 196 {
		t.Fatalf("first summary covers until %d, want the tail of four", first.CoversUntilSeq)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 5 {
		t.Fatalf("context = %d messages, want the summary and four tail messages", len(history))
	}
	// сводка покрыла всё, кроме хвоста: лог при этом не изменился
	page, _, err := store.LoadHistoryPage(ctx, conversationID, "", 200)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 200 {
		t.Fatalf("log = %d messages", len(page))
	}

	appendMessages(t, store, conversationID, 200, 260)
	runner.narrative = "вторая сводка"
	if err := service.MaybeCompact(ctx, conversationID); err != nil {
		t.Fatalf("second compaction: %v", err)
	}
	second, _, err := store.ActiveSummary(ctx, conversationID)
	if err != nil {
		t.Fatalf("second summary: %v", err)
	}
	if second.CoversUntilSeq <= first.CoversUntilSeq {
		t.Fatalf("second summary covers until %d, want further than %d", second.CoversUntilSeq, first.CoversUntilSeq)
	}

	rolled, err := service.Rollback(ctx, conversationID)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.ID != first.ID {
		t.Fatalf("rolled back to %d, want %d", rolled.ID, first.ID)
	}
	history, err = store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("history after rollback: %v", err)
	}
	// откат возвращает разговор после границы первой сводки целиком: середину больше не режет хвост
	if int64(len(history)) != 260-first.CoversUntilSeq+1 {
		t.Fatalf("context after rollback = %d messages, want the summary and the whole uncovered segment", len(history))
	}
	page, _, err = store.LoadHistoryPage(ctx, conversationID, "", 300)
	if err != nil {
		t.Fatalf("page after rollback: %v", err)
	}
	if len(page) != 260 {
		t.Fatalf("log after rollback = %d messages, want 260", len(page))
	}
	// два сжатия и запись об откате: журнал объясняет, почему контекст такой
	runs, err := service.Runs(ctx, conversationID, 10)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 3 || runs[0].Trigger != compaction.TriggerManual || runs[1].Error != "" || runs[2].Error != "" {
		t.Fatalf("runs = %+v", runs)
	}
}

// отказ суммаризации не мешает переписке: контекст собирается из хвоста, лог цел
func TestDialogSurvivesWithoutSummarizer(t *testing.T) {
	ctx := context.Background()
	settings := e2eSettings()
	store := e2eStore(t, settings)
	const conversationID = "c-broken"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	appendMessages(t, store, conversationID, 0, 60)
	service := &compaction.Service{
		Store: store, Runner: &stubRunner{fail: true},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Settings: settings,
	}
	if err := service.MaybeCompact(ctx, conversationID); err == nil {
		t.Fatal("failure of the summarizer is not reported")
	}
	if _, ok, err := store.ActiveSummary(ctx, conversationID); err != nil || ok {
		t.Fatalf("summary appeared: ok = %v, err = %v", ok, err)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != settings.TailMessages {
		t.Fatalf("context = %d messages, want the tail", len(history))
	}
	runs, err := service.Runs(ctx, conversationID, 10)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 1 || runs[0].Error == "" {
		t.Fatalf("runs = %+v", runs)
	}
}
