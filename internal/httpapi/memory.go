// Маршруты памяти: что персонаж помнит о человеке, история факта, правка, удаление и предпочтения к манере.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/memory"
)

// то, что транспорт просит у памяти; скоуп всегда берётся из cookie, не из запроса.
type Memory interface {
	ListFacts(ctx context.Context, userID string) ([]memory.Fact, error)
	CountActiveFacts(ctx context.Context, userID string) (int, error)
	ListFactHistory(ctx context.Context, userID string, factID int64) ([]memory.FactEvent, error)
	FixFact(ctx context.Context, userID string, factID int64, value string, importance int) (memory.Fact, error)
	DeleteFact(ctx context.Context, userID string, factID int64) error
	Preferences(ctx context.Context, userID string) ([]memory.Fact, error)
	ForgetPreferences(ctx context.Context, userID string) (int, error)
}

type memoryFixRequest struct {
	Value      string `json:"value"`
	Importance int    `json:"importance"`
}

type memoryFactAnswer struct {
	ID          int64     `json:"id"`
	SubjectKind string    `json:"subject_kind"`
	SubjectRef  string    `json:"subject_ref,omitempty"`
	Property    string    `json:"property"`
	Value       string    `json:"value"`
	Importance  int       `json:"importance"`
	CreatedAt   time.Time `json:"created_at"`
	// Deletable считает сервер: кнопку удаления рисуют только для фактов о человеке
	Deletable bool `json:"deletable"`
}

type memoryListAnswer struct {
	Facts []memoryFactAnswer `json:"facts"`
	Total int                `json:"total"`
}

type memoryHistoryAnswer struct {
	Events []memoryFactEvent `json:"events"`
}

type memoryFactEvent struct {
	ID       int64           `json:"id"`
	Action   string          `json:"action"`
	Actor    string          `json:"actor"`
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	At       time.Time       `json:"created_at"`
}

func (d Deps) memoryFacts() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		facts, err := d.Memory.ListFacts(r.Context(), userID)
		if err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		total, err := d.Memory.CountActiveFacts(r.Context(), userID)
		if err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		answer := memoryListAnswer{Facts: make([]memoryFactAnswer, 0, len(facts)), Total: total}
		for _, fact := range facts {
			answer.Facts = append(answer.Facts, memoryFactOf(fact))
		}
		WriteJSON(w, http.StatusOK, answer)
	}
}

func (d Deps) memoryFactHistory() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		factID, err := factIDOf(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		events, err := d.Memory.ListFactHistory(r.Context(), userID, factID)
		if err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		answer := memoryHistoryAnswer{Events: make([]memoryFactEvent, 0, len(events))}
		for _, event := range events {
			answer.Events = append(answer.Events, memoryFactEvent{
				ID: event.ID, Action: event.Action, Actor: event.Actor,
				Snapshot: event.Snapshot, At: event.At,
			})
		}
		WriteJSON(w, http.StatusOK, answer)
	}
}

// правка доступна человеку и только для фактов о себе: канон персонажа живёт в другом месте.
func (d Deps) fixMemoryFact() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		factID, err := factIDOf(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		var body memoryFixRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		fact, err := d.Memory.FixFact(r.Context(), userID, factID, body.Value, body.Importance)
		if err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		WriteJSON(w, http.StatusOK, memoryFactOf(fact))
	}
}

// удаляет только сам человек и только факты о себе: канон персонажа правится отдельно.
func (d Deps) deleteMemoryFact() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		factID, err := factIDOf(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		if err := d.Memory.DeleteFact(r.Context(), userID, factID); err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func memoryFactOf(fact memory.Fact) memoryFactAnswer {
	return memoryFactAnswer{
		ID: fact.ID, SubjectKind: string(fact.Subject), SubjectRef: fact.SubjectRef,
		Property: fact.Property, Value: fact.Value, Importance: fact.Importance,
		CreatedAt: fact.CreatedAt, Deletable: fact.Subject == memory.SubjectUser,
	}
}

func factIDOf(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, Validation("идентификатор факта должен быть числом")
	}
	return id, nil
}

func memoryError(err error) error {
	switch {
	case errors.Is(err, memory.ErrUnknownFact):
		return NotFound()
	case errors.Is(err, memory.ErrNotDeletable):
		return Forbidden("факты о персонаже и друзьях удаляет правка канона")
	}
	return err
}

type preferencesAnswer struct {
	Preferences []memoryFactAnswer `json:"preferences"`
}

// предпочтения к манере отдаются отдельной группой: их можно забыть одним действием.
func (d Deps) preferences() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		facts, err := d.Memory.Preferences(r.Context(), userID)
		if err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		answer := preferencesAnswer{Preferences: make([]memoryFactAnswer, 0, len(facts))}
		for _, fact := range facts {
			answer.Preferences = append(answer.Preferences, memoryFactOf(fact))
		}
		WriteJSON(w, http.StatusOK, answer)
	}
}

// забывание предпочтений не трогает ни переписку, ни профиль, ни настроение.
func (d Deps) forgetPreferences() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		if _, err := d.Memory.ForgetPreferences(r.Context(), userID); err != nil {
			WriteError(w, r, d.Log, memoryError(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
