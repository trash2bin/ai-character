// Маршруты чата: приём реплики, поток событий сессии и отмена хода.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/chat"
)

const (
	sseHeartbeat = 15 * time.Second
	lastEventID  = "Last-Event-ID"

	// транспортное событие: поток потерян, состояние надо перезагрузить.
	resetEventKind core.EventKind = "reset"
)

// то, что транспорт просит у сервиса ходов.
type Chat interface {
	Send(ctx context.Context, userID, conversationID, text string) (chat.Turn, error)
	Subscribe(sessionID string, after uint64) ([]chat.Event, *chat.Subscriber, bool, error)
	Cancel(ctx context.Context, userID, sessionID string) error
	FinalText(ctx context.Context, sessionID string) (string, error)
	History(ctx context.Context, userID, conversationID, cursor string, limit int) (chat.Page, error)
	State(ctx context.Context, userID, conversationID string) (chat.State, error)
	Opening(ctx context.Context, userID, conversationID string) (chat.Message, error)
	OwnsSession(ctx context.Context, userID, sessionID string) error
	Forget(conversationID string)
}

type sendRequest struct {
	Text string `json:"text"`
}

func (d Deps) sendMessage() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		var body sendRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		turn, err := d.Chat.Send(r.Context(), userID, r.PathValue("id"), body.Text)
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		// реплика в очереди принята, но хода пока нет: сессии в ответе не будет
		if turn.Queued {
			WriteJSON(w, http.StatusAccepted, turn)
			return
		}
		WriteJSON(w, http.StatusCreated, turn)
	}
}

func (d Deps) sessionEvents() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		sessionID := r.PathValue("id")
		if err := d.Chat.OwnsSession(r.Context(), userID, sessionID); err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		after, err := parseLastEventID(r)
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		replay, sub, reset, err := d.Chat.Subscribe(sessionID, after)
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		stream := &sseWriter{w: w, rc: http.NewResponseController(w)}

		if reset {
			d.writeReset(r, stream, sessionID)
		}
		for _, event := range replay {
			if !stream.event(event) {
				return
			}
		}
		if sub == nil {
			return
		}
		defer sub.Close()

		heartbeat := time.NewTicker(sseHeartbeat)
		defer heartbeat.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case event, open := <-sub.Events():
				if !open {
					if sub.Gapped() {
						d.writeReset(r, stream, sessionID)
					}
					return
				}
				if !stream.event(event) {
					return
				}
			case <-heartbeat.C:
				if !stream.comment("ping") {
					return
				}
			}
		}
	}
}

func (d Deps) conversationMessages() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		limit, err := pageLimit(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		page, err := d.Chat.History(r.Context(), userID, r.PathValue("id"), r.URL.Query().Get("cursor"), limit)
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		WriteJSON(w, http.StatusOK, page)
	}
}

func (d Deps) conversationState() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		state, err := d.Chat.State(r.Context(), userID, r.PathValue("id"))
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		WriteJSON(w, http.StatusOK, state)
	}
}

func (d Deps) cancelSession() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		if err := d.Chat.Cancel(r.Context(), userID, r.PathValue("id")); err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// отдаёт признак перезагрузки состояния вместе с итоговым текстом из истории.
func (d Deps) writeReset(r *http.Request, stream *sseWriter, sessionID string) {
	text, err := d.Chat.FinalText(r.Context(), sessionID)
	if err != nil {
		d.Log.Warn("reset without final text", "session_id", sessionID, "error", err)
	}
	stream.event(chat.Event{Data: core.Event{
		SessionID: sessionID,
		Kind:      resetEventKind,
		Text:      text,
	}})
}

func chatError(err error) error {
	switch {
	case errors.Is(err, chat.ErrValidation):
		return Validation("реплика не прошла проверку")
	case errors.Is(err, chat.ErrNotFound):
		return NotFound()
	}
	return err
}

func pageLimit(r *http.Request) (int, error) {
	value := r.URL.Query().Get("limit")
	if value == "" {
		return chat.PageSize, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit <= 0 || limit > chat.MaxPageSize {
		return 0, Validation("размер страницы вне допустимого диапазона")
	}
	return limit, nil
}

func parseLastEventID(r *http.Request) (uint64, error) {
	value := r.Header.Get(lastEventID)
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: Last-Event-ID is not a number", chat.ErrValidation)
	}
	return id, nil
}

type sseWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (s *sseWriter) event(event chat.Event) bool {
	payload, err := json.Marshal(event.Data)
	if err != nil {
		return false
	}
	// у собственных событий транспорта идентификатора нет: продолжать с них нельзя
	prefix := ""
	if event.ID > 0 {
		prefix = fmt.Sprintf("id: %d\n", event.ID)
	}
	_, err = fmt.Fprintf(s.w, "%sevent: %s\ndata: %s\n\n", prefix, event.Data.Kind, payload)
	if err != nil {
		return false
	}
	return s.rc.Flush() == nil
}

func (s *sseWriter) comment(text string) bool {
	if _, err := fmt.Fprintf(s.w, ": %s\n\n", text); err != nil {
		return false
	}
	return s.rc.Flush() == nil
}
