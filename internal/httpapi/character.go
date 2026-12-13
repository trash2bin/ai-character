// Карточка персонажа и первая реплика диалога.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/character"
)

// то, что транспорт просит у канона.
type Character interface {
	Card(ctx context.Context) (character.Card, error)
	SetGreeting(ctx context.Context, greeting string) (int, error)
	Rules(ctx context.Context) ([]character.Rule, error)
	SetRules(ctx context.Context, rules []character.Rule) (int, error)
}

func (d Deps) characterCard() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.User(r.Context()); !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		card, err := d.Character.Card(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, characterError(err))
			return
		}
		WriteJSON(w, http.StatusOK, card)
	}
}

// открывает диалог: в пустом появляется первая реплика из канона, в непустом она уже есть.
func (d Deps) openConversation() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		message, err := d.Chat.Opening(r.Context(), userID, r.PathValue("id"))
		if err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		WriteJSON(w, http.StatusOK, message)
	}
}

type greetingRequest struct {
	Greeting string `json:"greeting"`
}

// правка приветствия из приёмки: та же операция повторяется командой seed.
func (d Deps) updateGreeting() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body greetingRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		version, err := d.Character.SetGreeting(r.Context(), body.Greeting)
		if err != nil {
			WriteError(w, r, d.Log, characterError(err))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]int{"version": version})
	}
}

type rulesRequest struct {
	Rules []character.Rule `json:"rules"`
}

// правила поведения: список заменяется целиком, порядок задаётся местом в списке.
func (d Deps) characterRules() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rules, err := d.Character.Rules(r.Context())
		if err != nil {
			WriteError(w, r, d.Log, characterError(err))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"rules": rules})
	}
}

func (d Deps) updateRules() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body rulesRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		version, err := d.Character.SetRules(r.Context(), body.Rules)
		if err != nil {
			WriteError(w, r, d.Log, characterError(err))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]int{"version": version})
	}
}

func characterError(err error) error {
	switch {
	case errors.Is(err, character.ErrInvalid):
		return Validation("канон не прошёл проверку")
	case errors.Is(err, character.ErrNotFound):
		return Internal(err)
	}
	return err
}

// сброс диалога: удаление, а не новый пустой чат, иначе старое содержимое остаётся в истории.
func (d Deps) resetConversation() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			WriteError(w, r, d.Log, Unauthorized(nil))
			return
		}
		conversationID := r.PathValue("id")
		if err := d.Conversations.ResetConversation(r.Context(), userID, conversationID); err != nil {
			WriteError(w, r, d.Log, chatError(err))
			return
		}
		d.Chat.Forget(conversationID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// то, что транспорт просит у хранилища диалогов.
type Conversations interface {
	ResetConversation(ctx context.Context, userID, conversationID string) error
	ConversationOwner(ctx context.Context, conversationID string) (string, error)
}
