// Интеграционные тесты производного контекста: счётчик, сводки, откат и история.
package pgstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/life"
)

func compactionStore(t *testing.T) (*Store, string) {
	t.Helper()
	store := newStore(t)
	store.SetCompactionSettings(compaction.Settings{
		SoftTokens: 300, HardTokens: 600,
		TailMessages: 2, TailBudgetTokens: 120,
		MaxNotes: 20, MaxThreads: 10, MaxNarrative: 1200,
		Idle: 30 * time.Minute, Tick: time.Minute,
	})
	ctx := context.Background()
	const conversationID = "c-compaction"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	return store, conversationID
}

// диалог на десять реплик: сводка покроет всё, кроме двух последних
func seedDialog(t *testing.T, store *Store, conversationID string, count int) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < count; i++ {
		role := core.RoleUser
		if i%2 == 1 {
			role = core.RoleAssistant
		}
		state := core.SessionState{
			ID: "s-" + conversationID + "-" + string(rune('a'+i)), ConversationID: conversationID, UserID: "u1",
			Status: core.StatusSucceeded, CommitSeq: int64(i + 1), UpdatedAtUnix: time.Now().Unix(),
		}
		if err := store.CommitTurn(ctx, state, []core.Message{textMessage(role, "реплика номер "+string(rune('a'+i)))}); err != nil {
			t.Fatalf("commit turn %d: %v", i, err)
		}
	}
}

// страница лога должна идти по ключу (conversation_id, seq), а не перебором таблицы
func TestLogPageUsesTheIndex(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 3)
	rows, err := store.pool.Query(ctx, `
		explain select seq, role, parts, source from messages
		where conversation_id = $1 and seq < 100 order by seq desc limit 30`, conversationID)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan += line + "\n"
	}
	if !strings.Contains(plan, "messages_pkey") {
		t.Fatalf("plan does not use the message key:\n%s", plan)
	}
}

// простой считается по времени последнего касания диалога
func TestIdleDependsOnTheLastTouch(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 1)
	idle, err := store.Idle(ctx, conversationID, time.Hour)
	if err != nil {
		t.Fatalf("idle: %v", err)
	}
	if idle {
		t.Fatal("fresh dialog is idle")
	}
	if _, err := store.pool.Exec(ctx, "update conversations set updated_at_ms = $2 where id = $1",
		conversationID, time.Now().Add(-2*time.Hour).UnixMilli()); err != nil {
		t.Fatalf("age the conversation: %v", err)
	}
	idle, err = store.Idle(ctx, conversationID, time.Hour)
	if err != nil {
		t.Fatalf("idle after aging: %v", err)
	}
	if !idle {
		t.Fatal("old dialog is not idle")
	}
}

func TestNotesShareTheSequenceWithMessages(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 3)
	seq, err := store.SaveNote(ctx, conversationID, "life", "ездила к родителям", "event-1")
	if err != nil {
		t.Fatalf("save note: %v", err)
	}
	if seq != 4 {
		t.Fatalf("note seq = %d, want the next number after messages", seq)
	}
	// следующее сообщение получает номер после заметки, а не повторяет его
	state := core.SessionState{
		ID: "s-after-note", ConversationID: conversationID, UserID: "u1",
		Status: core.StatusSucceeded, CommitSeq: 10, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(ctx, state, []core.Message{textMessage(core.RoleUser, "привет")}); err != nil {
		t.Fatalf("commit after note: %v", err)
	}
	page, _, err := store.LoadHistoryPage(ctx, conversationID, "", 10)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 4 || page[3].Seq != 5 {
		t.Fatalf("page = %+v", page)
	}
	// повторная заметка того же источника отклоняется
	again, err := store.SaveNote(ctx, conversationID, "life", "ездила к родителям", "event-1")
	if err != nil {
		t.Fatalf("repeat note: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat note got seq %d", again)
	}
}

// копии системного промпта не считаются содержанием разговора
func TestPromptCopiesAreNotInTheContext(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 2)
	state := core.SessionState{
		ID: "s-prompt", ConversationID: conversationID, UserID: "u1",
		Status: core.StatusSucceeded, CommitSeq: 9, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(ctx, state, []core.Message{textMessage(core.RoleSystem, "старый системный промпт")}); err != nil {
		t.Fatalf("commit prompt: %v", err)
	}
	uncovered, err := store.UncoveredMessages(ctx, conversationID, 0)
	if err != nil {
		t.Fatalf("uncovered: %v", err)
	}
	for _, message := range uncovered {
		if message.Message.Role == core.RoleSystem {
			t.Fatal("system prompt copy is treated as dialog content")
		}
	}
	// но в видимом логе она остаётся: лог append-only
	page, _, err := store.LoadHistoryPage(ctx, conversationID, "", 10)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 3 {
		t.Fatalf("log = %d messages", len(page))
	}
}

func TestDerivedContextIsSummaryAndTail(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 6)
	summary, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "жили были"}, 4)
	if err != nil {
		t.Fatalf("save summary: %v", err)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("history = %d, want the summary and the tail", len(history))
	}
	if history[0].Role != core.RoleSystem || history[0].Parts[0].Text == "" {
		t.Fatal("the first message is not the summary")
	}
	if textOfParts(history[1]) != "реплика номер e" {
		t.Fatalf("tail starts at %q", textOfParts(history[1]))
	}
	// сводка и заметки не попадают в видимый лог
	page, _, err := store.LoadHistoryPage(ctx, conversationID, "", 20)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 6 {
		t.Fatalf("visible log = %d messages", len(page))
	}
	if summary.CoversUntilSeq != 4 {
		t.Fatalf("covers until %d", summary.CoversUntilSeq)
	}
}

// сжатие не видно фронту: страницы лога до и после совпадают
func TestCompactionDoesNotChangeTheLog(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 6)
	before, cursor, err := store.LoadHistoryPage(ctx, conversationID, "", 20)
	if err != nil {
		t.Fatalf("page before: %v", err)
	}
	if _, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "жили были"}, 4); err != nil {
		t.Fatalf("save summary: %v", err)
	}
	after, afterCursor, err := store.LoadHistoryPage(ctx, conversationID, "", 20)
	if err != nil {
		t.Fatalf("page after: %v", err)
	}
	if cursor != afterCursor || len(before) != len(after) {
		t.Fatalf("page changed: %d vs %d messages", len(before), len(after))
	}
	for i := range before {
		if before[i].Seq != after[i].Seq || textOfParts(before[i].Message) != textOfParts(after[i].Message) {
			t.Fatalf("message %d changed after compaction", i)
		}
	}
}

func TestActiveSessionGetsTheWholeHistory(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 6)
	if _, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "жили были"}, 4); err != nil {
		t.Fatalf("save summary: %v", err)
	}
	// пауза ждёт ответа: история нужна целиком, иначе висящий вызов не найдётся
	waiting := core.SessionState{
		ID: "s-waiting", ConversationID: conversationID, UserID: "u1",
		Status: core.StatusWaiting, CommitSeq: 20, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(ctx, waiting, nil); err != nil {
		t.Fatalf("commit waiting: %v", err)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 6 {
		t.Fatalf("history = %d, want the whole log", len(history))
	}
	for _, message := range history {
		if message.Role == core.RoleSystem {
			t.Fatal("the summary leaked into the full history")
		}
	}
}

func TestRollbackSwitchesTheActiveSummary(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 6)
	first, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "первая"}, 2)
	if err != nil {
		t.Fatalf("first summary: %v", err)
	}
	second, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "вторая"}, 4)
	if err != nil {
		t.Fatalf("second summary: %v", err)
	}
	active, ok, err := store.ActiveSummary(ctx, conversationID)
	if err != nil || !ok || active.ID != second.ID {
		t.Fatalf("active = %+v, ok = %v, err = %v", active, ok, err)
	}
	rolled, ok, err := store.RollbackSummary(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("rollback: %v, ok = %v", err, ok)
	}
	if rolled.ID != first.ID || rolled.Narrative != "первая" {
		t.Fatalf("rolled = %+v", rolled)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	// откат меняет контекст, но не лог: сводка плюс хвост в два сообщения
	if len(history) != 3 {
		t.Fatalf("history = %d, want the rolled back summary and the tail", len(history))
	}
}

func TestCompactionRunsAreJournalled(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 2)
	summary, err := store.SaveSummary(ctx, conversationID, compaction.Summary{Narrative: "жили были"}, 2)
	if err != nil {
		t.Fatalf("save summary: %v", err)
	}
	if _, err := store.SaveRun(ctx, conversationID, compaction.Run{
		Trigger: compaction.TriggerHard, BeforeTokens: 500, AfterTokens: 120,
		SummaryID: summary.ID, Model: "background", CostUSD: 0.02,
	}); err != nil {
		t.Fatalf("save run: %v", err)
	}
	if _, err := store.SaveRun(ctx, conversationID, compaction.Run{Trigger: compaction.TriggerSoft, Error: "gateway is down"}); err != nil {
		t.Fatalf("save failed run: %v", err)
	}
	runs, err := store.Runs(ctx, conversationID, 10)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 2 || runs[0].Trigger != compaction.TriggerSoft || runs[0].Error == "" {
		t.Fatalf("runs = %+v", runs)
	}
	if runs[1].SummaryID != summary.ID || runs[1].AfterTokens != 120 {
		t.Fatalf("successful run = %+v", runs[1])
	}
}

func TestCompactionLockIsSingleHolder(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	unlock, ok, err := store.TryLock(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("first lock: %v, ok = %v", err, ok)
	}
	if _, ok, err := store.TryLock(ctx, conversationID); err != nil || ok {
		t.Fatalf("second lock: %v, ok = %v", err, ok)
	}
	unlock()
	unlockSecond, ok, err := store.TryLock(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("lock after release: %v, ok = %v", err, ok)
	}
	unlockSecond()
}

func textOfParts(message core.Message) string {
	if len(message.Parts) == 0 {
		return ""
	}
	return message.Parts[0].Text
}

// публикация откладывается, пока по диалогу идёт ход
func TestMachineMessageWaitsForTheRunningSession(t *testing.T) {
	store, conversationID := compactionStore(t)
	ctx := context.Background()
	seedDialog(t, store, conversationID, 2)
	running := core.SessionState{
		ID: "s-running", ConversationID: conversationID, UserID: "u1",
		Status: core.StatusRunning, CommitSeq: 50, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(ctx, running, nil); err != nil {
		t.Fatalf("commit running: %v", err)
	}
	publication := life.Publication{
		Text:      "Во втором зале вывезли кресла.",
		SourceRef: "life:test@2026-03-04T12:00:00Z",
		EventID:   "test",
		SlotAt:    time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC),
	}
	if _, _, err := store.AppendMachineMessage(ctx, conversationID, publication); !errors.Is(err, ErrSessionRunning) {
		t.Fatalf("insert during a session: %v", err)
	}
	// пауза вставке не мешает: висящий вызов продолжает ждать
	waiting := running
	waiting.ID = "s-waiting"
	waiting.Status = core.StatusWaiting
	waiting.CommitSeq = 51
	if err := store.CommitTurn(ctx, waiting, nil); err != nil {
		t.Fatalf("commit waiting: %v", err)
	}
	if _, inserted, err := store.AppendMachineMessage(ctx, conversationID, publication); err != nil || !inserted {
		t.Fatalf("insert during a pause: %v, inserted %t", err, inserted)
	}
}
