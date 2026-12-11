// Первая реплика персонажа: пишется один раз в пустой диалог, повторный запрос её не дублирует.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

// отдаёт первую реплику диалога: в пустом диалоге дописывает её, в непустом возвращает существующую.
func (s *Store) EnsureOpening(ctx context.Context, conversationID, text string) (chat.StoredMessage, error) {
	if conversationID == "" || text == "" {
		return chat.StoredMessage{}, errors.New("conversation id and opening text are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return chat.StoredMessage{}, fmt.Errorf("begin opening: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// блокировка диалога ставит первую реплику в очередь к ходам, которые пишут историю
	if _, err := q.LockConversation(ctx, conversationID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return chat.StoredMessage{}, store.ErrNotFound
		}
		return chat.StoredMessage{}, fmt.Errorf("lock conversation: %w", err)
	}
	first, err := q.FirstMessage(ctx, conversationID)
	if err == nil {
		message, err := decodeStoredMessage(conversationID, first.Seq, first.Role, first.Parts)
		if err != nil {
			return chat.StoredMessage{}, err
		}
		return message, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return chat.StoredMessage{}, fmt.Errorf("read first message: %w", err)
	}
	parts, err := json.Marshal([]core.Part{{Kind: "text", Text: text}})
	if err != nil {
		return chat.StoredMessage{}, fmt.Errorf("encode opening parts: %w", err)
	}
	// номер берётся из общего счётчика: заметка могла занять первый номер
	seq, err := nextSeq(ctx, q, conversationID)
	if err != nil {
		return chat.StoredMessage{}, err
	}
	if err := q.InsertMessage(ctx, sqlcdb.InsertMessageParams{
		ConversationID: conversationID,
		Seq:            seq,
		Role:           string(core.RoleAssistant),
		Parts:          parts,
	}); err != nil {
		return chat.StoredMessage{}, fmt.Errorf("write opening: %w", err)
	}
	if err := q.TouchConversation(ctx, sqlcdb.TouchConversationParams{
		ID:          conversationID,
		UpdatedAtMs: time.Now().UnixMilli(),
	}); err != nil {
		return chat.StoredMessage{}, fmt.Errorf("touch conversation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return chat.StoredMessage{}, fmt.Errorf("commit opening: %w", err)
	}
	return chat.StoredMessage{
		Seq:     seq,
		Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: text}}},
	}, nil
}

func decodeStoredMessage(conversationID string, seq int64, role string, raw []byte) (chat.StoredMessage, error) {
	var parts []core.Part
	if err := json.Unmarshal(raw, &parts); err != nil {
		return chat.StoredMessage{}, fmt.Errorf("decode message parts of %s: %w", conversationID, err)
	}
	return chat.StoredMessage{Seq: seq, Message: core.Message{Role: core.Role(role), Parts: parts}}, nil
}
