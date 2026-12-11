// Тесты розыгрыша: воспроизводимость, шанс, минимальный интервал и журнал причин.
package life

import (
	"testing"
	"time"
)

func hour(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse %s: %v", value, err)
	}
	return parsed
}

func event(id string, chance float64, gap int) Event {
	return Event{
		ID:            id,
		Kind:          KindWork,
		Text:          "текст " + id,
		ChancePerHour: chance,
		MinGapHours:   gap,
		TellUser:      true,
		Active:        true,
	}
}

func TestPlayIsReproducible(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	events := []Event{event("a", 0.5, 0), event("b", 0.5, 0), event("c", 0.5, 0)}
	first := Play("conv-1", slot, events, nil)
	for i := 0; i < 20; i++ {
		again := Play("conv-1", slot, events, nil)
		if again.EventID != first.EventID || again.Seed != first.Seed || again.Outcome != first.Outcome {
			t.Fatalf("run %d differs: %+v vs %+v", i, again, first)
		}
	}
}

func TestPlaySeparatesConversationsAndSlots(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	events := []Event{event("a", 0.5, 0), event("b", 0.5, 0)}
	seen := map[string]bool{}
	for _, conversation := range []string{"conv-1", "conv-2", "conv-3"} {
		for shift := 0; shift < 24; shift++ {
			decision := Play(conversation, slot.Add(time.Duration(shift)*time.Hour), events, nil)
			seen[conversation+"/"+decision.EventID] = true
		}
	}
	if len(seen) < 2 {
		t.Fatalf("only one event ever drawn: %v", seen)
	}
}

func TestPlayRespectsChance(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	if decision := Play("conv-1", slot, []Event{event("a", 0, 0)}, nil); decision.Outcome != OutcomeNone {
		t.Fatalf("zero chance drew an event: %+v", decision)
	}
	if decision := Play("conv-1", slot, []Event{event("a", 1, 0)}, nil); decision.EventID != "a" {
		t.Fatalf("certain event skipped: %+v", decision)
	}
}

func TestPlayBlocksByMinimumGap(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	events := []Event{event("a", 1, 72)}
	lastSeen := map[string]time.Time{"a": slot.Add(-71 * time.Hour)}
	decision := Play("conv-1", slot, events, lastSeen)
	if decision.Outcome != OutcomeNone || decision.Reason != ReasonGap {
		t.Fatalf("gap not enforced: %+v", decision)
	}
	lastSeen["a"] = slot.Add(-72 * time.Hour)
	if decision := Play("conv-1", slot, events, lastSeen); decision.EventID != "a" {
		t.Fatalf("gap kept blocking after the interval: %+v", decision)
	}
}

func TestPlayJournalsEveryCandidate(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	events := []Event{event("b", 1, 0), event("a", 0, 0)}
	decision := Play("conv-1", slot, events, nil)
	if decision.EventID != "b" || len(decision.Considered) != 2 {
		t.Fatalf("considered = %+v, want a blocked and b drawn", decision.Considered)
	}
	if decision.Considered[0].EventID != "a" {
		t.Fatalf("events are not ordered by id: %+v", decision.Considered)
	}
	decision = Play("conv-1", slot, []Event{event("b", 0, 0), event("a", 0, 0)}, nil)
	if len(decision.Considered) != 2 {
		t.Fatalf("considered = %d, want both blocked candidates", len(decision.Considered))
	}
}

func TestPlayWithoutEvents(t *testing.T) {
	slot := hour(t, "2026-03-01T10:00:00+03:00")
	decision := Play("conv-1", slot, nil, nil)
	if decision.Outcome != OutcomeNone || decision.Reason != ReasonNoEvents {
		t.Fatalf("empty schedule: %+v", decision)
	}
}
