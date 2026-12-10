// Учёт попыток и вызовов тулов: записи идут в порядке появления и без внешних ключей,
// чтобы сбой учёта не ронял сессию.
package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

func (s *Store) AppendUsage(ctx context.Context, record store.UsageRecord) error {
	usage, err := json.Marshal(record.Usage)
	if err != nil {
		return fmt.Errorf("encode usage: %w", err)
	}
	err = s.q.InsertUsageAttempt(ctx, sqlcdb.InsertUsageAttemptParams{
		At:                pgtype.Timestamptz{Time: record.At, Valid: true},
		SessionID:         record.SessionID,
		Turn:              int32(record.Turn),
		Attempt:           int32(record.Attempt),
		Provider:          record.Provider,
		Model:             record.Model,
		ProviderRequestID: record.ProviderRequestID,
		Usage:             usage,
		Error:             record.Error,
	})
	if err != nil {
		return fmt.Errorf("save usage attempt: %w", err)
	}
	return nil
}

func (s *Store) AppendToolUsage(ctx context.Context, record store.ToolUsageRecord) error {
	err := s.q.InsertToolUsage(ctx, sqlcdb.InsertToolUsageParams{
		At:         pgtype.Timestamptz{Time: record.At, Valid: true},
		SessionID:  record.SessionID,
		ToolName:   record.ToolName,
		DurationMs: record.DurationMS,
		Succeeded:  record.Succeeded,
		CostUsd:    record.CostUSD,
	})
	if err != nil {
		return fmt.Errorf("save tool usage: %w", err)
	}
	return nil
}

func (s *Store) LoadUsage(ctx context.Context, sessionID string) ([]store.UsageRecord, error) {
	rows, err := s.q.LoadUsage(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load usage: %w", err)
	}
	records := make([]store.UsageRecord, 0, len(rows))
	for _, row := range rows {
		var usage store.UsageRecord
		usage.At = row.At.Time
		usage.SessionID = row.SessionID
		usage.Turn = int(row.Turn)
		usage.Attempt = int(row.Attempt)
		usage.Provider = row.Provider
		usage.Model = row.Model
		usage.ProviderRequestID = row.ProviderRequestID
		usage.Error = row.Error
		if err := json.Unmarshal(row.Usage, &usage.Usage); err != nil {
			return nil, fmt.Errorf("decode usage: %w", err)
		}
		records = append(records, usage)
	}
	return records, nil
}
