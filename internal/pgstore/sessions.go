// Запись и чтение состояния сессии с историей диалога в одной транзакции.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

// применяет состояние и дописывает сообщения атомарно: фиксация с номером
// не больше сохранённого отвергается целиком, и тогда не пишется ни состояние, ни история.
func (s *Store) CommitTurn(ctx context.Context, state core.SessionState, messages []core.Message) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode session state: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin commit: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// блокировка диалога делает выдачу номеров сообщений последовательной
	if _, err := q.LockConversation(ctx, state.ConversationID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("commit turn: %w", store.ErrNotFound)
		}
		return fmt.Errorf("lock conversation: %w", err)
	}
	applied, err := q.CommitState(ctx, sqlcdb.CommitStateParams{
		ID:             state.ID,
		ConversationID: state.ConversationID,
		UserID:         state.UserID,
		Status:         string(state.Status),
		CommitSeq:      state.CommitSeq,
		UpdatedAtUnix:  state.UpdatedAtUnix,
		State:          encoded,
	})
	if err != nil {
		return fmt.Errorf("commit session state: %w", err)
	}
	if applied == 0 {
		s.log.Warn("stale commit rejected", "session_id", state.ID, "commit_seq", state.CommitSeq)
		return tx.Rollback(ctx)
	}
	if len(messages) > 0 {
		if err := s.appendMessages(ctx, q, state.ConversationID, messages); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) appendMessages(ctx context.Context, q *sqlcdb.Queries, conversationID string, messages []core.Message) error {
	// номер выдаётся общим счётчиком сообщений и заметок
	seq, err := q.LastStreamSeq(ctx, conversationID)
	if err != nil {
		return fmt.Errorf("read last message sequence: %w", err)
	}
	for _, message := range messages {
		parts, err := json.Marshal(message.Parts)
		if err != nil {
			return fmt.Errorf("encode message parts: %w", err)
		}
		seq++
		if err := q.InsertMessage(ctx, sqlcdb.InsertMessageParams{
			ConversationID: conversationID,
			Seq:            seq,
			Role:           string(message.Role),
			Parts:          parts,
		}); err != nil {
			return fmt.Errorf("append message: %w", err)
		}
	}
	if err := q.TouchConversation(ctx, sqlcdb.TouchConversationParams{
		ID:          conversationID,
		UpdatedAtMs: time.Now().UnixMilli(),
	}); err != nil {
		return fmt.Errorf("touch conversation: %w", err)
	}
	return nil
}

// отдаёт страницу истории от старых к новым и курсор на предыдущую.
// Курсор это seq самой старой реплики страницы; пустая строка значит «дальше ничего нет».
func (s *Store) LoadHistoryPage(ctx context.Context, conversationID, cursor string, limit int) ([]chat.StoredMessage, string, error) {
	beforeSeq := int64(0)
	if cursor != "" {
		parsed, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || parsed <= 0 {
			return nil, "", fmt.Errorf("%w: cursor is not a message number", ErrInvalidCursor)
		}
		beforeSeq = parsed
	}
	rows, err := s.q.LoadMessagesPage(ctx, sqlcdb.LoadMessagesPageParams{
		ConversationID: conversationID,
		Column2:        beforeSeq,
		Limit:          int32(limit),
	})
	if err != nil {
		return nil, "", fmt.Errorf("load messages page: %w", err)
	}
	messages := make([]chat.StoredMessage, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		var parts []core.Part
		if err := json.Unmarshal(rows[i].Parts, &parts); err != nil {
			return nil, "", fmt.Errorf("decode message parts: %w", err)
		}
		messages = append(messages, chat.StoredMessage{
			Seq:     rows[i].Seq,
			Message: core.Message{Role: core.Role(rows[i].Role), Parts: parts},
			Source:  rows[i].Source,
		})
	}
	// полная страница означает «есть ещё», кроме случая когда дошли до первой реплики
	next := ""
	if len(rows) > 0 {
		if oldest := rows[len(rows)-1].Seq; len(rows) == limit && oldest > 1 {
			next = strconv.FormatInt(oldest, 10)
		}
	}
	return messages, next, nil
}

// SessionOwner отдаёт владельца сессии: по нему проверяется доступ к потоку событий.
func (s *Store) SessionOwner(ctx context.Context, sessionID string) (string, error) {
	state, err := s.LoadState(ctx, sessionID)
	if err != nil {
		return "", err
	}
	return state.UserID, nil
}

func (s *Store) LoadState(ctx context.Context, sessionID string) (core.SessionState, error) {
	raw, err := s.q.LoadState(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.SessionState{}, store.ErrNotFound
	}
	if err != nil {
		return core.SessionState{}, fmt.Errorf("load session state: %w", err)
	}
	state, err := decodeState(raw)
	if err != nil {
		return core.SessionState{}, err
	}
	return state, nil
}

// LoadHistory отдаёт то, что увидит модель: активную сводку и несжатый хвост.
// На возобновлении паузы и привязке к сессии история отдаётся целиком, иначе ядро
// не найдёт висящий вызов и откажется продолжать.
func (s *Store) LoadHistory(ctx context.Context, conversationID string) ([]core.Message, error) {
	active, err := s.SessionActive(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if active {
		return s.fullHistory(ctx, conversationID)
	}
	summary, hasSummary, err := s.ActiveSummary(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	from := int64(0)
	var previous *compaction.Summary
	if hasSummary {
		previous = &summary
		from = summary.CoversUntilSeq
	}
	uncovered, err := s.UncoveredMessages(ctx, conversationID, from)
	if err != nil {
		return nil, err
	}
	messages := make([]core.Message, 0, len(uncovered))
	for _, stored := range uncovered {
		messages = append(messages, stored.Message)
	}
	settings := s.compaction
	kept := compaction.Tail(messages, settings.TailMessages, settings.TailBudgetTokens)
	if hasSummary {
		// со сводкой модели уходит весь непокрытый отрезок: сжатие срабатывает раньше, чем он
		// перерастёт порог, а обрезка по числу реплик молча теряла середину разговора
		kept = compaction.Tail(messages, 0, compaction.HistoryGuardTokens)
		if len(kept) < len(messages) && s.log != nil {
			s.log.Warn("uncovered history is cut to the guard",
				"conversation", conversationID, "dropped", len(messages)-len(kept))
		}
	}
	return compaction.Assemble(previous, kept), nil
}

func (s *Store) fullHistory(ctx context.Context, conversationID string) ([]core.Message, error) {
	rows, err := s.q.LoadHistory(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("load history: %w", err)
	}
	all := make([]core.Message, 0, len(rows))
	for _, row := range rows {
		var parts []core.Part
		if err := json.Unmarshal(row.Parts, &parts); err != nil {
			return nil, fmt.Errorf("decode message parts: %w", err)
		}
		all = append(all, core.Message{Role: core.Role(row.Role), Parts: parts})
	}
	// промпт пишется копией на каждый ход: истории нужна только последняя копия
	last := -1
	for index, message := range all {
		if message.Role == core.RoleSystem {
			last = index
		}
	}
	kept := all[:0]
	for index, message := range all {
		if message.Role == core.RoleSystem && index != last {
			continue
		}
		kept = append(kept, message)
	}
	return kept, nil
}

// отдаёт состояние последней сессии диалога: по нему фронт привязывается
// к диалогу, не зная идентификатора сессии.
func (s *Store) LatestSession(ctx context.Context, conversationID string) (core.SessionState, error) {
	raw, err := s.q.LatestState(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.SessionState{}, store.ErrNotFound
	}
	if err != nil {
		return core.SessionState{}, fmt.Errorf("load latest session state: %w", err)
	}
	return decodeState(raw)
}

func (s *Store) AppendSession(ctx context.Context, record store.SessionRecord) error {
	result, err := json.Marshal(record.Result)
	if err != nil {
		return fmt.Errorf("encode session result: %w", err)
	}
	err = s.q.UpsertSessionResult(ctx, sqlcdb.UpsertSessionResultParams{
		SessionID: record.ID,
		UserID:    record.UserID,
		At:        pgtype.Timestamptz{Time: record.At, Valid: true},
		Result:    result,
	})
	if err != nil {
		return fmt.Errorf("save session result: %w", err)
	}
	return nil
}

func decodeState(raw []byte) (core.SessionState, error) {
	var state core.SessionState
	if err := json.Unmarshal(raw, &state); err != nil {
		return core.SessionState{}, fmt.Errorf("decode session state: %w", err)
	}
	return state, nil
}
