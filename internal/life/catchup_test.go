// Тесты догона: первый запуск, короткая и долгая пауза, лимит публикаций и повторный прогон.
package life

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	events   []Event
	slots    map[int64]Decision
	seen     map[string]time.Time
	occurred map[string]bool
}

func newFakeStore(events ...Event) *fakeStore {
	return &fakeStore{events: events, slots: map[int64]Decision{}, seen: map[string]time.Time{}, occurred: map[string]bool{}}
}

func (f *fakeStore) slot(t *testing.T, value string) (Decision, bool) {
	t.Helper()
	decision, ok := f.slots[hour(t, value).Unix()]
	return decision, ok
}

func (f *fakeStore) putSlot(t *testing.T, value string) {
	t.Helper()
	at := hour(t, value)
	f.slots[at.Unix()] = Decision{SlotAt: at, Outcome: OutcomeNone}
}

func (f *fakeStore) ActiveLifeEvents(context.Context) ([]Event, error) { return f.events, nil }

// отложенных публикаций в фейке нет: тесты догона их не заводят
func (f *fakeStore) PendingLifeOccurrences(context.Context, string, int) ([]Occurrence, error) {
	return nil, nil
}

func (f *fakeStore) LastLifeSlot(_ context.Context, _ string) (Decision, bool, error) {
	var last Decision
	for _, decision := range f.slots {
		if decision.SlotAt.After(last.SlotAt) {
			last = decision
		}
	}
	return last, !last.SlotAt.IsZero(), nil
}

func (f *fakeStore) RecordLifeSlot(_ context.Context, _ string, decision Decision) (Decision, bool, error) {
	if stored, ok := f.slots[decision.SlotAt.Unix()]; ok {
		return stored, false, nil
	}
	f.slots[decision.SlotAt.Unix()] = decision
	return decision, true, nil
}

func (f *fakeStore) RecordLifeOccurrence(_ context.Context, _ string, occurrence Occurrence) error {
	key := occurrence.EventID + "@" + occurrence.SlotAt.UTC().Format(time.RFC3339)
	if f.occurred[key] {
		return nil
	}
	f.occurred[key] = true
	f.seen[occurrence.EventID] = occurrence.SlotAt
	return nil
}

func (f *fakeStore) occurrenceCount() int { return len(f.occurred) }

func (f *fakeStore) LastLifeOccurrences(context.Context, string) (map[string]time.Time, error) {
	copied := make(map[string]time.Time, len(f.seen))
	for id, at := range f.seen {
		copied[id] = at
	}
	return copied, nil
}

func moscow(t *testing.T) *time.Location {
	t.Helper()
	location, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatalf("load zone: %v", err)
	}
	return location
}

func newService(t *testing.T, store Store, now time.Time) *Service {
	t.Helper()
	service := NewService(store, moscow(t), 3, 168)
	service.now = func() time.Time { return now }
	return service
}

func TestCatchUpFirstRunOnlySetsTheAnchor(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	service := newService(t, store, hour(t, "2026-03-01T12:34:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if !result.FirstRun || len(result.Occurred) != 0 {
		t.Fatalf("first run played the past: %+v", result)
	}
	if decision, ok := store.slot(t, "2026-03-01T12:00:00+03:00"); !ok || decision.Reason != ReasonFirstRun {
		t.Fatalf("anchor slot = %+v, %t", decision, ok)
	}
}

func TestCatchUpShortPausePlaysOneSlot(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-03-01T10:00:00+03:00")
	service := newService(t, store, hour(t, "2026-03-01T11:20:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if result.Slots != 1 || len(result.Occurred) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if got := result.Occurred[0].SlotAt; !got.Equal(hour(t, "2026-03-01T11:00:00+03:00")) {
		t.Fatalf("slot = %s", got)
	}
}

func TestCatchUpLongPauseCollapsesTheRest(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-03-01T09:00:00+03:00")
	service := newService(t, store, hour(t, "2026-03-04T09:30:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if result.Slots != 72 {
		t.Fatalf("slots = %d, want three days", result.Slots)
	}
	if len(result.Published) != 3 || len(result.Collapsed) != 69 {
		t.Fatalf("published %d, collapsed %d", len(result.Published), len(result.Collapsed))
	}
	if len(result.Occurred) != 72 {
		t.Fatalf("occurred = %d", len(result.Occurred))
	}
}

func TestCatchUpCapsSlotsAndSaysSo(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-01-01T00:00:00+03:00")
	service := NewService(store, moscow(t), 3, 24)
	service.now = func() time.Time { return hour(t, "2026-03-04T09:30:00+03:00") }

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if result.Slots != 24 {
		t.Fatalf("slots = %d, want the cap", result.Slots)
	}
	first, ok := store.slot(t, "2026-03-03T10:00:00+03:00")
	if !ok {
		t.Fatalf("first played slot is missing: %v", store.slots)
	}
	if first.Reason == "" || first.Reason == ReasonChance {
		t.Fatalf("skipped hours are not explained: %+v", first)
	}
}

func TestCatchUpIsIdempotent(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-03-01T09:00:00+03:00")
	service := newService(t, store, hour(t, "2026-03-01T12:30:00+03:00"))

	first, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	occurred := store.occurrenceCount()
	again, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up again: %v", err)
	}
	if again.Slots != 0 || len(again.Occurred) != 0 {
		t.Fatalf("second run played the same slots: %+v", again)
	}
	if store.occurrenceCount() != occurred || occurred != len(first.Occurred) {
		t.Fatalf("occurrences: first %d, total %d", len(first.Occurred), store.occurrenceCount())
	}
}

// сбой между записью журнала и наступившим событием не должен терять событие
func TestCatchUpHealsTheLastSlot(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	at := hour(t, "2026-03-01T11:00:00+03:00")
	store.slots[at.Unix()] = Decision{SlotAt: at, Outcome: OutcomeEvent, EventID: "a", Reason: ReasonChance}
	service := newService(t, store, hour(t, "2026-03-01T11:40:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if store.occurrenceCount() != 1 {
		t.Fatalf("occurrence was not restored: %d", store.occurrenceCount())
	}
	if result.Slots != 0 {
		t.Fatalf("slots = %d, want no new slots", result.Slots)
	}
}

// сервер живёт в UTC, город в третьем поясе: слот считается по городу, а не по серверу.
func TestCatchUpUsesCityTimezone(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-03-01T20:00:00+03:00")
	utcNow := hour(t, "2026-03-01T22:10:00Z")
	service := newService(t, store, utcNow)

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if result.Slots != 5 {
		t.Fatalf("slots = %d, want 21, 22, 23, 00 and 01 local hours", result.Slots)
	}
	if _, ok := store.slot(t, "2026-03-02T01:00:00+03:00"); !ok {
		t.Fatalf("last local slot is missing: %v", store.slots)
	}
	if slot := SlotOf(utcNow, moscow(t)); slot.Hour() != 1 || slot.Day() != 2 {
		t.Fatalf("slot after midnight = %s", slot)
	}
}

// внутреннее событие попадает в журнал, но в чат не публикуется
func TestCatchUpKeepsInternalEventsOutOfTheChat(t *testing.T) {
	hidden := event("b", 1, 0)
	hidden.TellUser = false
	store := newFakeStore(hidden)
	store.putSlot(t, "2026-03-01T10:00:00+03:00")
	service := newService(t, store, hour(t, "2026-03-01T11:20:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if len(result.Occurred) != 1 {
		t.Fatalf("occurred = %d, want the event to happen", len(result.Occurred))
	}
	if len(result.Published) != 0 || len(result.Collapsed) != 0 {
		t.Fatalf("published %d, collapsed %d, want nothing in the chat", len(result.Published), len(result.Collapsed))
	}
}

// потерянное из-за сбоя событие восстанавливается и публикуется, а не молчит
func TestCatchUpHealsAndPublishes(t *testing.T) {
	store := newFakeStore(event("a", 1, 0))
	store.putSlot(t, "2026-03-01T10:00:00+03:00")
	// журнал говорит «событие», а строки наступившего события нет
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	store.slots[slot.Unix()] = Decision{
		SlotAt:  slot,
		Outcome: OutcomeEvent,
		EventID: "a",
		Reason:  ReasonChance,
	}
	service := newService(t, store, hour(t, "2026-03-01T10:10:00+03:00"))

	result, err := service.CatchUp(context.Background(), "conv-1")
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if len(result.Published) != 1 || result.Published[0].EventID != "a" {
		t.Fatalf("published = %+v, want the healed event", result.Published)
	}
}

// проживание часов гонит те же слоты, что и реальная пауза, но не ждёт времени
func TestAdvanceRunsTheSlotsOfTheSkippedHours(t *testing.T) {
	store := newFakeStore()
	service := NewService(store, time.UTC, 3, 168)
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	service.UseClock(func() time.Time { return now })
	if _, err := service.CatchUp(context.Background(), "c1"); err != nil {
		t.Fatalf("first run: %v", err)
	}
	result, err := service.Advance(context.Background(), "c1", 5)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if result.FirstRun || result.Slots != 5 {
		t.Fatalf("result = %+v, want five slots", result)
	}
	if _, err := service.Advance(context.Background(), "c1", 0); !errors.Is(err, ErrInvalidAdvance) {
		t.Fatalf("zero hours: %v", err)
	}
}
