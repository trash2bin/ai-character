// Интеграционные тесты сжатия на живой базе: занятость, повтор и скрытые заметки.
package compaction_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/pgstore"
)

func silentLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func messageText(message core.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		text.WriteString(part.Text)
	}
	return text.String()
}

func newDialog(t *testing.T, conversationID string, messages int) (*compaction.Service, *pgstore.Store) {
	t.Helper()
	store := e2eStore(t, e2eSettings())
	ctx := context.Background()
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	appendMessages(t, store, conversationID, 0, messages)
	service := &compaction.Service{
		Store: store, Runner: &stubRunner{narrative: "жили были"},
		Log: silentLog(), Settings: e2eSettings(),
	}
	return service, store
}

// сессия по диалогу идёт: сжатие не стартует, даже если его позвали напрямую
func TestCompactionWaitsForTheRealSession(t *testing.T) {
	ctx := context.Background()
	const conversationID = "c-running"
	service, store := newDialog(t, conversationID, 40)
	running := core.SessionState{
		ID: "s-running", ConversationID: conversationID, UserID: "u1",
		Status: core.StatusRunning, CommitSeq: 100, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(ctx, running, nil); err != nil {
		t.Fatalf("commit running session: %v", err)
	}
	if err := service.Compact(ctx, conversationID, compaction.TriggerHard); !errors.Is(err, compaction.ErrBusy) {
		t.Fatalf("compaction during a running session: %v", err)
	}
	if _, ok, err := store.ActiveSummary(ctx, conversationID); err != nil || ok {
		t.Fatalf("summary appeared during a session: ok = %v, err = %v", ok, err)
	}
	// ход закончился: тот же вызов проходит
	done := running
	done.ID, done.Status, done.CommitSeq = "s-done", core.StatusSucceeded, 101
	if err := store.CommitTurn(ctx, done, nil); err != nil {
		t.Fatalf("commit finished session: %v", err)
	}
	if err := service.Compact(ctx, conversationID, compaction.TriggerHard); err != nil {
		t.Fatalf("compaction after the session: %v", err)
	}
}

// повторное сжатие после успешного не пишет вторую сводку с тем же покрытием
func TestSecondCompactionWritesNoSecondSummary(t *testing.T) {
	ctx := context.Background()
	const conversationID = "c-repeat"
	service, store := newDialog(t, conversationID, 60)
	if err := service.Compact(ctx, conversationID, compaction.TriggerHard); err != nil {
		t.Fatalf("first compaction: %v", err)
	}
	first, ok, err := store.ActiveSummary(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("active summary: ok = %v, err = %v", ok, err)
	}
	if err := service.Compact(ctx, conversationID, compaction.TriggerHard); !errors.Is(err, compaction.ErrNotNeeded) {
		t.Fatalf("second compaction: %v", err)
	}
	second, _, err := store.ActiveSummary(ctx, conversationID)
	if err != nil {
		t.Fatalf("active summary after the repeat: %v", err)
	}
	if second.ID != first.ID || second.CoversUntilSeq != first.CoversUntilSeq {
		t.Fatalf("summary changed: %+v -> %+v", first, second)
	}
	// журнал: одна успешная запись, повтор не потратил денег
	runs, err := service.Runs(ctx, conversationID, 10)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 1 || runs[0].Error != "" {
		t.Fatalf("runs = %+v, want one successful run", runs)
	}
}

// сводка покрывает только видимые сообщения: скрытые заметки остаются как есть
func TestCompactionLeavesHiddenNotesAlone(t *testing.T) {
	ctx := context.Background()
	const conversationID = "c-notes"
	store := e2eStore(t, e2eSettings())
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	appendMessages(t, store, conversationID, 0, 40)
	const noteText = "в четверг обещала позвонить маме"
	seq, err := store.SaveNote(ctx, conversationID, "life", noteText, "life:call-mom@2026-03-04T12:00:00Z")
	if err != nil {
		t.Fatalf("save note: %v", err)
	}
	runner := &stubRunner{narrative: "жили были"}
	service := &compaction.Service{Store: store, Runner: runner, Log: silentLog(), Settings: e2eSettings()}
	if err := service.Compact(ctx, conversationID, compaction.TriggerHard); err != nil {
		t.Fatalf("compact: %v", err)
	}

	notes, err := store.Notes(ctx, conversationID)
	if err != nil {
		t.Fatalf("notes: %v", err)
	}
	if len(notes) != 1 || notes[0].Seq != seq || notes[0].Text != noteText {
		t.Fatalf("notes after compaction = %+v", notes)
	}
	// заметка не попала ни в сводку, ни в её промпт: сжимаются только сообщения
	summary, _, err := store.ActiveSummary(ctx, conversationID)
	if err != nil {
		t.Fatalf("active summary: %v", err)
	}
	if strings.Contains(summary.Narrative, noteText) {
		t.Fatalf("summary contains the note: %q", summary.Narrative)
	}
	for _, prompt := range runner.prompts {
		if strings.Contains(prompt, noteText) {
			t.Fatalf("summarizer prompt contains the note: %s", prompt)
		}
	}
	// заметка не попала и в видимый лог
	page, _, err := store.LoadHistoryPage(ctx, conversationID, "", 200)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 40 {
		t.Fatalf("visible log = %d messages, want 40", len(page))
	}
	for _, message := range page {
		if strings.Contains(messageText(message.Message), noteText) {
			t.Fatal("the note is in the visible log")
		}
	}
}
