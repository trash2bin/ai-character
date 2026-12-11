// Маршруты настроения: чтение для человека, сброс и ручная правка осей в приёмке.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/trash2bin/ai-character/internal/mood"
)

// то, что транспорт просит у настроения.
type Mood interface {
	View(ctx context.Context, limit int) (mood.View, error)
	Reset(ctx context.Context, reason string) (mood.State, error)
	Manual(ctx context.Context, delta mood.Delta) (mood.State, error)
}

func (d Deps) moodView() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, err := pageLimit(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		view, err := d.Mood.View(r.Context(), limit)
		if err != nil {
			WriteError(w, r, d.Log, moodError(err))
			return
		}
		WriteJSON(w, http.StatusOK, moodViewAnswerOf(view))
	}
}

// сброс доступен человеку: он возвращает базовую линию, журнал остаётся.
func (d Deps) resetMood() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state, err := d.Mood.Reset(r.Context(), "")
		if err != nil {
			WriteError(w, r, d.Log, moodError(err))
			return
		}
		WriteJSON(w, http.StatusOK, moodAnswer(state))
	}
}

func (d Deps) manualMood() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body moodDeltaRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		state, err := d.Mood.Manual(r.Context(), mood.Delta{Valence: body.Valence, Energy: body.Energy, Tension: body.Tension})
		if err != nil {
			WriteError(w, r, d.Log, moodError(err))
			return
		}
		WriteJSON(w, http.StatusOK, moodAnswer(state))
	}
}

func (d Deps) adminResetMood() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state, err := d.Mood.Reset(r.Context(), "приёмка")
		if err != nil {
			WriteError(w, r, d.Log, moodError(err))
			return
		}
		WriteJSON(w, http.StatusOK, moodAnswer(state))
	}
}

type moodDeltaRequest struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
}

// ответ повторяет snake_case запросов и держит журнал в том же виде
type moodViewAnswer struct {
	Label   string             `json:"label"`
	Axes    mood.Axes          `json:"axes"`
	Changes []moodChangeAnswer `json:"changes"`
}

type moodChangeAnswer struct {
	Source    string     `json:"source"`
	Reason    string     `json:"reason"`
	SourceRef string     `json:"source_ref,omitempty"`
	Delta     mood.Delta `json:"delta"`
	Before    mood.Axes  `json:"before"`
	After     mood.Axes  `json:"after"`
	At        time.Time  `json:"at"`
}

func moodViewAnswerOf(view mood.View) moodViewAnswer {
	answer := moodViewAnswer{
		Label:   view.Label,
		Axes:    view.Axes,
		Changes: make([]moodChangeAnswer, 0, len(view.Changes)),
	}
	for _, change := range view.Changes {
		answer.Changes = append(answer.Changes, moodChangeAnswer{
			Source:    string(change.Source),
			Reason:    change.Reason,
			SourceRef: change.SourceRef,
			Delta:     change.Delta,
			Before:    change.Before,
			After:     change.After,
			At:        change.At,
		})
	}
	return answer
}

func moodAnswer(state mood.State) map[string]any {
	return map[string]any{
		"label": mood.Label(state.Axes),
		"axes":  state.Axes,
	}
}

func moodError(err error) error {
	if errors.Is(err, mood.ErrEmptyReason) {
		return Validation("изменение без причины не принимается")
	}
	return err
}
