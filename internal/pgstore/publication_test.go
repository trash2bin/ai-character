// Тесты второй двери записи на живой базе: отложенная публикация и схлопывание остатка.
package pgstore

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/jobs"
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
	seedCityDraft(t, store)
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
	seedCityDraft(t, store)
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

// подробности события живут в скрытой заметке: модель видит их в контексте, человек в переписке нет
func TestPublishedEventLeavesHiddenNote(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	snapshot := life.Snapshot{
		Arcs: []life.Arc{{ID: "note-arc", Title: "Тест", Active: true}},
		Events: []life.Event{{
			ID: "note-event", ArcID: "note-arc", Kind: life.KindWork,
			Text: "Во втором зале вывезли кресла.", PlaceSlug: "avrora",
			Friends: []string{"marina"}, ChancePerHour: 1, Active: true, TellUser: true,
		}},
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed life: %v", err)
	}
	seedConversation(t, store, "conv-note", 0)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	if _, _, err := store.RecordLifeSlot(ctx, "conv-note", life.Decision{SlotAt: now.Add(-time.Hour), Outcome: life.OutcomeNone}); err != nil {
		t.Fatalf("anchor: %v", err)
	}

	lifeEngine(t, store, now).BeforeTurn(ctx, "conv-note")

	lines, err := store.NoteLines(ctx, "conv-note", 20)
	if err != nil {
		t.Fatalf("note lines: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("note lines = %v, want one", lines)
	}
	for _, part := range []string{"Во втором зале вывезли кресла.", "место: avrora", "рядом: marina"} {
		if !strings.Contains(lines[0], part) {
			t.Fatalf("note %q is missing %q", lines[0], part)
		}
	}

	// человек видит только текст события, подробности в переписку не попадают
	page, _, err := store.LoadHistoryPage(ctx, "conv-note", "", 50)
	if err != nil {
		t.Fatalf("history page: %v", err)
	}
	for _, message := range page {
		for _, part := range message.Message.Parts {
			if strings.Contains(part.Text, "место:") || strings.Contains(part.Text, "рядом:") {
				t.Fatalf("read api exposes details: %q", part.Text)
			}
		}
	}
}

// сгенерированная подробность попадает в контекст того же хода и ни разу не публикуется
func TestGeneratedDetailReachesTheTurnContext(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	// канон персонажа нужен генерации: из него берётся строка о персонаже и друзья
	characterID := seededMood(t, store)
	seedConversation(t, store, "conv-gen", 0)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	runner := &generationRunner{answer: `{"text":"Весь день разбирала коробки в зале."}`}
	engine := lifeEngine(t, store, now)
	engine.Generator = &life.Generator{
		Store: store, Runner: runner, CharacterID: characterID,
		Quiet: 2 * time.Hour, Timeout: time.Second, Location: time.UTC,
		Clock: func() time.Time { return now },
	}

	engine.BeforeTurn(ctx, "conv-gen")

	lines, err := store.NoteLines(ctx, "conv-gen", 20)
	if err != nil {
		t.Fatalf("note lines: %v", err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "Весь день разбирала коробки в зале.") {
		t.Fatalf("note lines = %v", lines)
	}
	notes, err := store.Notes(ctx, "conv-gen")
	if err != nil {
		t.Fatalf("notes: %v", err)
	}
	if want := life.GeneratedRef(life.SlotOf(now, time.UTC)); notes[0].SourceRef != want {
		t.Fatalf("note ref = %q, want %q", notes[0].SourceRef, want)
	}

	// подробность не публикуется: в переписке нет ни одного машинного сообщения
	page, _, err := store.LoadHistoryPage(ctx, "conv-gen", "", 50)
	if err != nil {
		t.Fatalf("history page: %v", err)
	}
	for _, message := range page {
		if message.Source == MachineSource {
			t.Fatalf("generated detail is published: %+v", message)
		}
	}

	// слот закрыт: второй ход в том же часе не запускает второй прогон
	engine.BeforeTurn(ctx, "conv-gen")
	if runs := runner.runs(); runs != 1 {
		t.Fatalf("generation runs = %d, want one per slot", runs)
	}
}

type generationRunner struct {
	mu     sync.Mutex
	count  int
	answer string
}

func (g *generationRunner) Run(_ context.Context, _ jobs.Spec) (json.RawMessage, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.count++
	return json.RawMessage(g.answer), nil
}

func (g *generationRunner) runs() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count
}

// слот генерации занимается один раз: второй ход в том же часе прогон не повторит
func TestLifeGenerationSlotIsClaimedOnce(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	seedConversation(t, store, "conv-claim", 0)
	slot := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

	claimed, err := store.ClaimLifeGeneration(ctx, "conv-claim", slot)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !claimed {
		t.Fatal("first claim was rejected")
	}
	again, err := store.ClaimLifeGeneration(ctx, "conv-claim", slot)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if again {
		t.Fatal("slot was claimed twice")
	}

	seq, err := store.CloseLifeGeneration(ctx, "conv-claim", slot, life.GenerationGenerated, "", "Разбирала коробки.", "life:generated@2026-03-04T12:00:00Z")
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if seq == 0 {
		t.Fatal("note was not written with the close")
	}
	lines, err := store.NoteLines(ctx, "conv-claim", 20)
	if err != nil {
		t.Fatalf("note lines: %v", err)
	}
	if len(lines) != 1 || lines[0] != "Разбирала коробки." {
		t.Fatalf("note lines = %v", lines)
	}
	// повторное закрытие не проходит: строки журнала под этот слот больше нет
	if _, err := store.CloseLifeGeneration(ctx, "conv-claim", slot, life.GenerationFailed, "повтор", "", ""); err == nil {
		t.Fatal("second close was accepted")
	}
}
