// Запись канона жизни: арки и события грузятся upsert по slug.
package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/life"
)

func (s *Store) SaveLife(ctx context.Context, snapshot life.Snapshot) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin life seed: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	for _, arc := range snapshot.Arcs {
		if err := q.UpsertLifeArc(ctx, sqlcdb.UpsertLifeArcParams{
			ID:      arc.ID,
			Title:   arc.Title,
			Summary: arc.Summary,
			Active:  arc.Active,
		}); err != nil {
			return fmt.Errorf("save life arc %s: %w", arc.ID, err)
		}
	}
	for _, event := range snapshot.Events {
		friends, err := json.Marshal(event.Friends)
		if err != nil {
			return fmt.Errorf("encode friends of %s: %w", event.ID, err)
		}
		impact, err := json.Marshal(event.Impact)
		if err != nil {
			return fmt.Errorf("encode impact of %s: %w", event.ID, err)
		}
		if err := q.UpsertLifeEvent(ctx, sqlcdb.UpsertLifeEventParams{
			ID:            event.ID,
			ArcID:         text(event.ArcID),
			Kind:          string(event.Kind),
			Text:          event.Text,
			PlaceSlug:     text(event.PlaceSlug),
			NewsTopic:     text(event.NewsTopic),
			FriendSlugs:   friends,
			MoodImpact:    impact,
			TellUser:      event.TellUser,
			ChancePerHour: event.ChancePerHour,
			MinGapHours:   int32(event.MinGapHours),
			Active:        event.Active,
		}); err != nil {
			return fmt.Errorf("save life event %s: %w", event.ID, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit life seed: %w", err)
	}
	return nil
}

// пустая строка значит «связи нет»: внешний ключ не принимает пустую строку как null
func text(value string) pgtype.Text {
	return pgtype.Text{String: value, Valid: value != ""}
}
