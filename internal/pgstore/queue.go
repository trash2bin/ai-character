// Очередь реплик: принятая во время хода реплика ждёт ответа и не теряется при перезапуске.
package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

// ставит реплику в очередь диалога: порядок задаёт номер вставки.
func (s *Store) QueueReply(ctx context.Context, conversationID, text string) (int64, error) {
	if conversationID == "" || text == "" {
		return 0, errors.New("conversation id and text are required")
	}
	id, err := s.q.QueueReply(ctx, sqlcdb.QueueReplyParams{ConversationID: conversationID, Text: text})
	if err != nil {
		return 0, fmt.Errorf("queue reply: %w", err)
	}
	return id, nil
}

// отдаёт очередь диалога в порядке отправки, ничего не удаляя.
func (s *Store) PendingReplies(ctx context.Context, conversationID string) ([]chat.PendingReply, error) {
	rows, err := s.q.PendingReplies(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("load pending replies: %w", err)
	}
	replies := make([]chat.PendingReply, 0, len(rows))
	for _, row := range rows {
		replies = append(replies, chat.PendingReply{ID: row.ID, Text: row.Text})
	}
	return replies, nil
}

// разбирает очередь: все реплики кроме последней дописываются в лог, последняя остаётся
// в очереди до старта своего хода, поэтому падение между шагами реплику не теряет.
func (s *Store) ClaimReplies(ctx context.Context, conversationID string) (chat.PendingReply, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return chat.PendingReply{}, false, fmt.Errorf("begin claim replies: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// блокировка диалога держит выдачу номеров сообщений: реплики встают в лог по порядку
	if _, err := q.LockConversation(ctx, conversationID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return chat.PendingReply{}, false, store.ErrNotFound
		}
		return chat.PendingReply{}, false, fmt.Errorf("lock conversation: %w", err)
	}
	rows, err := q.LockPendingReplies(ctx, conversationID)
	if err != nil {
		return chat.PendingReply{}, false, fmt.Errorf("lock pending replies: %w", err)
	}
	if len(rows) == 0 {
		return chat.PendingReply{}, false, nil
	}
	last := rows[len(rows)-1]
	earlier := rows[:len(rows)-1]
	if len(earlier) > 0 {
		ids := make([]int64, 0, len(earlier))
		messages := make([]core.Message, 0, len(earlier))
		for _, row := range earlier {
			ids = append(ids, row.ID)
			messages = append(messages, core.Message{
				Role:  core.RoleUser,
				Parts: []core.Part{{Kind: "text", Text: row.Text}},
			})
		}
		if err := s.appendMessages(ctx, q, conversationID, messages); err != nil {
			return chat.PendingReply{}, false, err
		}
		if err := q.DeleteReplies(ctx, sqlcdb.DeleteRepliesParams{ConversationID: conversationID, Column2: ids}); err != nil {
			return chat.PendingReply{}, false, fmt.Errorf("delete claimed replies: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return chat.PendingReply{}, false, fmt.Errorf("commit claim replies: %w", err)
	}
	return chat.PendingReply{ID: last.ID, Text: last.Text}, true, nil
}

// убирает реплику после того, как её ход действительно начался.
func (s *Store) DropReply(ctx context.Context, conversationID string, id int64) error {
	if err := s.q.DeleteReplies(ctx, sqlcdb.DeleteRepliesParams{ConversationID: conversationID, Column2: []int64{id}}); err != nil {
		return fmt.Errorf("drop answered reply: %w", err)
	}
	return nil
}

// число ждущих ответа реплик: клиент показывает его в состоянии диалога.
func (s *Store) PendingCount(ctx context.Context, conversationID string) (int, error) {
	count, err := s.q.CountPendingReplies(ctx, conversationID)
	if err != nil {
		return 0, fmt.Errorf("count pending replies: %w", err)
	}
	return int(count), nil
}

// диалоги с очередью: по ним фоновый обход ищет забытые реплики.
func (s *Store) QueuedConversations(ctx context.Context) ([]string, error) {
	ids, err := s.q.ConversationsWithPending(ctx)
	if err != nil {
		return nil, fmt.Errorf("list conversations with pending replies: %w", err)
	}
	return ids, nil
}
