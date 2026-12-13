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
	Advance(ctx context.Context, conversationID string, hours int) (life.Result, error)
}

// проживает часы в диалоге: без этого «вернулся позже» нечем проверить
func (d Deps) advanceLife() http.HandlerFunc {
	type request struct {
		ConversationID string `json:"conversation_id"`
		Hours          int    `json:"hours"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var body request
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		if body.ConversationID == "" {
			WriteError(w, r, d.Log, Validation("нужен conversation_id"))
			return
		}
		// границы проверяются на входе: дальше считается только положительное и не больше недели
		if body.Hours < 1 || body.Hours > life.MaxAdvanceHours {
			WriteError(w, r, d.Log, Validation("часы: целое число от 1 до 168"))
			return
		}
		result, err := d.Life.Advance(r.Context(), body.ConversationID, body.Hours)
		if err != nil {
			// отказ домена это ошибка ввода, отказ хранилища — внутренняя ошибка
			if errors.Is(err, life.ErrInvalidAdvance) {
				WriteError(w, r, d.Log, Validation("часы должны быть положительным числом"))
				return
			}
			WriteError(w, r, d.Log, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"slots":     result.Slots,
			"published": len(result.Published),
			"collapsed": len(result.Collapsed),
			"first_run": result.FirstRun,
		})
	}
}

func (d Deps) lifeCatalog() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		catalog, err := d.Life.List(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, lifeError(err))
			return
		}
		WriteJSON(w, http.StatusOK, lifeAnswer(catalog))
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
		WriteJSON(w, http.StatusOK, lifeEventAnswerOf(event))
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
		WriteJSON(w, http.StatusOK, lifeArcAnswerOf(arc))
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

// ответы повторяют snake_case запросов: клиент не переводит имена
type lifeCatalogAnswer struct {
	Arcs   []lifeArcAnswer   `json:"arcs"`
	Events []lifeEventAnswer `json:"events"`
}

type lifeEventAnswer struct {
	ID            string     `json:"id"`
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
	Active        bool       `json:"active"`
}

type lifeArcAnswer struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Active  bool   `json:"active"`
}

func lifeAnswer(catalog life.Catalog) lifeCatalogAnswer {
	answer := lifeCatalogAnswer{
		Arcs:   make([]lifeArcAnswer, 0, len(catalog.Arcs)),
		Events: make([]lifeEventAnswer, 0, len(catalog.Events)),
	}
	for _, arc := range catalog.Arcs {
		answer.Arcs = append(answer.Arcs, lifeArcAnswerOf(arc))
	}
	for _, event := range catalog.Events {
		answer.Events = append(answer.Events, lifeEventAnswerOf(event))
	}
	return answer
}

func lifeArcAnswerOf(arc life.Arc) lifeArcAnswer {
	return lifeArcAnswer(arc)
}

func lifeEventAnswerOf(event life.Event) lifeEventAnswer {
	friends := event.Friends
	if friends == nil {
		friends = []string{}
	}
	return lifeEventAnswer{
		ID:            event.ID,
		Arc:           event.ArcID,
		Kind:          string(event.Kind),
		Text:          event.Text,
		Place:         event.PlaceSlug,
		NewsTopic:     event.NewsTopic,
		Friends:       friends,
		MoodImpact:    lifeImpact{Valence: event.Impact.Valence, Energy: event.Impact.Energy, Tension: event.Impact.Tension},
		TellUser:      event.TellUser,
		ChancePerHour: event.ChancePerHour,
		MinGapHours:   event.MinGapHours,
		Active:        event.Active,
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
