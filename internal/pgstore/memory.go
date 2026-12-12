// Хранилище памяти: факты с историей, индекс и поиск по векторам.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/memory"
)

// уникальный индекс активного факта: конфликт приходит сюда, а не проверкой перед вставкой.
const uniqueViolation = "23505"

func (s *Store) MessageSource(ctx context.Context, conversationID string, seq int64) (string, string, bool, error) {
	row, err := s.q.MessageSource(ctx, sqlcdb.MessageSourceParams{ConversationID: conversationID, Seq: seq})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("read message source: %w", err)
	}
	return row.Role, row.UserID, true, nil
}

func (s *Store) LastUserMessage(ctx context.Context, conversationID string) (int64, bool, error) {
	seq, err := s.q.LastUserMessage(ctx, conversationID)
	if err != nil {
		return 0, false, fmt.Errorf("last user message: %w", err)
	}
	return seq, seq > 0, nil
}

func (s *Store) FriendExists(ctx context.Context, characterID, slug string) (bool, error) {
	exists, err := s.q.FriendExists(ctx, sqlcdb.FriendExistsParams{CharacterID: characterID, Slug: slug})
	if err != nil {
		return false, fmt.Errorf("friend %s: %w", slug, err)
	}
	return exists, nil
}

func (s *Store) ActiveFact(ctx context.Context, userID string, subject memory.SubjectKind, subjectRef, property string) (memory.Fact, bool, error) {
	row, err := s.q.ActiveFact(ctx, sqlcdb.ActiveFactParams{
		UserID: userID, SubjectKind: string(subject), SubjectRef: subjectRef, Property: property,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.Fact{}, false, nil
	}
	if err != nil {
		return memory.Fact{}, false, fmt.Errorf("active fact: %w", err)
	}
	return factOf(row), true, nil
}

func (s *Store) FactByID(ctx context.Context, userID string, id int64) (memory.Fact, bool, error) {
	row, err := s.q.FactByID(ctx, sqlcdb.FactByIDParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.Fact{}, false, nil
	}
	if err != nil {
		return memory.Fact{}, false, fmt.Errorf("fact %d: %w", id, err)
	}
	return factOf(row), true, nil
}

// WriteFact пишет факт, вытесняет заменяемый и оставляет историю одной транзакцией.
func (s *Store) WriteFact(ctx context.Context, fact memory.Fact, replaces int64) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin fact: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	// заменяемый факт уходит с уникального индекса до вставки нового, иначе вставка упрётся в него
	if replaces != 0 {
		retired, err := q.RetireFact(ctx, replaces)
		if err != nil {
			return 0, fmt.Errorf("retire fact %d: %w", replaces, err)
		}
		if retired == 0 {
			return 0, memory.ErrUnknownFact
		}
	}
	id, err := q.InsertFact(ctx, sqlcdb.InsertFactParams{
		UserID:             fact.UserID,
		SubjectKind:        string(fact.Subject),
		SubjectRef:         text(fact.SubjectRef),
		Property:           fact.Property,
		Value:              fact.Value,
		Importance:         int16(fact.Importance),
		SourceConversation: fact.Source.ConversationID,
		SourceSeq:          fact.Source.Seq,
	})
	if isUniqueViolation(err) {
		return 0, memory.ErrFactConflict
	}
	if err != nil {
		return 0, fmt.Errorf("insert fact: %w", err)
	}
	fact.ID = id
	fact.Status = memory.FactActive
	if err := insertFactHistory(ctx, q, id, "created", "model", fact); err != nil {
		return 0, err
	}
	if replaces != 0 {
		if err := q.LinkSuperseded(ctx, sqlcdb.LinkSupersededParams{ID: replaces, SupersededBy: pgtype.Int8{Int64: id, Valid: true}}); err != nil {
			return 0, fmt.Errorf("link superseded fact %d: %w", replaces, err)
		}
		replaced, err := q.FactByID(ctx, sqlcdb.FactByIDParams{ID: replaces, UserID: fact.UserID})
		if err != nil {
			return 0, fmt.Errorf("read superseded fact: %w", err)
		}
		if err := insertFactHistory(ctx, q, replaces, "superseded", "model", factOf(replaced)); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit fact: %w", err)
	}
	return id, nil
}

func insertFactHistory(ctx context.Context, q *sqlcdb.Queries, factID int64, action, actor string, fact memory.Fact) error {
	snapshot, err := json.Marshal(fact)
	if err != nil {
		return fmt.Errorf("encode fact snapshot: %w", err)
	}
	if err := q.InsertFactHistory(ctx, sqlcdb.InsertFactHistoryParams{
		FactID: factID, Action: action, Actor: actor, Snapshot: snapshot,
	}); err != nil {
		return fmt.Errorf("insert fact history: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

func factOf(row sqlcdb.MemoryFact) memory.Fact {
	return memory.Fact{
		ID: row.ID, UserID: row.UserID, Subject: memory.SubjectKind(row.SubjectKind),
		SubjectRef: row.SubjectRef.String, Property: row.Property, Value: row.Value,
		Importance: int(row.Importance),
		Source:     memory.Source{ConversationID: row.SourceConversation, Seq: row.SourceSeq},
		Status:     memory.FactStatus(row.Status),
		Superseded: row.SupersededBy.Int64,
		CreatedAt:  row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time,
	}
}

// DeleteFact убирает факт из поиска и контекста, оставляя историю.
func (s *Store) DeleteFact(ctx context.Context, userID string, id int64) error {
	fact, found, err := s.FactByID(ctx, userID, id)
	if err != nil {
		return err
	}
	if !found {
		return memory.ErrUnknownFact
	}
	if fact.Subject != memory.SubjectUser {
		return memory.ErrNotDeletable
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin fact deletion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	affected, err := q.DeleteFact(ctx, sqlcdb.DeleteFactParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("delete fact %d: %w", id, err)
	}
	if affected == 0 {
		return memory.ErrUnknownFact
	}
	fact.Status = memory.FactDeleted
	if err := insertFactHistory(ctx, q, id, "deleted", "human", fact); err != nil {
		return err
	}
	// факт исчезает и из поиска: запись индекса гасится в той же транзакции
	if _, err := q.DeactivateIndexByUser(ctx, sqlcdb.DeactivateIndexByUserParams{
		Kind: string(memory.KindFact), RefID: strconv.FormatInt(id, 10), UserID: text(userID),
	}); err != nil {
		return fmt.Errorf("deactivate fact record: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit fact deletion: %w", err)
	}
	return nil
}

// ListFacts отдаёт активные факты человека: их же видит приёмка.
func (s *Store) ListFacts(ctx context.Context, userID string) ([]memory.Fact, error) {
	rows, err := s.q.ListActiveFacts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list facts: %w", err)
	}
	facts := make([]memory.Fact, 0, len(rows))
	for _, row := range rows {
		facts = append(facts, memory.Fact{
			ID: row.ID, UserID: userID, Subject: memory.SubjectKind(row.SubjectKind),
			SubjectRef: row.SubjectRef.String, Property: row.Property, Value: row.Value,
			Importance: int(row.Importance), Status: memory.FactActive, CreatedAt: row.CreatedAt.Time,
		})
	}
	return facts, nil
}

func (s *Store) CountActiveFacts(ctx context.Context, userID string) (int, error) {
	count, err := s.q.CountActiveFacts(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("count facts: %w", err)
	}
	return int(count), nil
}

// ListFactHistory отдаёт историю факта: что с ним делали и кем.
func (s *Store) ListFactHistory(ctx context.Context, userID string, factID int64) ([]memory.FactEvent, error) {
	rows, err := s.q.ListFactHistory(ctx, sqlcdb.ListFactHistoryParams{UserID: userID, FactID: factID})
	if err != nil {
		return nil, fmt.Errorf("list fact history: %w", err)
	}
	events := make([]memory.FactEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, memory.FactEvent{
			ID: row.ID, Action: row.Action, Actor: row.Actor,
			Snapshot: row.Snapshot, At: row.CreatedAt.Time,
		})
	}
	return events, nil
}

// SearchIndex ищет по векторам: близость считается косинусом, фильтры идут в запрос.
func (s *Store) SearchIndex(ctx context.Context, query memory.SearchQuery) ([]memory.Hit, error) {
	rows, err := s.q.SearchIndex(ctx, sqlcdb.SearchIndexParams{
		Vector:   vectorText(query.Vector),
		Model:    query.Model,
		Kinds:    kindsOf(query.Kinds),
		UserID:   text(query.UserID),
		MinScore: query.MinSimilarity,
		RowLimit: int64(query.Limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search index: %w", err)
	}
	hits := make([]memory.Hit, 0, len(rows))
	for _, row := range rows {
		hits = append(hits, memory.Hit{
			Kind: memory.Kind(row.Kind), RefID: row.RefID, Text: row.Text,
			Score: row.Score, At: row.UpdatedAt.Time,
		})
	}
	return hits, nil
}

func kindsOf(kinds []memory.Kind) []string {
	names := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		names = append(names, string(kind))
	}
	return names
}

// vectorText переводит вектор в текстовый литерал pgvector: другого сериализатора не нужно.
func vectorText(vector []float32) string {
	var text strings.Builder
	text.WriteByte('[')
	for index, value := range vector {
		if index > 0 {
			text.WriteByte(',')
		}
		text.WriteString(strconv.FormatFloat(float64(value), 'f', -1, 32))
	}
	text.WriteByte(']')
	return text.String()
}

// UpsertIndexRecord переиндексирует запись и не плодит дубли по источнику.
func (s *Store) UpsertIndexRecord(ctx context.Context, record memory.Record) error {
	if err := s.q.UpsertIndexRecord(ctx, sqlcdb.UpsertIndexRecordParams{
		Kind:      string(record.Kind),
		RefID:     record.RefID,
		UserID:    text(record.UserID),
		Text:      record.Text,
		Embedding: vectorText(record.Embedding),
		Model:     record.Model,
		Dims:      int32(record.Dims),
	}); err != nil {
		return fmt.Errorf("upsert index record %s/%s: %w", record.Kind, record.RefID, err)
	}
	return nil
}

// IndexRecordMatches отвечает, нужно ли переиндексировать источник: тот же текст и модель.
func (s *Store) IndexRecordMatches(ctx context.Context, kind memory.Kind, refID, model, text string) (bool, error) {
	matches, err := s.q.IndexRecordExists(ctx, sqlcdb.IndexRecordExistsParams{
		Kind: string(kind), RefID: refID, Model: model, Text: text,
	})
	if err != nil {
		return false, fmt.Errorf("index record %s/%s: %w", kind, refID, err)
	}
	return matches, nil
}

// DeactivateIndexRecord гасит запись, у которой изменился источник.
func (s *Store) DeactivateIndexRecord(ctx context.Context, kind memory.Kind, refID, model string) error {
	if _, err := s.q.DeactivateIndexRecord(ctx, sqlcdb.DeactivateIndexRecordParams{
		Kind: string(kind), RefID: refID, Model: model,
	}); err != nil {
		return fmt.Errorf("deactivate index record %s/%s: %w", kind, refID, err)
	}
	return nil
}

// EpisodeRefs отдаёт уже проиндексированные куски диалога: по ним видно, что нового.
func (s *Store) EpisodeRefs(ctx context.Context, conversationID, model string) ([]string, error) {
	refs, err := s.q.ListEpisodeRefs(ctx, sqlcdb.ListEpisodeRefsParams{Model: model, Prefix: conversationID})
	if err != nil {
		return nil, fmt.Errorf("list episode refs: %w", err)
	}
	return refs, nil
}

// ListIndexRefs отдаёт источники активных записей вида: по ним видно, что устарело.
func (s *Store) ListIndexRefs(ctx context.Context, kind memory.Kind, model string) ([]string, error) {
	refs, err := s.q.ListIndexRefs(ctx, sqlcdb.ListIndexRefsParams{Kind: string(kind), Model: model})
	if err != nil {
		return nil, fmt.Errorf("list index refs: %w", err)
	}
	return refs, nil
}

func (s *Store) CountIndexRecords(ctx context.Context, model string) (int, error) {
	count, err := s.q.CountIndexRecords(ctx, text(model))
	if err != nil {
		return 0, fmt.Errorf("count index records: %w", err)
	}
	return int(count), nil
}

// LoreDocuments собирает общий лор: профиль, друзей, места города и события жизни.
func (s *Store) LoreDocuments(ctx context.Context, characterID string) ([]memory.Document, error) {
	profile, err := s.Character(ctx, characterID)
	if err != nil {
		return nil, err
	}
	friends, err := s.Friends(ctx, characterID)
	if err != nil {
		return nil, err
	}
	places, err := s.CityPlaces(ctx)
	if err != nil {
		return nil, err
	}
	events, err := s.ActiveLifeEvents(ctx)
	if err != nil {
		return nil, err
	}
	documents := make([]memory.Document, 0, 1+len(friends)+len(places)+len(events))
	documents = append(documents, memory.Document{RefID: "profile", Text: profileText(profile)})
	for _, friend := range friends {
		if friend.Archived {
			continue
		}
		documents = append(documents, memory.Document{RefID: "friend:" + friend.Slug, Text: friendText(friend)})
	}
	for _, place := range places {
		documents = append(documents, memory.Document{RefID: "place:" + place.ID, Text: place.Name})
	}
	for _, event := range events {
		documents = append(documents, memory.Document{RefID: "event:" + event.ID, Text: event.Text})
	}
	return documents, nil
}

func profileText(profile character.Profile) string {
	parts := []string{profile.Name, profile.Job, profile.Origin}
	if profile.Biography != "" {
		parts = append(parts, profile.Biography)
	}
	parts = append(parts, profile.Habits...)
	parts = append(parts, profile.Interests...)
	parts = append(parts, profile.SpeechQuirks...)
	return strings.Join(parts, ". ")
}

func friendText(friend character.Friend) string {
	parts := []string{friend.Name}
	if friend.Role != "" {
		parts = append(parts, friend.Role)
	}
	if friend.Relation != "" {
		parts = append(parts, friend.Relation)
	}
	return strings.Join(parts, ", ")
}

// ConversationMessages отдаёт диалог для индексации: владельца и реплики в порядке номеров.
func (s *Store) ConversationMessages(ctx context.Context, conversationID string) (string, []memory.Message, error) {
	rows, err := s.q.ConversationMessages(ctx, conversationID)
	if err != nil {
		return "", nil, fmt.Errorf("conversation messages: %w", err)
	}
	messages := make([]memory.Message, 0, len(rows))
	userID := ""
	for _, row := range rows {
		userID = row.UserID
		var parts []core.Part
		if err := json.Unmarshal(row.Parts, &parts); err != nil {
			return "", nil, fmt.Errorf("decode parts of %d: %w", row.Seq, err)
		}
		text := make([]string, 0, len(parts))
		for _, part := range parts {
			if part.Kind == "text" && part.Text != "" {
				text = append(text, part.Text)
			}
		}
		messages = append(messages, memory.Message{Seq: row.Seq, Role: row.Role, Text: strings.Join(text, " ")})
	}
	return userID, messages, nil
}
