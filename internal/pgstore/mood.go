// Хранилище настроения: чтение с затуханием, изменение с журналом, сброс к базовой линии.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/mood"
)

// BaselineMood заводит строку настроения из темперамента профиля, не сбрасывая текущее состояние.
func (s *Store) BaselineMood(ctx context.Context, characterID string, baseline mood.Axes) error {
	if err := s.q.UpsertMoodBaseline(ctx, sqlcdb.UpsertMoodBaselineParams{
		CharacterID: characterID,
		Valence:     baseline.Valence,
		Energy:      baseline.Energy,
		Tension:     baseline.Tension,
	}); err != nil {
		return fmt.Errorf("save mood baseline: %w", err)
	}
	return nil
}

// MoodState отдаёт оси на сейчас: затухание считается при чтении и пишется под блокировкой,
// иначе два одновременных чтения дают две записи в журнале и теряют чужую дельту.
func (s *Store) MoodState(ctx context.Context, characterID string) (mood.State, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return mood.State{}, fmt.Errorf("begin mood read: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	if _, err := q.LockMood(ctx, characterID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return mood.State{}, fmt.Errorf("%w: mood of %s", store.ErrNotFound, characterID)
		}
		return mood.State{}, fmt.Errorf("lock mood: %w", err)
	}
	state, err := s.readMood(ctx, q, characterID)
	if err != nil {
		return mood.State{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return mood.State{}, fmt.Errorf("commit mood read: %w", err)
	}
	return state, nil
}

// ChangeMood применяет дельту и пишет журнал; для события повтор отклоняется уникальным индексом.
func (s *Store) ChangeMood(ctx context.Context, characterID string, change mood.Change, settings mood.Settings) (mood.State, mood.Delta, bool, error) {
	if err := mood.Validate(change); err != nil {
		return mood.State{}, mood.Delta{}, false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return mood.State{}, mood.Delta{}, false, fmt.Errorf("begin mood change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// строка блокируется до конца транзакции: два одновременных вызова не теряют дельту
	if _, err := q.LockMood(ctx, characterID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return mood.State{}, mood.Delta{}, false, fmt.Errorf("%w: mood of %s", store.ErrNotFound, characterID)
		}
		return mood.State{}, mood.Delta{}, false, fmt.Errorf("lock mood: %w", err)
	}
	state, err := s.readMood(ctx, q, characterID)
	if err != nil {
		return mood.State{}, mood.Delta{}, false, err
	}
	before := state.Axes
	var after mood.Axes
	var applied mood.Delta
	switch change.Source {
	case mood.SourceEvent:
		after, applied = mood.ApplyEvent(before, change.Delta)
	case mood.SourceReset:
		after, applied = mood.ApplyEvent(before, mood.Delta{
			Valence: state.Baseline.Valence - before.Valence,
			Energy:  state.Baseline.Energy - before.Energy,
			Tension: state.Baseline.Tension - before.Tension,
		})
	default:
		after, applied = mood.Apply(before, change.Delta, mood.Limits{MaxDelta: settings.MaxDeltaPerTurn})
	}
	change.Before = before
	change.After = after
	change.Delta = applied
	change.At = time.Now().UTC()
	if err := insertMoodChange(ctx, q, characterID, change); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// событие уже применено: настроение второй раз не меняется
			return state, mood.Delta{}, false, nil
		}
		return mood.State{}, mood.Delta{}, false, err
	}
	if err := q.SaveMoodAxes(ctx, sqlcdb.SaveMoodAxesParams{
		CharacterID: characterID,
		Valence:     after.Valence,
		Energy:      after.Energy,
		Tension:     after.Tension,
		UpdatedAt:   pgtype.Timestamptz{Time: change.At, Valid: true},
	}); err != nil {
		return mood.State{}, mood.Delta{}, false, fmt.Errorf("save mood axes: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mood.State{}, mood.Delta{}, false, fmt.Errorf("commit mood change: %w", err)
	}
	return mood.State{Axes: after, Baseline: state.Baseline, UpdatedAt: change.At}, applied, true, nil
}

// MoodJournal отдаёт последние изменения в обратном порядке.
func (s *Store) MoodJournal(ctx context.Context, characterID string, limit int) ([]mood.Change, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.q.ListMoodChanges(ctx, sqlcdb.ListMoodChangesParams{CharacterID: characterID, Limit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list mood changes: %w", err)
	}
	changes := make([]mood.Change, 0, len(rows))
	for _, row := range rows {
		changes = append(changes, mood.Change{
			Source:    mood.Source(row.Source),
			Reason:    row.Reason,
			SourceRef: row.SourceRef.String,
			Delta: mood.Delta{
				Valence: row.DeltaValence,
				Energy:  row.DeltaEnergy,
				Tension: row.DeltaTension,
			},
			Before: mood.Axes{Valence: row.BeforeValence, Energy: row.BeforeEnergy, Tension: row.BeforeTension},
			After:  mood.Axes{Valence: row.AfterValence, Energy: row.AfterEnergy, Tension: row.AfterTension},
			At:     row.CreatedAt.Time,
		})
	}
	return changes, nil
}

// readMood читает строку и сразу применяет затухание, пополняя журнал только при заметном смещении.
func (s *Store) readMood(ctx context.Context, q *sqlcdb.Queries, characterID string) (mood.State, error) {
	row, err := q.LoadMood(ctx, characterID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return mood.State{}, fmt.Errorf("%w: mood of %s", store.ErrNotFound, characterID)
		}
		return mood.State{}, fmt.Errorf("load mood: %w", err)
	}
	state := mood.State{
		Axes:      mood.Axes{Valence: row.Valence, Energy: row.Energy, Tension: row.Tension},
		Baseline:  mood.Axes{Valence: row.BaselineValence, Energy: row.BaselineEnergy, Tension: row.BaselineTension},
		UpdatedAt: row.UpdatedAt.Time,
	}
	decayed, delta, visible := mood.Decay(state, time.Now().UTC(), s.mood.HalfLife, s.mood.JournalThreshold)
	if !visible {
		// журнал молчит, но оси для ответа считаются уже с затуханием
		return decayed, nil
	}
	if err := q.SaveMoodAxes(ctx, sqlcdb.SaveMoodAxesParams{
		CharacterID: characterID,
		Valence:     decayed.Axes.Valence,
		Energy:      decayed.Axes.Energy,
		Tension:     decayed.Axes.Tension,
		UpdatedAt:   pgtype.Timestamptz{Time: decayed.UpdatedAt, Valid: true},
	}); err != nil {
		return mood.State{}, fmt.Errorf("save decayed mood: %w", err)
	}
	if err := insertMoodChange(ctx, q, characterID, mood.Change{
		Source: mood.SourceTime,
		Reason: "время прошло",
		Delta:  delta,
		Before: state.Axes,
		After:  decayed.Axes,
		At:     decayed.UpdatedAt,
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return mood.State{}, err
	}
	return decayed, nil
}

func insertMoodChange(ctx context.Context, q *sqlcdb.Queries, characterID string, change mood.Change) error {
	if err := mood.Validate(change); err != nil {
		return err
	}
	_, err := q.InsertMoodChange(ctx, sqlcdb.InsertMoodChangeParams{
		CharacterID:   characterID,
		Source:        string(change.Source),
		Reason:        change.Reason,
		SourceRef:     pgtype.Text{String: change.SourceRef, Valid: change.SourceRef != ""},
		DeltaValence:  change.Delta.Valence,
		DeltaEnergy:   change.Delta.Energy,
		DeltaTension:  change.Delta.Tension,
		BeforeValence: change.Before.Valence,
		BeforeEnergy:  change.Before.Energy,
		BeforeTension: change.Before.Tension,
		AfterValence:  change.After.Valence,
		AfterEnergy:   change.After.Energy,
		AfterTension:  change.After.Tension,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgx.ErrNoRows
	}
	if err != nil {
		return fmt.Errorf("insert mood change: %w", err)
	}
	return nil
}

// MoodLine собирает строку контекста: метка и причина последнего изменения, без чисел.
func (s *Store) MoodLine(ctx context.Context, characterID string) (character.MoodLine, error) {
	state, err := s.MoodState(ctx, characterID)
	if err != nil {
		return character.MoodLine{}, err
	}
	line := character.MoodLine{Label: mood.Label(state.Axes)}
	// затухание пишет свою запись, но причиной для модели остаётся то, что сдвинуло настроение
	reason, err := s.q.LastMoodReason(ctx, characterID)
	if err == nil {
		line.Reason = reason
		return line, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return character.MoodLine{}, fmt.Errorf("last mood reason: %w", err)
	}
	journal, err := s.MoodJournal(ctx, characterID, 1)
	if err != nil {
		return character.MoodLine{}, err
	}
	if len(journal) > 0 {
		line.Reason = journal[0].Reason
	}
	return line, nil
}
