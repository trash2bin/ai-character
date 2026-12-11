// Диалоги и бюджет: создание идемпотентно для владельца, чужой идентификатор не захватывается.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/jobs"
)

// создаёт пользователя при первом обращении: повторный вызов ничего не меняет.
func (s *Store) EnsureUser(ctx context.Context, userID string) error {
	if userID == "" {
		return errors.New("user id is required")
	}
	if err := s.q.UpsertUser(ctx, userID); err != nil {
		return fmt.Errorf("ensure user: %w", err)
	}
	return nil
}

func (s *Store) CreateConversation(ctx context.Context, conversation core.Conversation) error {
	if conversation.ID == "" || conversation.UserID == "" {
		return errors.New("conversation id and user id are required")
	}
	if conversation.CreatedAtUnix == 0 {
		conversation.CreatedAtUnix = time.Now().Unix()
	}
	if conversation.UpdatedAtUnixMillis == 0 {
		conversation.UpdatedAtUnixMillis = conversation.CreatedAtUnix * 1000
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin conversation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// синтетические пользователи фоновых прогонов заводятся здесь же
	if err := q.UpsertUser(ctx, conversation.UserID); err != nil {
		return fmt.Errorf("save conversation owner: %w", err)
	}
	created, err := q.CreateConversation(ctx, sqlcdb.CreateConversationParams{
		ID:            conversation.ID,
		UserID:        conversation.UserID,
		CreatedAtUnix: conversation.CreatedAtUnix,
		UpdatedAtMs:   conversation.UpdatedAtUnixMillis,
	})
	if err != nil {
		return fmt.Errorf("create conversation: %w", err)
	}
	if created == 0 {
		existing, err := q.LoadConversation(ctx, conversation.ID)
		if err != nil {
			return fmt.Errorf("load existing conversation: %w", err)
		}
		if existing.UserID != conversation.UserID {
			return store.ErrConversationOwned
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) LoadConversation(ctx context.Context, conversationID string) (core.Conversation, error) {
	row, err := s.q.LoadConversation(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Conversation{}, store.ErrNotFound
	}
	if err != nil {
		return core.Conversation{}, fmt.Errorf("load conversation: %w", err)
	}
	return conversationFrom(row), nil
}

func (s *Store) ListConversations(ctx context.Context, userID string) ([]core.Conversation, error) {
	rows, err := s.q.ListConversations(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	conversations := make([]core.Conversation, 0, len(rows))
	for _, row := range rows {
		conversations = append(conversations, conversationFrom(row))
	}
	return conversations, nil
}

func conversationFrom(row sqlcdb.Conversation) core.Conversation {
	return core.Conversation{
		ID:                  row.ID,
		UserID:              row.UserID,
		CreatedAtUnix:       row.CreatedAtUnix,
		UpdatedAtUnixMillis: row.UpdatedAtMs,
	}
}

// отдаёт бюджет из конфигурации: таблица plans остаётся точкой роста.
// Синтетический пользователь задания получает урезанный бюджет турнов.
func (s *Store) ResolveBudget(_ context.Context, userID string) (core.Budget, error) {
	budget := s.budget
	switch {
	case jobs.IsSummaryUser(userID):
		if s.summaryBudget.MaxTurns > 0 {
			budget = s.summaryBudget
		} else {
			budget = s.jobBudget
		}
	case jobs.IsUser(userID):
		budget = s.jobBudget
	}
	budget.ModelFallbacks = append([]string(nil), budget.ModelFallbacks...)
	return budget, nil
}
