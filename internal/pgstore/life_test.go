// Интеграционные тесты канона жизни: сид идемпотентен, событие правится, источник сообщения уникален.
package pgstore

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/mood"
	"github.com/trash2bin/ai-character/internal/seed"
)

func loadLifeSeed(t *testing.T) life.Snapshot {
	t.Helper()
	snapshot, err := seed.LoadLife(filepath.Join("..", "..", "docs", "seed", "life.yaml"))
	if err != nil {
		t.Fatalf("load life seed: %v", err)
	}
	return snapshot
}

func TestLifeSeedIsIdempotent(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	snapshot := loadLifeSeed(t)

	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed again: %v", err)
	}
	after, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list again: %v", err)
	}
	if len(before) != len(after) || len(after) != len(snapshot.Events) {
		t.Fatalf("events before %d, after %d, seed %d", len(before), len(after), len(snapshot.Events))
	}
}

func TestLifeEventEditKeepsIdentity(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	snapshot := loadLifeSeed(t)
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	edited := snapshot
	edited.Events = append([]life.Event(nil), snapshot.Events...)
	edited.Events[0].Text = "новый текст события"
	edited.Events[0].Active = false
	if err := store.SaveLife(ctx, edited); err != nil {
		t.Fatalf("edit: %v", err)
	}
	rows, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, row := range rows {
		if row.ID == edited.Events[0].ID {
			t.Fatalf("disabled event %s still scheduled", row.ID)
		}
	}
	if len(rows) != len(snapshot.Events)-1 {
		t.Fatalf("scheduled events = %d, want %d", len(rows), len(snapshot.Events)-1)
	}
}

func TestMachineMessageSourceIsUnique(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	conversationID := "conv-life"
	state := seedConversation(t, store, conversationID, 0)
	if err := store.CommitTurn(ctx, state, []core.Message{textMessage(core.RoleUser, "привет")}); err != nil {
		t.Fatalf("commit: %v", err)
	}
	insert := func() error {
		_, err := store.pool.Exec(ctx,
			`insert into messages (conversation_id, seq, role, parts, source, source_ref)
			 values ($1, (select coalesce(max(seq), 0) + 1 from messages where conversation_id = $1), 'assistant', '[]'::jsonb, 'machine', 'event-1')`,
			conversationID)
		return err
	}
	if err := insert(); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := insert(); err == nil {
		t.Fatal("second insert of the same source_ref accepted")
	}
}

func catchUpService(t *testing.T, store *Store, now time.Time) *life.Service {
	t.Helper()
	location, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatalf("load zone: %v", err)
	}
	service := life.NewService(store, location, 3, 168)
	service.UseClock(func() time.Time { return now })
	return service
}

func TestLifeCatchUpWritesTheJournal(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	if err := store.SaveLife(ctx, loadLifeSeed(t)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, store, "conv-journal", 0)
	now := time.Date(2026, 3, 4, 12, 40, 0, 0, time.UTC)

	service := catchUpService(t, store, now)
	result, err := service.CatchUp(ctx, "conv-journal")
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if !result.FirstRun {
		t.Fatal("first run is not the anchor")
	}

	// сдвигаем точку отсчёта на сутки назад и разыгрываем сутки
	service = catchUpService(t, store, now.Add(24*time.Hour))
	result, err = service.CatchUp(ctx, "conv-journal")
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if result.Slots != 24 {
		t.Fatalf("slots = %d, want a day of hours", result.Slots)
	}
	if len(result.Published) > 3 {
		t.Fatalf("published %d, limit is three", len(result.Published))
	}
	// внутренние события остаются в журнале, но в чат не идут
	spoken := 0
	for _, occurrence := range result.Occurred {
		if occurrence.TellUser {
			spoken++
		}
	}
	if len(result.Published)+len(result.Collapsed) != spoken {
		t.Fatalf("published %d, collapsed %d, spoken %d of %d", len(result.Published), len(result.Collapsed), spoken, len(result.Occurred))
	}

	var slots, empty, occurrences, reasons int
	if err := store.pool.QueryRow(ctx, `select count(*), count(*) filter (where outcome = 'none') from life_slots where conversation_id = 'conv-journal'`).Scan(&slots, &empty); err != nil {
		t.Fatalf("count slots: %v", err)
	}
	if slots != 25 {
		t.Fatalf("journal rows = %d, want the anchor and a day", slots)
	}
	if err := store.pool.QueryRow(ctx,
		`select count(*) from life_slots where conversation_id = 'conv-journal' and reason <> ''`).Scan(&reasons); err != nil {
		t.Fatalf("count reasons: %v", err)
	}
	if reasons != slots {
		t.Fatalf("slots with a reason = %d of %d", reasons, slots)
	}
	if empty == 0 {
		t.Fatal("no empty slots recorded, the journal cannot explain them")
	}
	if err := store.pool.QueryRow(ctx, `select count(*) from life_occurrences where conversation_id = 'conv-journal'`).Scan(&occurrences); err != nil {
		t.Fatalf("count occurrences: %v", err)
	}
	if occurrences != len(result.Occurred) {
		t.Fatalf("occurrences = %d, result says %d", occurrences, len(result.Occurred))
	}

	again, err := service.CatchUp(ctx, "conv-journal")
	if err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if again.Slots != 0 || len(again.Occurred) != 0 {
		t.Fatalf("repeat played the same slots: %+v", again)
	}
}

func TestLifeOccurrenceIsUnique(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	snapshot := loadLifeSeed(t)
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, store, "conv-occ", 0)
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	occurrence := life.Occurrence{EventID: snapshot.Events[0].ID, SlotAt: at}
	if err := store.RecordLifeOccurrence(ctx, "conv-occ", occurrence); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := store.RecordLifeOccurrence(ctx, "conv-occ", occurrence); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	var count int
	if err := store.pool.QueryRow(ctx, `select count(*) from life_occurrences where conversation_id = 'conv-occ'`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("occurrences = %d, want one", count)
	}
}

func TestMachineMessageIsVisibleToTheKernelAndOrdered(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	conversationID := "conv-publish"
	state := seedConversation(t, store, conversationID, 0)
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	publication := life.Publication{
		Text:      "Во втором зале вывезли кресла.",
		SourceRef: life.SourceRef(life.Occurrence{EventID: "remont-kresla-vyvezli", SlotAt: at}),
		EventID:   "remont-kresla-vyvezli",
		SlotAt:    at,
	}
	seq, inserted, err := store.AppendMachineMessage(ctx, conversationID, publication)
	if err != nil || !inserted {
		t.Fatalf("publish: %v, inserted %t", err, inserted)
	}
	if seq != 2 {
		t.Fatalf("seq = %d, want the next number after the greeting", seq)
	}
	again, inserted, err := store.AppendMachineMessage(ctx, conversationID, publication)
	if err != nil || inserted || again != 0 {
		t.Fatalf("repeat published: %v, seq %d, inserted %t", err, again, inserted)
	}
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 2 || history[1].Parts[0].Text != publication.Text {
		t.Fatalf("history = %+v", history)
	}

	// реплика, пришедшая после публикации, встаёт за ней: иначе переписка перевёрнута
	next := state
	next.CommitSeq = state.CommitSeq + 1
	next.Status = core.StatusRunning
	if err := store.CommitTurn(ctx, next, []core.Message{textMessage(core.RoleUser, "а что случилось?")}); err != nil {
		t.Fatalf("commit reply: %v", err)
	}
	history, err = store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("load history again: %v", err)
	}
	if len(history) != 3 || history[2].Parts[0].Text != "а что случилось?" {
		t.Fatalf("history after reply = %+v", history)
	}
}

func TestEnginePublishesBeforeTheTurn(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	snapshot := life.Snapshot{
		Arcs: []life.Arc{{ID: "test-arc", Title: "Тест", Active: true}},
		Events: []life.Event{{
			ID: "test-event", ArcID: "test-arc", Kind: life.KindWork, Text: "Во втором зале вывезли кресла.",
			ChancePerHour: 1, Active: true, TellUser: true,
		}},
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, store, "conv-engine", 0)

	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	anchor := now.Add(-3 * time.Hour)
	if _, _, err := store.RecordLifeSlot(ctx, "conv-engine", life.Decision{SlotAt: anchor, Outcome: life.OutcomeNone}); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	engine := &life.Engine{
		CatchUp:   catchUpService(t, store, now),
		Publisher: &life.Publisher{Store: store},
	}
	engine.BeforeTurn(ctx, "conv-engine")

	var messages, published int
	if err := store.pool.QueryRow(ctx,
		`select count(*), count(*) filter (where source = 'machine') from messages where conversation_id = 'conv-engine'`).Scan(&messages, &published); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if published == 0 {
		t.Fatal("no machine message after the catch up")
	}
	var marked int
	if err := store.pool.QueryRow(ctx,
		`select count(*) from life_occurrences where conversation_id = 'conv-engine' and published`).Scan(&marked); err != nil {
		t.Fatalf("count published occurrences: %v", err)
	}
	if marked == 0 {
		t.Fatal("occurrence is not marked as published")
	}
}

// влияние наступившего события двигает настроение один раз, а журнал ссылается на событие
func TestEngineAppliesEventImpactOnce(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	characterID := seededMood(t, store)
	snapshot := life.Snapshot{
		Arcs: []life.Arc{{ID: "test-arc", Title: "Тест", Active: true}},
		Events: []life.Event{{
			ID: "test-event", ArcID: "test-arc", Kind: life.KindWork,
			Text: "Во втором зале вывезли кресла.", ChancePerHour: 1, Active: true,
			Impact: life.Impact{Valence: -0.3, Tension: 0.2},
		}},
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, store, "conv-impact", 0)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	anchor := now.Add(-time.Hour)
	if _, _, err := store.RecordLifeSlot(ctx, "conv-impact", life.Decision{SlotAt: anchor, Outcome: life.OutcomeNone}); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	engine := lifeEngine(t, store, now)
	engine.Mood = &mood.Service{Store: store, CharacterID: characterID, Settings: mood.Settings{
		HalfLife: time.Hour, MaxDeltaPerTurn: 0.15, JournalThreshold: 0.02,
	}}

	before, err := store.MoodState(ctx, characterID)
	if err != nil {
		t.Fatalf("mood before: %v", err)
	}
	engine.BeforeTurn(ctx, "conv-impact")
	after, err := store.MoodState(ctx, characterID)
	if err != nil {
		t.Fatalf("mood after: %v", err)
	}
	if after.Axes.Valence >= before.Axes.Valence-1e-3 {
		t.Fatalf("valence = %v, want it lower than %v", after.Axes.Valence, before.Axes.Valence)
	}

	changes, err := store.MoodJournal(ctx, characterID, 10)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	events := 0
	for _, change := range changes {
		if change.Source != mood.SourceEvent {
			continue
		}
		events++
		if !strings.HasPrefix(change.SourceRef, "life:test-event@") {
			t.Fatalf("source ref = %q, want a link to the event", change.SourceRef)
		}
		if change.Reason != "Во втором зале вывезли кресла." {
			t.Fatalf("reason = %q, want the event text", change.Reason)
		}
	}
	if events != 1 {
		t.Fatalf("event changes = %d, want one", events)
	}

	// повторный догон того же слота не двигает настроение второй раз
	engine.BeforeTurn(ctx, "conv-impact")
	again, err := store.MoodState(ctx, characterID)
	if err != nil {
		t.Fatalf("mood after the second turn: %v", err)
	}
	if math.Abs(again.Axes.Valence-after.Axes.Valence) > 1e-2 {
		t.Fatalf("valence moved from %v to %v on a repeated catch up", after.Axes.Valence, again.Axes.Valence)
	}
	repeated, err := store.MoodJournal(ctx, characterID, 10)
	if err != nil {
		t.Fatalf("journal after the second turn: %v", err)
	}
	repeatedEvents := 0
	for _, change := range repeated {
		if change.Source == mood.SourceEvent {
			repeatedEvents++
		}
	}
	if repeatedEvents != 1 {
		t.Fatalf("event changes = %d after the repeated catch up, want one", repeatedEvents)
	}
}

// выключенная арка убирает свои события из расписания, но не из журнала и не из переписки
func TestDisabledArcStopsItsEvents(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	if err := store.SaveLife(ctx, loadLifeSeed(t)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := store.ActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	ofArc := 0
	for _, event := range before {
		if event.ArcID == "koty-vo-dvore" {
			ofArc++
		}
	}
	if ofArc == 0 {
		t.Fatal("seed has no events in the arc")
	}
	if err := store.SaveLifeArc(ctx, life.Arc{ID: "koty-vo-dvore", Title: "Коты во дворе", Active: false}); err != nil {
		t.Fatalf("disable arc: %v", err)
	}
	after, err := store.ActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list again: %v", err)
	}
	for _, event := range after {
		if event.ArcID == "koty-vo-dvore" {
			t.Fatalf("event %s of a disabled arc is still scheduled", event.ID)
		}
	}
	if len(after) != len(before)-ofArc {
		t.Fatalf("events before %d, after %d, of the arc %d", len(before), len(after), ofArc)
	}
}

// выключение арки не трогает прошлое: опубликованное сообщение остаётся в переписке
func TestDisablingArcKeepsPastPublications(t *testing.T) {
	store := newStore(t)
	seedCityDraft(t, store)
	ctx := context.Background()
	if err := store.SaveLife(ctx, loadLifeSeed(t)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, store, "conv-arc", 0)
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	if _, _, err := store.AppendMachineMessage(ctx, "conv-arc", life.Publication{
		Text:      "Кот захромал, носятся по двору.",
		SourceRef: life.SourceRef(life.Occurrence{EventID: "kot-hromaet", SlotAt: at}),
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if err := store.SaveLifeArc(ctx, life.Arc{ID: "koty-vo-dvore", Title: "Коты во дворе", Active: false}); err != nil {
		t.Fatalf("disable arc: %v", err)
	}
	var count int
	if err := store.pool.QueryRow(ctx,
		`select count(*) from messages where conversation_id = 'conv-arc' and source = 'machine'`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("machine messages = %d after disabling the arc", count)
	}
}
