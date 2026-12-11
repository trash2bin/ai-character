// Маршруты новостей: что попало в разговор и ручное обновление в приёмке.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/news"
)

// то, что транспорт просит у новостей.
type News interface {
	Used(ctx context.Context, userID, conversationID string) ([]news.Used, error)
	Refresh(ctx context.Context) (news.Result, error)
	Status(ctx context.Context) (news.Status, error)
}

func (d Deps) conversationNews() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		conversationID := r.URL.Query().Get("conversation_id")
		if conversationID == "" {
			WriteError(w, r, d.Log, Validation("нужен conversation_id"))
			return
		}
		used, err := d.News.Used(r.Context(), userID, conversationID)
		if err != nil {
			WriteError(w, r, d.Log, newsError(err))
			return
		}
		answer := newsAnswer{Items: make([]newsItemAnswer, 0, len(used))}
		for _, item := range used {
			answer.Items = append(answer.Items, newsItemAnswer{
				Title:       item.Title,
				Summary:     item.Summary,
				URL:         item.URL,
				Source:      item.SourceName,
				Level:       string(item.Level),
				PublishedAt: item.PublishedAt.UTC().Format(time.RFC3339),
				Why:         item.Why,
			})
		}
		WriteJSON(w, http.StatusOK, answer)
	}
}

// обновление по кнопке: человек ждёт ответа, поэтому запрос синхронный
func (d Deps) refreshNews() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, err := d.News.Refresh(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		status, err := d.News.Status(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		WriteJSON(w, http.StatusOK, newsRefreshAnswer{
			Sources: result.Sources,
			Saved:   result.Saved,
			Failed:  failedSources(result.Failed),
			Status:  statusAnswer(status),
		})
	}
}

func (d Deps) newsStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status, err := d.News.Status(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		WriteJSON(w, http.StatusOK, statusAnswer(status))
	}
}

type newsAnswer struct {
	Items []newsItemAnswer `json:"items"`
}

type newsItemAnswer struct {
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	URL         string `json:"url"`
	Source      string `json:"source"`
	Level       string `json:"level"`
	PublishedAt string `json:"published_at"`
	// why объясняет отбор: человек видит, почему новость попала в разговор
	Why string `json:"why,omitempty"`
}

type newsRefreshAnswer struct {
	Sources int            `json:"sources"`
	Saved   int            `json:"saved"`
	Failed  []newsFailure  `json:"failed"`
	Status  newsStatusBody `json:"status"`
}

type newsStatusBody struct {
	LastSuccessAt string             `json:"last_success_at,omitempty"`
	Sources       []newsSourceAnswer `json:"sources"`
}

type newsSourceAnswer struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Level         string `json:"level"`
	Active        bool   `json:"active"`
	LastSuccessAt string `json:"last_success_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
}

type newsFailure struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

func statusAnswer(status news.Status) newsStatusBody {
	body := newsStatusBody{Sources: make([]newsSourceAnswer, 0, len(status.Sources))}
	if !status.LastSuccessAt.IsZero() {
		body.LastSuccessAt = status.LastSuccessAt.UTC().Format(time.RFC3339)
	}
	for _, source := range status.Sources {
		item := newsSourceAnswer{
			ID:        source.ID,
			Name:      source.Name,
			Level:     string(source.Level),
			Active:    source.Active,
			LastError: source.LastError,
		}
		if !source.LastSuccessAt.IsZero() {
			item.LastSuccessAt = source.LastSuccessAt.UTC().Format(time.RFC3339)
		}
		body.Sources = append(body.Sources, item)
	}
	return body
}

// чужой диалог неотличим от несуществующего: иначе по номеру диалога видно, что он есть
func newsError(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return NotFound()
	}
	return err
}

func failedSources(failures []news.Failure) []newsFailure {
	answer := make([]newsFailure, 0, len(failures))
	for _, failure := range failures {
		answer = append(answer, newsFailure{Source: failure.Source, Error: failure.Error})
	}
	return answer
}
