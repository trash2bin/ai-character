// Догон жизни: проходит слоты от последнего разыгранного до текущего и делит наступившее на публикации и остаток.
package life

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Advance с нулём часов ничего не значит: это не пауза.
var ErrInvalidAdvance = errors.New("advance needs a positive number of hours")

// MaxAdvanceHours это потолок разового проживания: больше недели за раз не проживается.
const MaxAdvanceHours = 168

type Occurrence struct {
	EventID   string
	SlotAt    time.Time
	Text      string
	PlaceSlug string
	NewsTopic string
	Friends   []string
	Impact    Impact
	TellUser  bool
}

type Store interface {
	ActiveLifeEvents(ctx context.Context) ([]Event, error)
	PendingLifeOccurrences(ctx context.Context, conversationID string, limit int) ([]Occurrence, error)
	LastLifeSlot(ctx context.Context, conversationID string) (Decision, bool, error)
	RecordLifeSlot(ctx context.Context, conversationID string, decision Decision) (Decision, bool, error)
	RecordLifeOccurrence(ctx context.Context, conversationID string, occurrence Occurrence) error
	LastLifeOccurrences(ctx context.Context, conversationID string) (map[string]time.Time, error)
}

// Result отдаёт разбиение наступившего: публикации по порядку и схлопнутый остаток.
type Result struct {
	FirstRun  bool
	Slots     int
	Occurred  []Occurrence
	Published []Occurrence
	Collapsed []Occurrence
}

type Service struct {
	store           Store
	location        *time.Location
	maxPublications int
	maxSlots        int
	now             func() time.Time
}

func NewService(store Store, location *time.Location, maxPublications, maxSlots int) *Service {
	if location == nil {
		location = time.UTC
	}
	return &Service{
		store:           store,
		location:        location,
		maxPublications: maxPublications,
		maxSlots:        maxSlots,
		now:             time.Now,
	}
}

// подменяет часы, нужна для проверок на фиксированном времени
func (s *Service) UseClock(now func() time.Time) { s.now = now }

// MaxPublications возвращает предел публикаций за одну паузу.
func (s *Service) MaxPublications() int { return s.maxPublications }

// Split делит наступившее на публикуемое по отдельности и схлопнутое.
func Split(occurred []Occurrence, maxPublications int) (published, collapsed []Occurrence) {
	return split(occurred, maxPublications)
}

// Pending отдаёт наступившие, но ещё не опубликованные события: вставка могла быть отложена.
func (s *Service) Pending(ctx context.Context, conversationID string) ([]Occurrence, error) {
	if conversationID == "" {
		return nil, nil
	}
	return s.store.PendingLifeOccurrences(ctx, conversationID, 50)
}

func (s *Service) CatchUp(ctx context.Context, conversationID string) (Result, error) {
	return s.catchUp(ctx, conversationID, s.now())
}

// Advance прогоняет слоты так, будто прошло hours часов: этим проверяют «вернулся позже».
func (s *Service) Advance(ctx context.Context, conversationID string, hours int) (Result, error) {
	// верхняя граница та же, что у догона: больше недели за раз не проживается
	if hours <= 0 || hours > MaxAdvanceHours {
		return Result{}, fmt.Errorf("%w: hours must be between 1 and %d", ErrInvalidAdvance, MaxAdvanceHours)
	}
	return s.catchUp(ctx, conversationID, s.now().Add(time.Duration(hours)*time.Hour))
}

func (s *Service) catchUp(ctx context.Context, conversationID string, now time.Time) (Result, error) {
	current := SlotOf(now, s.location)
	last, found, err := s.store.LastLifeSlot(ctx, conversationID)
	if err != nil {
		return Result{}, fmt.Errorf("last life slot: %w", err)
	}
	if !found {
		decision := Decision{SlotAt: current, Outcome: OutcomeNone, Reason: ReasonFirstRun}
		if _, _, err := s.store.RecordLifeSlot(ctx, conversationID, decision); err != nil {
			return Result{}, err
		}
		return Result{FirstRun: true, Slots: 1}, nil
	}
	events, err := s.store.ActiveLifeEvents(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("active life events: %w", err)
	}
	lastSeen, err := s.store.LastLifeOccurrences(ctx, conversationID)
	if err != nil {
		return Result{}, fmt.Errorf("last life occurrences: %w", err)
	}
	byID := make(map[string]Event, len(events))
	for _, event := range events {
		byID[event.ID] = event
	}
	// сбой между журналом и наступившим событием лечится на следующем догоне;
	// восстановленное событие идёт в публикацию, иначе сообщение терялось бы навсегда
	var healed []Occurrence
	if event, ok := byID[last.EventID]; ok && last.Outcome == OutcomeEvent {
		occurrence := occurrenceOf(event, SlotOf(last.SlotAt, s.location))
		if err := s.store.RecordLifeOccurrence(ctx, conversationID, occurrence); err != nil {
			return Result{}, err
		}
		healed = append(healed, occurrence)
	}

	from := SlotOf(last.SlotAt, s.location).Add(time.Hour)
	if from.After(current) {
		return publishable(healed, s.maxPublications), nil
	}
	skipped := 0
	if span := int(current.Sub(from)/time.Hour) + 1; span > s.maxSlots {
		skipped = span - s.maxSlots
		from = current.Add(-time.Duration(s.maxSlots-1) * time.Hour)
	}
	result := Result{}
	for slot := from; !slot.After(current); slot = slot.Add(time.Hour) {
		decision := Play(conversationID, slot, events, lastSeen)
		if skipped > 0 {
			decision.Reason = fmt.Sprintf("%s, пропущено %d ч", decision.Reason, skipped)
			skipped = 0
		}
		stored, _, err := s.store.RecordLifeSlot(ctx, conversationID, decision)
		if err != nil {
			return result, err
		}
		result.Slots++
		if stored.Outcome != OutcomeEvent {
			continue
		}
		event, ok := byID[stored.EventID]
		if !ok {
			continue
		}
		occurrence := occurrenceOf(event, slot)
		if err := s.store.RecordLifeOccurrence(ctx, conversationID, occurrence); err != nil {
			return result, err
		}
		lastSeen[event.ID] = slot
		result.Occurred = append(result.Occurred, occurrence)
	}
	result.Published, result.Collapsed = split(append(healed, result.Occurred...), s.maxPublications)
	return result, nil
}

// внутреннее событие остаётся в журнале и влияет на настроение, но в чат не идёт
func split(occurred []Occurrence, maxPublications int) (published, collapsed []Occurrence) {
	for _, occurrence := range occurred {
		if !occurrence.TellUser {
			continue
		}
		if len(published) < maxPublications {
			published = append(published, occurrence)
			continue
		}
		collapsed = append(collapsed, occurrence)
	}
	return published, collapsed
}

func publishable(healed []Occurrence, maxPublications int) Result {
	published, collapsed := split(healed, maxPublications)
	return Result{Published: published, Collapsed: collapsed}
}

func occurrenceOf(event Event, slot time.Time) Occurrence {
	return Occurrence{
		EventID:   event.ID,
		SlotAt:    slot,
		Text:      event.Text,
		PlaceSlug: event.PlaceSlug,
		NewsTopic: event.NewsTopic,
		Friends:   event.Friends,
		Impact:    event.Impact,
		TellUser:  event.TellUser,
	}
}

// SlotOf округляет время вниз до часа в таймзоне города.
func SlotOf(now time.Time, location *time.Location) time.Time {
	local := now.In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, location)
}
