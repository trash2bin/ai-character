// Реакции на реплику: постановка, снятие и чтение для пилюли и для контекста.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/reaction"
)

// Reactions отдаёт реакции человека на номера реплик: чужие пилюли в его историю не попадают.
func (s *Store) Reactions(ctx context.Context, conversationID, userID string) (map[int64]reaction.Reaction, error) {
	rows, err := s.q.ListMessageReactions(ctx, sqlcdb.ListMessageReactionsParams{
		ConversationID: conversationID,
		UserID:         userID,
	})
	if err != nil {
		return nil, fmt.Errorf("list reactions: %w", err)
	}
	reactions := make(map[int64]reaction.Reaction, len(rows))
	for _, row := range rows {
		reactions[row.Seq] = reaction.Reaction(row.Reaction)
	}
	return reactions, nil
}

// SetReaction ставит или заменяет реакцию: запись без реплики персонажа отвергается запросом.
func (s *Store) SetReaction(ctx context.Context, conversationID, userID string, seq int64, value reaction.Reaction) error {
	if _, err := s.q.SetMessageReaction(ctx, sqlcdb.SetMessageReactionParams{
		ConversationID: conversationID,
		Seq:            seq,
		UserID:         userID,
		Reaction:       string(value),
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s #%d", reaction.ErrNotAllowed, conversationID, seq)
		}
		return fmt.Errorf("set reaction: %w", err)
	}
	return nil
}

// DeleteReaction снимает реакцию; отсутствие строки не ошибка, снятие идемпотентно.
func (s *Store) DeleteReaction(ctx context.Context, conversationID, userID string, seq int64) error {
	if _, err := s.q.DeleteMessageReaction(ctx, sqlcdb.DeleteMessageReactionParams{
		ConversationID: conversationID,
		Seq:            seq,
		UserID:         userID,
	}); err != nil {
		return fmt.Errorf("delete reaction: %w", err)
	}
	return nil
}

// ReactionsForPrompt отдаёт последние реакции вместе с текстом реплик: модель решает сама, что они значат.
// Владелец берётся у диалога: реакции одного человека не попадают в контекст другого.
func (s *Store) ReactionsForPrompt(ctx context.Context, conversationID string, limit int) ([]reaction.OnReply, error) {
	userID, err := s.q.ConversationOwner(ctx, conversationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("conversation owner: %w", err)
	}
	rows, err := s.q.ListReactionsForPrompt(ctx, sqlcdb.ListReactionsForPromptParams{
		ConversationID: conversationID,
		UserID:         userID,
		RowLimit:       int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("reactions for the prompt: %w", err)
	}
	reactions := make([]reaction.OnReply, 0, len(rows))
	for _, row := range rows {
		reply, err := textOfParts(row.Parts)
		if err != nil {
			return nil, fmt.Errorf("decode reaction reply %d: %w", row.Seq, err)
		}
		reactions = append(reactions, reaction.OnReply{
			Seq: row.Seq, Reaction: reaction.Reaction(row.Reaction), Reply: reply,
		})
	}
	return reactions, nil
}

// textOfParts собирает текст реплики из частей сообщения.
func textOfParts(raw []byte) (string, error) {
	var parts []core.Part
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", err
	}
	text := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Kind == "text" && part.Text != "" {
			text = append(text, part.Text)
		}
	}
	return strings.Join(text, " "), nil
}
