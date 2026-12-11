// Розыгрыш слота: seeded-случайность, шанс в час и минимальный интервал между повторами.
package life

import (
	"hash/fnv"
	"sort"
	"time"
)

type Outcome string

const (
	OutcomeEvent     Outcome = "event"
	OutcomeNone      Outcome = "none"
	OutcomeCollapsed Outcome = "collapsed"
)

// Причины отказа попадают в журнал, чтобы разбор не требовал догадок.
const (
	ReasonChance   = "chance"
	ReasonGap      = "gap"
	ReasonNoEvents = "no events"
	ReasonFirstRun = "first run"
)

type Considered struct {
	EventID string  `json:"event_id"`
	Chance  float64 `json:"chance"`
	Draw    float64 `json:"draw"`
	Blocked string  `json:"blocked,omitempty"`
}

type Decision struct {
	SlotAt     time.Time
	Seed       int64
	Considered []Considered
	Outcome    Outcome
	EventID    string
	Reason     string
}

// Play детерминирован: те же диалог, слот, события и прошлые наступления дают тот же итог.
func Play(conversationID string, slot time.Time, events []Event, lastSeen map[string]time.Time) Decision {
	decision := Decision{SlotAt: slot, Seed: int64(seedOf(conversationID, slot)), Outcome: OutcomeNone}
	active := make([]Event, 0, len(events))
	for _, event := range events {
		if event.Active {
			active = append(active, event)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	if len(active) == 0 {
		decision.Reason = ReasonNoEvents
		return decision
	}
	blocked := ""
	for _, event := range active {
		draw := drawOf(decision.Seed, event.ID)
		considered := Considered{EventID: event.ID, Chance: event.ChancePerHour, Draw: draw}
		switch {
		case draw >= event.ChancePerHour:
			considered.Blocked = ReasonChance
		case tooSoon(event, slot, lastSeen):
			considered.Blocked = ReasonGap
		default:
			decision.Outcome = OutcomeEvent
			decision.EventID = event.ID
			decision.Reason = ReasonChance
		}
		decision.Considered = append(decision.Considered, considered)
		if decision.EventID != "" {
			return decision
		}
		blocked = considered.Blocked
	}
	decision.Reason = blocked
	return decision
}

func tooSoon(event Event, slot time.Time, lastSeen map[string]time.Time) bool {
	last, ok := lastSeen[event.ID]
	if !ok || event.MinGapHours <= 0 {
		return false
	}
	return slot.Sub(last) < time.Duration(event.MinGapHours)*time.Hour
}

func seedOf(conversationID string, slot time.Time) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(conversationID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(slot.UTC().Format(time.RFC3339)))
	return h.Sum64()
}

// второй проход отделяет события друг от друга: у каждого свой бросок в том же слоте
func drawOf(seed int64, eventID string) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(eventID))
	_, _ = h.Write([]byte{0})
	for shift := 0; shift < 64; shift += 8 {
		_, _ = h.Write([]byte{byte(seed >> shift)})
	}
	return float64(h.Sum64()>>11) / float64(uint64(1)<<53)
}
