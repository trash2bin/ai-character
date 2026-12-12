// Сброс диалога для приёмки: удаляет переписку, её записи индекса и сессии; факты о человеке остаются.
package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

// удаляет диалог владельца целиком: сообщения и сессии уходят каскадом, привязка версии — явно.
func (s *Store) ResetConversation(ctx context.Context, userID, conversationID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin conversation reset: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)

	sessions, err := q.ListSessionIDs(ctx, conversationID)
	if err != nil {
		return fmt.Errorf("list conversation sessions: %w", err)
	}
	if len(sessions) > 0 {
		if err := q.DeleteSessionProfiles(ctx, sessions); err != nil {
			return fmt.Errorf("delete session profiles: %w", err)
		}
	}
	// текст удалённой переписки не должен находиться поиском: записи индекса гасятся здесь же
	if err := q.DeactivateConversationIndex(ctx, conversationID); err != nil {
		return fmt.Errorf("deactivate conversation index: %w", err)
	}
	deleted, err := q.DeleteConversation(ctx, sqlcdb.DeleteConversationParams{ID: conversationID, UserID: userID})
	if err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	if deleted == 0 {
		return errors.Join(store.ErrNotFound, fmt.Errorf("conversation %s belongs to nobody", conversationID))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit conversation reset: %w", err)
	}
	return nil
}
