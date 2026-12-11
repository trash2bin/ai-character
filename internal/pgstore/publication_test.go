// Тесты второй двери записи на живой базе: отложенная публикация и схлопывание остатка.
package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/life"
)

// одно событие с признаком «рассказать»: каждый разыгранный слот даёт наступление
func seedSpeakingEvent(t *testing.T, store *Store) {
	t.Helper()
	snapshot := life.Snapshot{
		Arcs: []life.Arc{{ID: "speak-arc", Title: "Тест", Active: true}},
		Events: []life.Event{{
			ID: "speak-event", ArcID: "speak-arc", Kind: life.KindWork,
			Text: "Во втором зале вывезли кресла.", ChancePerHour: 1, Active: true, TellUser: true,
		}},
	}
	if err := store.SaveLife(context.Background(), snapshot); err != nil {
		t.Fatalf("seed life: %v", err)
	}
}

func lifeEngine(t *testing.T, store *Store, now time.Time) *life.Engine {
	t.Helper()
	return &life.Engine{CatchUp: catchUpService(t, store, now), Publisher: &life.Publisher{Store: store}}
}

func commitStatus(t *testing.T, store *Store, conversationID, sessionID string, status core.SessionStatus, seq int64) {
	t.Helper()
	state := core.SessionState{
		ID: sessionID, ConversationID: conversationID, UserID: "u1",
		Status: status, CommitSeq: seq, UpdatedAtUnix: time.Now().Unix(),
	}
	if err := store.CommitTurn(context.Background(), state, nil); err != nil {
		t.Fatalf("commit %q: %v", status, err)
	}
}

func machineMessages(t *testing.T, store *Store, conversationID string) int {
	t.Helper()
	var count int
	if err := store.pool.QueryRow(context.Background(),
		`select count(*) from messages where conversation_id = $1 and source = 'machine'`,
		conversationID).Scan(&count); err != nil {
		t.Fatalf("count machine messages: %v", err)
	}
	return count
}

// сессия идёт → вставка откладывается, следующая попытка публикует событие
func TestDeferredPublicationIsPublishedByTheNextTurn(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedSpeakingEvent(t, store)
	const conversationID = "conv-deferred"
	seedConversation(t, store, conversationID, 1)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	// один разыгранный слот: точка отсчёта за час до текущего часа
	anchor := life.Decision{SlotAt: now.Add(-1 * time.Hour), Outcome: life.OutcomeNone}
	if _, _, err := store.RecordLifeSlot(ctx, conversationID, anchor); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	engine := lifeEngine(t, store, now)
	// ход идёт: дверь записи отказывает, событие остаётся непомеченным
	commitStatus(t, store, conversationID, "s-running", core.StatusRunning, 10)
	engine.BeforeTurn(ctx, conversationID)
	if count := machineMessages(t, store, conversationID); count != 0 {
		t.Fatalf("machine messages during a session = %d, want 0", count)
	}
	var pending int
	if err := store.pool.QueryRow(ctx,
		`select count(*) from life_occurrences where conversation_id = $1 and not published`,
		conversationID).Scan(&pending); err != nil {
		t.Fatalf("count pending occurrences: %v", err)
	}
	if pending != 1 {
		t.Fatalf("pending occurrences = %d, want the deferred one", pending)
	}
	// ход закончился: публикуется всё, что осталось непомеченным
	commitStatus(t, store, conversationID, "s-done", core.StatusSucceeded, 11)
	engine.BeforeTurn(ctx, conversationID)
	if count := machineMessages(t, store, conversationID); count != 1 {
		t.Fatalf("machine messages after the turn = %d, want 1", count)
	}
	// третья попытка не дублирует опубликованное
	engine.BeforeTurn(ctx, conversationID)
	if count := machineMessages(t, store, conversationID); count != 1 {
		t.Fatalf("machine messages after the repeat = %d, want 1", count)
	}
}

// схлопнутые события не публикуются по отдельности: на остаток одна строка
func TestCollapsedEventsAreNotPublishedOneByOne(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedSpeakingEvent(t, store)
	const conversationID = "conv-collapse"
	seedConversation(t, store, conversationID, 1)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	anchor := life.Decision{SlotAt: now.Add(-6 * time.Hour), Outcome: life.OutcomeNone}
	if _, _, err := store.RecordLifeSlot(ctx, conversationID, anchor); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	lifeEngine(t, store, now).BeforeTurn(ctx, conversationID)
	// шесть слотов при лимите публикаций три: три сообщения и одна строка на остаток
	const limit = 3
	if count := machineMessages(t, store, conversationID); count != limit+1 {
		t.Fatalf("machine messages = %d, want %d: three publications and one collapsed line", count, limit+1)
	}
}
