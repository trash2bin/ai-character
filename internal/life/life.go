// Жизнь персонажа: авторские арки и события, которые выпадают по расписанию.
package life

import (
	"errors"
	"fmt"
)

type Kind string

const (
	KindWork    Kind = "work"
	KindFriends Kind = "friends"
	KindCity    Kind = "city"
	KindHome    Kind = "home"
	KindNews    Kind = "news"
)

type Arc struct {
	ID      string
	Title   string
	Summary string
	Active  bool
}

// Impact это дельты по осям настроения, а не абсолютные значения.
type Impact struct {
	Valence float64
	Energy  float64
	Tension float64
}

type Event struct {
	ID            string
	ArcID         string
	Kind          Kind
	Text          string
	PlaceSlug     string
	NewsTopic     string
	Friends       []string
	Impact        Impact
	TellUser      bool
	ChancePerHour float64
	MinGapHours   int
	Active        bool
}

type Snapshot struct {
	Arcs   []Arc
	Events []Event
}

func (s Snapshot) Validate() error {
	arcs := make(map[string]bool, len(s.Arcs))
	for _, arc := range s.Arcs {
		if arc.ID == "" {
			return errors.New("life arc id is required")
		}
		if arc.Title == "" {
			return fmt.Errorf("life arc %q has no title", arc.ID)
		}
		if arcs[arc.ID] {
			return fmt.Errorf("life arc %q repeats", arc.ID)
		}
		arcs[arc.ID] = true
	}
	events := make(map[string]bool, len(s.Events))
	for _, event := range s.Events {
		if event.ID == "" {
			return errors.New("life event id is required")
		}
		if events[event.ID] {
			return fmt.Errorf("life event %q repeats", event.ID)
		}
		events[event.ID] = true
		if err := event.Validate(arcs); err != nil {
			return err
		}
	}
	return nil
}

func (e Event) Validate(arcs map[string]bool) error {
	if !e.Kind.Valid() {
		return fmt.Errorf("life event %q has unknown kind %q", e.ID, e.Kind)
	}
	if e.Text == "" {
		return fmt.Errorf("life event %q has no text", e.ID)
	}
	if e.ArcID != "" && !arcs[e.ArcID] {
		return fmt.Errorf("life event %q refers to unknown arc %q", e.ID, e.ArcID)
	}
	if e.ChancePerHour < 0 || e.ChancePerHour > 1 {
		return fmt.Errorf("life event %q chance per hour is outside 0..1", e.ID)
	}
	if e.MinGapHours < 0 {
		return fmt.Errorf("life event %q has negative minimum gap", e.ID)
	}
	if e.Impact.Valence < -1 || e.Impact.Valence > 1 ||
		e.Impact.Energy < -1 || e.Impact.Energy > 1 ||
		e.Impact.Tension < -1 || e.Impact.Tension > 1 {
		return fmt.Errorf("life event %q impact is outside -1..1", e.ID)
	}
	return nil
}

func (k Kind) Valid() bool {
	switch k {
	case KindWork, KindFriends, KindCity, KindHome, KindNews:
		return true
	default:
		return false
	}
}
