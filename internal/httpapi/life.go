// Админские маршруты жизни: список, правка события и переключение арки.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/trash2bin/ai-character/internal/life"
)

// то, что транспорт просит у жизни в приёмке.
type LifeAdmin interface {
	List(ctx context.Context) (life.Catalog, error)
	SaveEvent(ctx context.Context, event life.Event) error
	SaveArc(ctx context.Context, arc life.Arc) error
}

func (d Deps) lifeCatalog() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		catalog, err := d.Life.List(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, lifeError(err))
			return
		}
		WriteJSON(w, http.StatusOK, catalog)
	}
}

// одно тело на создание и правку: slug приходит путём, поэтому повтор формы обновляет запись.
func (d Deps) saveLifeEvent() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body lifeEventRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		event := body.event(r.PathValue("slug"))
		if err := d.Life.SaveEvent(r.Context(), event); err != nil {
			WriteError(w, r, d.Log, lifeError(err))
			return
		}
		WriteJSON(w, http.StatusOK, event)
	}
}

func (d Deps) saveLifeArc() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body lifeArcRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		arc := life.Arc{ID: r.PathValue("slug"), Title: body.Title, Summary: body.Summary, Active: body.Active}
		if err := d.Life.SaveArc(r.Context(), arc); err != nil {
			WriteError(w, r, d.Log, lifeError(err))
			return
		}
		WriteJSON(w, http.StatusOK, arc)
	}
}

type lifeEventRequest struct {
	Arc           string     `json:"arc"`
	Kind          string     `json:"kind"`
	Text          string     `json:"text"`
	Place         string     `json:"place"`
	NewsTopic     string     `json:"news_topic"`
	Friends       []string   `json:"friends"`
	MoodImpact    lifeImpact `json:"mood_impact"`
	TellUser      bool       `json:"tell_user"`
	ChancePerHour float64    `json:"chance_per_hour"`
	MinGapHours   int        `json:"min_gap_hours"`
	Active        *bool      `json:"active"`
}

type lifeImpact struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
}

func (r lifeEventRequest) event(slug string) life.Event {
	active := true
	if r.Active != nil {
		active = *r.Active
	}
	return life.Event{
		ID:            slug,
		ArcID:         r.Arc,
		Kind:          life.Kind(r.Kind),
		Text:          r.Text,
		PlaceSlug:     r.Place,
		NewsTopic:     r.NewsTopic,
		Friends:       r.Friends,
		Impact:        life.Impact{Valence: r.MoodImpact.Valence, Energy: r.MoodImpact.Energy, Tension: r.MoodImpact.Tension},
		TellUser:      r.TellUser,
		ChancePerHour: r.ChancePerHour,
		MinGapHours:   r.MinGapHours,
		Active:        active,
	}
}

type lifeArcRequest struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Active  bool   `json:"active"`
}

func lifeError(err error) error {
	if errors.Is(err, life.ErrInvalid) {
		return Validation("событие не прошло проверку")
	}
	return err
}
