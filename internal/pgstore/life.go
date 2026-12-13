// Запись канона жизни: арки и события грузятся upsert по slug.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/trash2bin/ai-character/internal/city"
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

func (s *Store) ActiveLifeEvents(ctx context.Context) ([]life.Event, error) {
	rows, err := s.q.ListActiveLifeEvents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active life events: %w", err)
	}
	events := make([]life.Event, 0, len(rows))
	for _, row := range rows {
		event, err := toEvent(row)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func (s *Store) LastLifeSlot(ctx context.Context, conversationID string) (life.Decision, bool, error) {
	row, err := s.q.LastLifeSlot(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return life.Decision{}, false, nil
	}
	if err != nil {
		return life.Decision{}, false, fmt.Errorf("last life slot: %w", err)
	}
	return life.Decision{
		SlotAt:  row.SlotAt.Time,
		Outcome: life.Outcome(row.Outcome),
		EventID: row.EventID.String,
		Reason:  row.Reason,
	}, true, nil
}

// журнал главнее расчёта: повторный догон получает сохранённое решение слота, а не новое
func (s *Store) RecordLifeSlot(ctx context.Context, conversationID string, decision life.Decision) (life.Decision, bool, error) {
	considered, err := json.Marshal(decision.Considered)
	if err != nil {
		return life.Decision{}, false, fmt.Errorf("encode considered events: %w", err)
	}
	if considered == nil {
		considered = []byte("[]")
	}
	row, err := s.q.InsertLifeSlot(ctx, sqlcdb.InsertLifeSlotParams{
		ConversationID: conversationID,
		SlotAt:         pgtype.Timestamptz{Time: decision.SlotAt, Valid: true},
		Seed:           decision.Seed,
		Considered:     considered,
		Outcome:        string(decision.Outcome),
		EventID:        text(decision.EventID),
		Reason:         decision.Reason,
	})
	if err != nil {
		return life.Decision{}, false, fmt.Errorf("record life slot %s: %w", decision.SlotAt, err)
	}
	stored := life.Decision{
		SlotAt:     decision.SlotAt,
		Seed:       decision.Seed,
		Considered: decision.Considered,
		Outcome:    life.Outcome(row.Outcome),
		EventID:    row.EventID.String,
		Reason:     row.Reason,
	}
	return stored, row.Inserted, nil
}

func (s *Store) RecordLifeOccurrence(ctx context.Context, conversationID string, occurrence life.Occurrence) error {
	_, err := s.q.InsertLifeOccurrence(ctx, sqlcdb.InsertLifeOccurrenceParams{
		EventID:        occurrence.EventID,
		ConversationID: conversationID,
		SlotAt:         pgtype.Timestamptz{Time: occurrence.SlotAt, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("record life occurrence %s: %w", occurrence.EventID, err)
	}
	return nil
}

func (s *Store) LastLifeOccurrences(ctx context.Context, conversationID string) (map[string]time.Time, error) {
	rows, err := s.q.LastLifeOccurrences(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("last life occurrences: %w", err)
	}
	seen := make(map[string]time.Time, len(rows))
	for _, row := range rows {
		seen[row.EventID] = row.SlotAt.Time
	}
	return seen, nil
}

func toEvent(row sqlcdb.ListActiveLifeEventsRow) (life.Event, error) {
	var friends []string
	if len(row.FriendSlugs) > 0 {
		if err := json.Unmarshal(row.FriendSlugs, &friends); err != nil {
			return life.Event{}, fmt.Errorf("decode friends of %s: %w", row.ID, err)
		}
	}
	var impact life.Impact
	if len(row.MoodImpact) > 0 {
		if err := json.Unmarshal(row.MoodImpact, &impact); err != nil {
			return life.Event{}, fmt.Errorf("decode impact of %s: %w", row.ID, err)
		}
	}
	return life.Event{
		ID:            row.ID,
		ArcID:         row.ArcID.String,
		Kind:          life.Kind(row.Kind),
		Text:          row.Text,
		PlaceSlug:     row.PlaceSlug.String,
		NewsTopic:     row.NewsTopic.String,
		Friends:       friends,
		Impact:        impact,
		TellUser:      row.TellUser,
		ChancePerHour: row.ChancePerHour,
		MinGapHours:   int(row.MinGapHours),
		Active:        row.Active,
	}, nil
}

func (s *Store) ListLifeArcs(ctx context.Context) ([]life.Arc, error) {
	rows, err := s.q.ListLifeArcs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list life arcs: %w", err)
	}
	arcs := make([]life.Arc, 0, len(rows))
	for _, row := range rows {
		arcs = append(arcs, life.Arc{ID: row.ID, Title: row.Title, Summary: row.Summary, Active: row.Active})
	}
	return arcs, nil
}

func (s *Store) ListLifeEvents(ctx context.Context) ([]life.Event, error) {
	rows, err := s.q.ListLifeEvents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list life events: %w", err)
	}
	events := make([]life.Event, 0, len(rows))
	for _, row := range rows {
		event, err := toEvent(sqlcdb.ListActiveLifeEventsRow(row))
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func (s *Store) SaveLifeArc(ctx context.Context, arc life.Arc) error {
	if err := s.q.UpsertLifeArc(ctx, sqlcdb.UpsertLifeArcParams{
		ID:      arc.ID,
		Title:   arc.Title,
		Summary: arc.Summary,
		Active:  arc.Active,
	}); err != nil {
		return fmt.Errorf("save life arc %s: %w", arc.ID, err)
	}
	// выключенная арка уносит свои события из лора
	s.loreChanged()
	return nil
}

func (s *Store) SaveLifeEvent(ctx context.Context, event life.Event) error {
	friends, err := json.Marshal(event.Friends)
	if err != nil {
		return fmt.Errorf("encode friends of %s: %w", event.ID, err)
	}
	if event.Friends == nil {
		friends = []byte("[]")
	}
	impact, err := json.Marshal(event.Impact)
	if err != nil {
		return fmt.Errorf("encode impact of %s: %w", event.ID, err)
	}
	if err := s.q.UpsertLifeEvent(ctx, sqlcdb.UpsertLifeEventParams{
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
	// правка текста и переключение активности меняют набор лора
	s.loreChanged()
	return nil
}

// MarkPublished закрывает событие, ушедшее строкой остатка, без отдельного сообщения.
func (s *Store) MarkPublished(ctx context.Context, conversationID string, occurrence life.Occurrence) error {
	if err := s.q.MarkLifeOccurrencePublished(ctx, sqlcdb.MarkLifeOccurrencePublishedParams{
		EventID:        occurrence.EventID,
		ConversationID: conversationID,
		SlotAt:         pgtype.Timestamptz{Time: occurrence.SlotAt, Valid: true},
	}); err != nil {
		return fmt.Errorf("mark occurrence published: %w", err)
	}
	return nil
}

// PendingLifeOccurrences отдаёт наступившие, но не опубликованные события в порядке слотов.
func (s *Store) PendingLifeOccurrences(ctx context.Context, conversationID string, limit int) ([]life.Occurrence, error) {
	rows, err := s.q.ListPendingLifeOccurrences(ctx, sqlcdb.ListPendingLifeOccurrencesParams{
		ConversationID: conversationID, Limit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list pending life occurrences: %w", err)
	}
	occurrences := make([]life.Occurrence, 0, len(rows))
	for _, row := range rows {
		var friends []string
		if len(row.FriendSlugs) > 0 {
			if err := json.Unmarshal(row.FriendSlugs, &friends); err != nil {
				return nil, fmt.Errorf("decode friends of %s: %w", row.EventID, err)
			}
		}
		var impact life.Impact
		if len(row.MoodImpact) > 0 {
			if err := json.Unmarshal(row.MoodImpact, &impact); err != nil {
				return nil, fmt.Errorf("decode impact of %s: %w", row.EventID, err)
			}
		}
		occurrences = append(occurrences, life.Occurrence{
			EventID:   row.EventID,
			SlotAt:    row.SlotAt.Time,
			Text:      row.Text,
			PlaceSlug: row.PlaceSlug.String,
			NewsTopic: row.NewsTopic.String,
			Friends:   friends,
			Impact:    impact,
			TellUser:  row.TellUser,
		})
	}
	return occurrences, nil
}

// ClaimLifeGeneration занимает слот: строка создаётся первой, поэтому конкурентный ход прогон не повторит.
func (s *Store) ClaimLifeGeneration(ctx context.Context, conversationID string, slot time.Time) (bool, error) {
	claimed, err := s.q.ClaimLifeGeneration(ctx, sqlcdb.ClaimLifeGenerationParams{
		ConversationID: conversationID,
		SlotAt:         pgtype.Timestamptz{Time: slot, Valid: true},
	})
	if err != nil {
		return false, fmt.Errorf("claim life generation %s: %w", slot, err)
	}
	return claimed > 0, nil
}

// CloseLifeGeneration пишет заметку и исход попытки одной транзакцией: заметка без строки журнала
// или строка без заметки не остаются даже при падении процесса.
func (s *Store) CloseLifeGeneration(ctx context.Context, conversationID string, slot time.Time, outcome life.GenerationOutcome, reason, noteText, noteRef string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin life generation close: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	seq, err := insertNote(ctx, q, conversationID, detailNoteKind, noteText, noteRef)
	if err != nil {
		return 0, err
	}
	closed, err := q.FinishLifeGeneration(ctx, sqlcdb.FinishLifeGenerationParams{
		ConversationID: conversationID,
		SlotAt:         pgtype.Timestamptz{Time: slot, Valid: true},
		Outcome:        string(outcome),
		Reason:         reason,
		NoteSeq:        pgtype.Int8{Int64: seq, Valid: seq > 0},
	})
	if err != nil {
		return 0, fmt.Errorf("finish life generation %s: %w", slot, err)
	}
	if closed == 0 {
		return 0, fmt.Errorf("life generation %s was not claimed", slot)
	}
	if seq > 0 {
		if err := q.TouchConversation(ctx, sqlcdb.TouchConversationParams{ID: conversationID, UpdatedAtMs: time.Now().UnixMilli()}); err != nil {
			return 0, fmt.Errorf("touch conversation: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit life generation close: %w", err)
	}
	return seq, nil
}

// заметка о подробности: вид отличается от канонной заметки события.
const detailNoteKind = "detail"

// insertNote выдаёт номер из общего счётчика; пустой текст оставляет попытку без заметки.
func insertNote(ctx context.Context, q *sqlcdb.Queries, conversationID, kind, text, sourceRef string) (int64, error) {
	if strings.TrimSpace(text) == "" {
		return 0, nil
	}
	seq, err := nextSeq(ctx, q, conversationID)
	if err != nil {
		return 0, err
	}
	_, err = q.InsertNote(ctx, sqlcdb.InsertNoteParams{
		ConversationID: conversationID,
		Seq:            seq,
		Kind:           kind,
		Text:           text,
		SourceRef:      pgtype.Text{String: sourceRef, Valid: sourceRef != ""},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// тот же источник уже записан: номер берётся у существующей заметки
		existing, err := q.NoteSeqBySource(ctx, sqlcdb.NoteSeqBySourceParams{
			ConversationID: conversationID, SourceRef: pgtype.Text{String: sourceRef, Valid: true},
		})
		if err != nil {
			return 0, fmt.Errorf("note seq by source: %w", err)
		}
		return existing, nil
	}
	if err != nil {
		return 0, fmt.Errorf("insert note: %w", err)
	}
	return seq, nil
}

// друзья наступившего события: битый список это сбой данных, а не повод выбросить друга молча.
func friendsOf(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var friends []string
	if err := json.Unmarshal(raw, &friends); err != nil {
		return nil, fmt.Errorf("decode friends: %w", err)
	}
	return friends, nil
}

// LifeCanon собирает то, на что модели разрешено ссылаться при генерации подробности.
func (s *Store) LifeCanon(ctx context.Context, characterID, conversationID string) (life.Canon, error) {
	profile, err := s.Character(ctx, characterID)
	if err != nil {
		return life.Canon{}, err
	}
	places, err := s.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		return life.Canon{}, err
	}
	friends, err := s.Friends(ctx, characterID)
	if err != nil {
		return life.Canon{}, err
	}
	rows, err := s.q.ListRecentLifeOccurrences(ctx, sqlcdb.ListRecentLifeOccurrencesParams{
		ConversationID: conversationID, Limit: life.CanonEvents,
	})
	if err != nil {
		return life.Canon{}, fmt.Errorf("list recent life occurrences: %w", err)
	}
	canon := life.Canon{
		Character: strings.TrimSpace(profile.Name + ", " + profile.Job),
		Places:    make([]life.Place, 0, len(places)),
		Friends:   make([]life.Friend, 0, len(friends)),
		Events:    make([]life.Occurrence, 0, len(rows)),
	}
	for _, place := range places {
		canon.Places = append(canon.Places, life.Place{Slug: place.ID, Name: place.Name})
	}
	for _, friend := range friends {
		if friend.Archived {
			continue
		}
		canon.Friends = append(canon.Friends, life.Friend{Slug: friend.Slug, Name: friend.Name})
	}
	// прошлые события идут от старых к новым: так модель видит порядок, а не список
	for index := len(rows) - 1; index >= 0; index-- {
		row := rows[index]
		friends, err := friendsOf(row.FriendSlugs)
		if err != nil {
			return life.Canon{}, fmt.Errorf("occurrence %s: %w", row.EventID, err)
		}
		canon.Events = append(canon.Events, life.Occurrence{
			EventID:   row.EventID,
			SlotAt:    row.SlotAt.Time,
			Text:      row.Text,
			PlaceSlug: row.PlaceSlug.String,
			Friends:   friends,
		})
	}
	return canon, nil
}
