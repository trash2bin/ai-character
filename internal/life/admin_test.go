// Тесты приёмки жизни: место события проверяется до записи, а не внешним ключом базы.
package life

import (
	"context"
	"errors"
	"testing"

	"github.com/trash2bin/ai-character/internal/city"
)

type stubAdminStore struct {
	arcs   []Arc
	places []city.Place
	saved  []Event
}

func (s *stubAdminStore) ListLifeArcs(context.Context) ([]Arc, error) { return s.arcs, nil }

func (s *stubAdminStore) ListLifeEvents(context.Context) ([]Event, error) { return nil, nil }

func (s *stubAdminStore) SaveLifeArc(context.Context, Arc) error { return nil }

func (s *stubAdminStore) SaveLifeEvent(_ context.Context, event Event) error {
	s.saved = append(s.saved, event)
	return nil
}

func (s *stubAdminStore) CityPlaces(context.Context, city.PlaceFilter) ([]city.Place, error) {
	return s.places, nil
}

func sampleEvent(place string) Event {
	return Event{ID: "turn-event", Kind: KindWork, Text: "Во втором зале вывезли кресла.", PlaceSlug: place}
}

// место из справочника принимается: событие происходит в конкретной точке города
func TestAdminAcceptsAPlaceFromTheDirectory(t *testing.T) {
	store := &stubAdminStore{places: []city.Place{{ID: "avrora", Name: "Аврора"}}}
	admin := &Admin{Store: store}
	if err := admin.SaveEvent(context.Background(), sampleEvent("avrora")); err != nil {
		t.Fatalf("save event: %v", err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved = %d, want one event", len(store.saved))
	}
}

// пустое место допустимо: событие не обязано происходить в конкретной точке
func TestAdminAcceptsAnEventWithoutAPlace(t *testing.T) {
	admin := &Admin{Store: &stubAdminStore{}}
	if err := admin.SaveEvent(context.Background(), sampleEvent("")); err != nil {
		t.Fatalf("save event: %v", err)
	}
}

// неизвестное место это ошибка ввода, а не отказ базы: иначе админка получит 500
func TestAdminRejectsAnUnknownPlace(t *testing.T) {
	store := &stubAdminStore{places: []city.Place{{ID: "avrora", Name: "Аврора"}}}
	admin := &Admin{Store: store}
	err := admin.SaveEvent(context.Background(), sampleEvent("no-such-place"))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("save event = %v, want ErrInvalid", err)
	}
	if len(store.saved) != 0 {
		t.Fatalf("event with an unknown place was saved: %+v", store.saved)
	}
}
