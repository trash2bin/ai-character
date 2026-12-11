// Производный контекст в базе: заметки, сводки, журнал сжатий и блокировка диалога.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

// Действующая сводка диалога.
func (s *Store) ActiveSummary(ctx context.Context, conversationID string) (compaction.Summary, bool, error) {
	row, err := s.q.ActiveSummary(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return compaction.Summary{}, false, nil
	}
	if err != nil {
		return compaction.Summary{}, false, fmt.Errorf("load active summary: %w", err)
	}
	summary, err := summaryOf(row.ID, row.Narrative, row.OpenThreads, row.CoversUntilSeq, row.Model, row.CreatedAt.Time)
	return summary, err == nil, err
}

// Сообщения после сводки от старых к новым. Копии системного промпта пропускаются:
// текущий промпт приходит отдельно, а старые копии не содержание разговора.
func (s *Store) UncoveredMessages(ctx context.Context, conversationID string, after int64) ([]compaction.Message, error) {
	rows, err := s.q.MessagesAfter(ctx, sqlcdb.MessagesAfterParams{ConversationID: conversationID, Seq: after})
	if err != nil {
		return nil, fmt.Errorf("load uncovered messages: %w", err)
	}
	messages, err := messagesOf(rows)
	if err != nil {
		return nil, err
	}
	kept := messages[:0]
	for _, message := range messages {
		if message.Message.Role == core.RoleSystem {
			continue
		}
		kept = append(kept, message)
	}
	return kept, nil
}

// Скрытый поток в порядке появления.
func (s *Store) Notes(ctx context.Context, conversationID string) ([]compaction.Note, error) {
	rows, err := s.q.ListNotes(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("load notes: %w", err)
	}
	notes := make([]compaction.Note, 0, len(rows))
	for _, row := range rows {
		notes = append(notes, compaction.Note{
			Seq: row.Seq, Kind: row.Kind, Text: row.Text, SourceRef: row.SourceRef.String,
		})
	}
	return notes, nil
}

// Заметки для блока промпта.
func (s *Store) NoteLines(ctx context.Context, conversationID string, limit int) ([]string, error) {
	notes, err := s.Notes(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	return compaction.NoteLines(notes, limit), nil
}

// Скрытая заметка получает номер из общего счётчика.
func (s *Store) SaveNote(ctx context.Context, conversationID, kind, text, sourceRef string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin note: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	seq, err := nextSeq(ctx, q, conversationID)
	if err != nil {
		return 0, err
	}
	inserted, err := q.InsertNote(ctx, sqlcdb.InsertNoteParams{
		ConversationID: conversationID,
		Seq:            seq,
		Kind:           kind,
		Text:           text,
		SourceRef:      pgtype.Text{String: sourceRef, Valid: sourceRef != ""},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// тот же источник уже записан: повторная заметка не нужна
		if err := tx.Commit(ctx); err != nil {
			return 0, fmt.Errorf("commit note: %w", err)
		}
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("insert note: %w", err)
	}
	if err := q.TouchConversation(ctx, sqlcdb.TouchConversationParams{ID: conversationID, UpdatedAtMs: time.Now().UnixMilli()}); err != nil {
		return 0, fmt.Errorf("touch conversation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit note: %w", err)
	}
	return inserted, nil
}

// Новая сводка становится активной, прежняя остаётся для отката.
func (s *Store) SaveSummary(ctx context.Context, conversationID string, summary compaction.Summary, coversUntil int64) (compaction.Summary, error) {
	threads, err := json.Marshal(summary.OpenThreads)
	if err != nil {
		return compaction.Summary{}, fmt.Errorf("encode open threads: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return compaction.Summary{}, fmt.Errorf("begin summary: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	if err := q.DemoteSummaries(ctx, conversationID); err != nil {
		return compaction.Summary{}, fmt.Errorf("demote summaries: %w", err)
	}
	id, err := q.InsertSummary(ctx, sqlcdb.InsertSummaryParams{
		ConversationID: conversationID,
		Narrative:      summary.Narrative,
		OpenThreads:    threads,
		CoversUntilSeq: coversUntil,
		Model:          summary.Model,
	})
	if err != nil {
		return compaction.Summary{}, fmt.Errorf("insert summary: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return compaction.Summary{}, fmt.Errorf("commit summary: %w", err)
	}
	summary.ID = id
	summary.CoversUntilSeq = coversUntil
	summary.CreatedAt = time.Now()
	return summary, nil
}

// Активность возвращается предыдущей сводке.
func (s *Store) RollbackSummary(ctx context.Context, conversationID string) (compaction.Summary, bool, error) {
	active, err := s.q.ActiveSummary(ctx, conversationID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return compaction.Summary{}, false, fmt.Errorf("load active summary: %w", err)
	}
	from := int64(0)
	if err == nil {
		from = active.ID
	}
	rows, err := s.q.SummariesBefore(ctx, sqlcdb.SummariesBeforeParams{ConversationID: conversationID, ID: from})
	if err != nil {
		return compaction.Summary{}, false, fmt.Errorf("load previous summary: %w", err)
	}
	if len(rows) == 0 {
		return compaction.Summary{}, false, nil
	}
	previous := rows[0]
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return compaction.Summary{}, false, fmt.Errorf("begin rollback: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	if err := q.DemoteSummaries(ctx, conversationID); err != nil {
		return compaction.Summary{}, false, fmt.Errorf("demote summaries: %w", err)
	}
	if err := q.PromoteSummary(ctx, previous.ID); err != nil {
		return compaction.Summary{}, false, fmt.Errorf("promote summary: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return compaction.Summary{}, false, fmt.Errorf("commit rollback: %w", err)
	}
	summary, err := summaryOf(previous.ID, previous.Narrative, previous.OpenThreads, previous.CoversUntilSeq, previous.Model, previous.CreatedAt.Time)
	return summary, err == nil, err
}

// Запись журнала сжатий.
func (s *Store) SaveRun(ctx context.Context, conversationID string, run compaction.Run) (int64, error) {
	id, err := s.q.InsertCompactionRun(ctx, sqlcdb.InsertCompactionRunParams{
		ConversationID: conversationID,
		Trigger:        run.Trigger,
		BeforeTokens:   int32(run.BeforeTokens),
		AfterTokens:    int32(run.AfterTokens),
		SummaryID:      pgtype.Int8{Int64: run.SummaryID, Valid: run.SummaryID != 0},
		Model:          run.Model,
		CostUsd:        run.CostUSD,
		Error:          run.Error,
	})
	if err != nil {
		return 0, fmt.Errorf("insert compaction run: %w", err)
	}
	return id, nil
}

func (s *Store) Runs(ctx context.Context, conversationID string, limit int) ([]compaction.Run, error) {
	rows, err := s.q.CompactionRuns(ctx, sqlcdb.CompactionRunsParams{ConversationID: conversationID, Limit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("load compaction runs: %w", err)
	}
	runs := make([]compaction.Run, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, compaction.Run{
			ID:           row.ID,
			Trigger:      row.Trigger,
			BeforeTokens: int(row.BeforeTokens),
			AfterTokens:  int(row.AfterTokens),
			SummaryID:    row.SummaryID.Int64,
			Model:        row.Model,
			CostUSD:      row.CostUsd,
			Error:        row.Error,
			At:           row.At.Time,
		})
	}
	return runs, nil
}

// Диалог не трогали дольше объявленного простоя.
func (s *Store) Idle(ctx context.Context, conversationID string, idle time.Duration) (bool, error) {
	conversation, err := s.LoadConversation(ctx, conversationID)
	if err != nil {
		return false, err
	}
	updated := time.UnixMilli(conversation.UpdatedAtUnixMillis)
	return time.Since(updated) >= idle, nil
}

// Страница простаивающих диалогов после курсора: без курсора тик смотрел бы одни и те же строки.
func (s *Store) IdleConversations(ctx context.Context, before time.Time, after compaction.IdleCursor, limit int) ([]compaction.IdleConversation, error) {
	rows, err := s.q.IdleConversations(ctx, sqlcdb.IdleConversationsParams{
		BeforeMs: before.UnixMilli(),
		AfterMs:  after.UpdatedAtMillis,
		AfterID:  after.ID,
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("load idle conversations: %w", err)
	}
	conversations := make([]compaction.IdleConversation, 0, len(rows))
	for _, row := range rows {
		conversations = append(conversations, compaction.IdleConversation{ID: row.ID, UpdatedAtMillis: row.UpdatedAtMs})
	}
	return conversations, nil
}

// Число непокрытых сообщений: дешёвая проверка перед сборкой промпта.
func (s *Store) UncoveredCount(ctx context.Context, conversationID string, after int64) (int, error) {
	count, err := s.q.UncoveredCount(ctx, sqlcdb.UncoveredCountParams{ConversationID: conversationID, Seq: after})
	if err != nil {
		return 0, fmt.Errorf("count uncovered messages: %w", err)
	}
	return int(count), nil
}

// Идёт ли по диалогу сессия: сжатие тогда подождёт.
func (s *Store) SessionActive(ctx context.Context, conversationID string) (bool, error) {
	raw, err := s.q.LatestState(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load latest session: %w", err)
	}
	state, err := decodeState(raw)
	if err != nil {
		return false, err
	}
	return state.Status == core.StatusRunning || state.Status == core.StatusWaiting, nil
}

// Идёт ли по диалогу ход прямо сейчас: публикация тогда откладывается.
func (s *Store) SessionRunning(ctx context.Context, conversationID string) (bool, error) {
	running, err := s.q.SessionRunning(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load session activity: %w", err)
	}
	return running, nil
}

// Стоимость прогона из записи результата.
func (s *Store) SessionCost(ctx context.Context, sessionID string) (float64, error) {
	if sessionID == "" {
		return 0, nil
	}
	cost, err := s.q.SessionCost(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load session cost: %w", err)
	}
	return cost, nil
}

// Advisory lock диалога: переживает падение воркера, в отличие от мьютекса.
func (s *Store) TryLock(ctx context.Context, conversationID string) (func(), bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire connection for lock: %w", err)
	}
	var acquired bool
	if err := conn.QueryRow(ctx, "select pg_try_advisory_lock(hashtext($1))", conversationID).Scan(&acquired); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("take compaction lock: %w", err)
	}
	if !acquired {
		conn.Release()
		return nil, false, nil
	}
	return func() {
		if _, err := conn.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock(hashtext($1))", conversationID); err != nil {
			s.log.Warn("compaction lock is not released", "conversation", conversationID, "error", err)
		}
		conn.Release()
	}, true, nil
}

// Номер из общего счётчика сообщений и заметок под блокировкой диалога.
func nextSeq(ctx context.Context, q *sqlcdb.Queries, conversationID string) (int64, error) {
	if _, err := q.LockConversation(ctx, conversationID); err != nil {
		return 0, fmt.Errorf("lock conversation: %w", err)
	}
	seq, err := q.LastStreamSeq(ctx, conversationID)
	if err != nil {
		return 0, fmt.Errorf("read last stream sequence: %w", err)
	}
	return seq + 1, nil
}

func messagesOf(rows []sqlcdb.MessagesAfterRow) ([]compaction.Message, error) {
	messages := make([]compaction.Message, 0, len(rows))
	for _, row := range rows {
		var parts []core.Part
		if err := json.Unmarshal(row.Parts, &parts); err != nil {
			return nil, fmt.Errorf("decode message parts: %w", err)
		}
		messages = append(messages, compaction.Message{
			Seq:     row.Seq,
			Message: core.Message{Role: core.Role(row.Role), Parts: parts},
			Source:  row.Source,
		})
	}
	return messages, nil
}

func summaryOf(id int64, narrative string, threads []byte, coversUntil int64, model string, created time.Time) (compaction.Summary, error) {
	summary := compaction.Summary{
		ID: id, Narrative: narrative, CoversUntilSeq: coversUntil, Model: model, CreatedAt: created,
	}
	if len(threads) > 0 {
		if err := json.Unmarshal(threads, &summary.OpenThreads); err != nil {
			return compaction.Summary{}, fmt.Errorf("decode open threads: %w", err)
		}
	}
	return summary, nil
}
