// Управление жизнью из приёмки: список, создание, правка и переключение активности.
package life

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/trash2bin/ai-character/internal/city"
)

var (
	ErrInvalid  = errors.New("life entry is not valid")
	ErrNotFound = errors.New("life entry not found")
)

type AdminStore interface {
	ListLifeArcs(ctx context.Context) ([]Arc, error)
	ListLifeEvents(ctx context.Context) ([]Event, error)
	SaveLifeArc(ctx context.Context, arc Arc) error
	SaveLifeEvent(ctx context.Context, event Event) error
	// места нужны для проверки ссылки: событие происходит в конкретном месте справочника
	CityPlaces(ctx context.Context, filter city.PlaceFilter) ([]city.Place, error)
}

type Catalog struct {
	Arcs   []Arc   `json:"arcs"`
	Events []Event `json:"events"`
}

type Admin struct {
	Store AdminStore
	// Engine проживает время: события, настроение и публикации идут тем же путём, что при паузе.
	Engine *Engine
}

// Advance проживает часы в диалоге: этим проверяют «вернулся позже».
func (a *Admin) Advance(ctx context.Context, conversationID string, hours int) (Result, error) {
	if a.Engine == nil {
		return Result{}, ErrInvalidAdvance
	}
	return a.Engine.Advance(ctx, conversationID, hours)
}

func (a *Admin) List(ctx context.Context) (Catalog, error) {
	arcs, err := a.Store.ListLifeArcs(ctx)
	if err != nil {
		return Catalog{}, err
	}
	events, err := a.Store.ListLifeEvents(ctx)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Arcs: arcs, Events: events}, nil
}

// проверяет запись против текущих арок и мест: ссылка на выключенную арку допустима,
// на несуществующую нет. Место проверяется здесь же, иначе внешний ключ вернул бы 500.
func (a *Admin) SaveEvent(ctx context.Context, event Event) error {
	arcs, err := a.Store.ListLifeArcs(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(arcs))
	for _, arc := range arcs {
		known[arc.ID] = true
	}
	if err := event.Validate(known); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := a.checkPlace(ctx, event.PlaceSlug); err != nil {
		return err
	}
	if err := a.Store.SaveLifeEvent(ctx, event); err != nil {
		return err
	}
	return nil
}

// пропускает пустое место: событие не обязано происходить в конкретной точке.
func (a *Admin) checkPlace(ctx context.Context, slug string) error {
	if strings.TrimSpace(slug) == "" {
		return nil
	}
	places, err := a.Store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		return err
	}
	for _, place := range places {
		if place.ID == slug {
			return nil
		}
	}
	return fmt.Errorf("%w: life event place %q is not in the city directory", ErrInvalid, slug)
}

func (a *Admin) SaveArc(ctx context.Context, arc Arc) error {
	if strings.TrimSpace(arc.ID) == "" || strings.TrimSpace(arc.Title) == "" {
		return fmt.Errorf("%w: arc needs an id and a title", ErrInvalid)
	}
	return a.Store.SaveLifeArc(ctx, arc)
}
