// Маршруты реакций под репликой персонажа: постановка, замена и снятие.
// Реакция это событие разговора, а не параметр: она ничего не двигает в базе.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/obs"
	"github.com/trash2bin/ai-character/internal/reaction"
)

// CodeReactionFailed отказ хранилища реакций: пилюля не легла под реплику.
const CodeReactionFailed Code = "reaction_failed"

// Reactions ставит и снимает реакцию человека под репликой персонажа.
type Reactions interface {
	SetReaction(ctx context.Context, conversationID, userID string, seq int64, value reaction.Reaction) error
	DeleteReaction(ctx context.Context, conversationID, userID string, seq int64) error
}

type reactionRequest struct {
	Reaction string `json:"reaction"`
}

// reactionRoutes вешает маршруты реакций; без хранилища их нет вовсе.
func (d Deps) reactionRoutes(mux *http.ServeMux) {
	if d.Reactions == nil {
		return
	}
	mux.Handle("PUT /api/conversations/{id}/messages/{seq}/reaction", d.setReaction())
	mux.Handle("DELETE /api/conversations/{id}/messages/{seq}/reaction", d.deleteReaction())
}

func (d Deps) setReaction() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		conversationID := r.PathValue("id")
		seq, err := messageSeqOf(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		var body reactionRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		value, ok := reaction.Parse(body.Reaction)
		if !ok {
			WriteError(w, r, d.Log, Validation("неизвестная реакция"))
			return
		}
		if !d.ownsConversation(w, r, conversationID, userID) {
			return
		}
		if err := d.Reactions.SetReaction(r.Context(), conversationID, userID, seq, value); err != nil {
			d.writeReactionFailed(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// снятие идемпотентно: реакции нет — ответ всё равно успешный
func (d Deps) deleteReaction() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		conversationID := r.PathValue("id")
		seq, err := messageSeqOf(r)
		if err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		if !d.ownsConversation(w, r, conversationID, userID) {
			return
		}
		if err := d.Reactions.DeleteReaction(r.Context(), conversationID, userID, seq); err != nil {
			d.writeReactionFailed(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// чужой диалог неотличим от несуществующего: реакции не выходят за скоуп cookie.
// без проверяющего владельца запись запрещена: ошибка сборки не открывает чужие диалоги.
func (d Deps) ownsConversation(w http.ResponseWriter, r *http.Request, conversationID, userID string) bool {
	if d.Conversations == nil {
		WriteError(w, r, d.Log, NotFound())
		return false
	}
	owner, err := d.Conversations.ConversationOwner(r.Context(), conversationID)
	if err != nil || owner != userID {
		WriteError(w, r, d.Log, NotFound())
		return false
	}
	return true
}

// отказ реакции это не внутренняя ошибка: клиенту нужен свой код и статус 400.
func (d Deps) writeReactionFailed(w http.ResponseWriter, r *http.Request, cause error) {
	d.Log.Warn("reaction failed", "error", cause)
	if !errors.Is(cause, reaction.ErrNotAllowed) {
		WriteError(w, r, d.Log, cause)
		return
	}
	WriteJSON(w, http.StatusBadRequest, errorBody{Error: errorPayload{
		Code:      CodeReactionFailed,
		Message:   "реакция не сохранилась",
		RequestID: obs.RequestID(r.Context()),
	}})
}

func messageSeqOf(r *http.Request) (int64, error) {
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil || seq <= 0 {
		return 0, Validation("номер реплики должен быть положительным числом")
	}
	return seq, nil
}
