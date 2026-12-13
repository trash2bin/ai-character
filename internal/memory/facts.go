// Запись факта: проверка источника, субъекта и вытеснения до вставки.
package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// FactStore хранит факты и знает, существует ли друг и реплика-источник.
type FactStore interface {
	MessageSource(ctx context.Context, conversationID string, seq int64) (role, userID string, found bool, err error)
	LastUserMessage(ctx context.Context, conversationID string) (seq int64, found bool, err error)
	FriendExists(ctx context.Context, characterID, slug string) (bool, error)
	ActiveFact(ctx context.Context, userID string, subject SubjectKind, subjectRef, property string) (Fact, bool, error)
	FactByID(ctx context.Context, userID string, id int64) (Fact, bool, error)
	WriteFact(ctx context.Context, fact Fact, replaces int64) (int64, error)
}

// бюджет индексации факта: эмбеддинг идёт внутри тула, чей таймаут пять секунд.
const factIndexBudget = 2 * time.Second

// FactIndexer пишет факт в индекс, чтобы его нашли поиском.
type FactIndexer interface {
	IndexFact(ctx context.Context, userID string, factID int64, text string) error
}

// Writer принимает факт от модели и не даёт записать его без опоры в разговоре.
type Writer struct {
	Store       FactStore
	CharacterID string
	// Index необязателен: без него факт записывается, но поиском не находится
	Index FactIndexer
	Log   *slog.Logger
}

// WriteInput это разобранный вызов тула.
type WriteInput struct {
	Subject    SubjectKind
	SubjectRef string
	Property   string
	Value      string
	Importance int
	// SourceSeq пуст, когда модель не назвала реплику: источником становится последняя реплика человека
	SourceSeq int64
	Replaces  int64
}

// WriteResult это ответ модели: идентификатор факта и вытесненный факт, если он был.
type WriteResult struct {
	ID         int64
	Superseded int64
}

// Write проверяет вызов и пишет факт; ошибки возвращаются модели как результат тула.
func (w *Writer) Write(ctx context.Context, userID, conversationID string, input WriteInput) (WriteResult, error) {
	property := strings.TrimSpace(input.Property)
	value := strings.TrimSpace(input.Value)
	if property == "" || value == "" {
		return WriteResult{}, fmt.Errorf("property and value are required")
	}
	if input.Importance < 1 || input.Importance > 5 {
		return WriteResult{}, fmt.Errorf("importance must be within 1..5")
	}
	subject, subjectRef, err := SubjectOf(input.Subject, input.SubjectRef)
	if err != nil {
		return WriteResult{}, err
	}
	if subject == SubjectFriend {
		exists, err := w.Store.FriendExists(ctx, w.CharacterID, subjectRef)
		if err != nil {
			return WriteResult{}, err
		}
		if !exists {
			return WriteResult{}, fmt.Errorf("%w: %s", ErrUnknownFriend, subjectRef)
		}
	}
	source, err := w.source(ctx, userID, conversationID, input.SourceSeq)
	if err != nil {
		return WriteResult{}, err
	}
	if input.Replaces != 0 {
		replaced, found, err := w.Store.FactByID(ctx, userID, input.Replaces)
		if err != nil {
			return WriteResult{}, err
		}
		if !found || replaced.Status != FactActive {
			return WriteResult{}, fmt.Errorf("%w: %d", ErrUnknownFact, input.Replaces)
		}
		// вытеснять можно только тот же факт: иначе модель снесла бы чужое свойство или лор
		if replaced.Subject != subject || replaced.SubjectRef != subjectRef || replaced.Property != property {
			return WriteResult{}, fmt.Errorf("%w: fact %d is %s/%s/%s, not %s/%s/%s",
				ErrFactConflict, input.Replaces, replaced.Subject, replaced.SubjectRef, replaced.Property,
				subject, subjectRef, property)
		}
	}
	// без replaces_id конфликт отклоняется: модель обязана сначала найти факт поиском
	if input.Replaces == 0 {
		existing, found, err := w.Store.ActiveFact(ctx, userID, subject, subjectRef, property)
		if err != nil {
			return WriteResult{}, err
		}
		if found {
			return WriteResult{}, fmt.Errorf("%w: %q is %q (id %d), pass replaces_id to correct it",
				ErrFactConflict, property, existing.Value, existing.ID)
		}
	}
	fact := Fact{
		UserID: userID, Subject: subject, SubjectRef: subjectRef,
		Property: property, Value: value, Importance: input.Importance, Source: source,
	}
	id, err := w.Store.WriteFact(ctx, fact, input.Replaces)
	if err != nil {
		return WriteResult{}, err
	}
	// сбой индексации не отменяет запись: факт уже в базе и виден человеку.
	// бюджет короче таймаута тула, иначе медленный провайдер гасит вызов после успешной записи
	if w.Index != nil {
		indexCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), factIndexBudget)
		defer cancel()
		if err := w.Index.IndexFact(indexCtx, userID, id, property+": "+value); err != nil && !errors.Is(err, ErrSearchDisabled) {
			w.log().Warn("fact is not indexed", "fact", id, "error", err)
		}
	}
	return WriteResult{ID: id, Superseded: input.Replaces}, nil
}

func (w *Writer) log() *slog.Logger {
	if w.Log == nil {
		return slog.Default()
	}
	return w.Log
}

// источник обязателен: без названной реплики им становится последняя реплика человека.
func (w *Writer) source(ctx context.Context, userID, conversationID string, seq int64) (Source, error) {
	if seq == 0 {
		last, found, err := w.Store.LastUserMessage(ctx, conversationID)
		if err != nil {
			return Source{}, err
		}
		if !found {
			return Source{}, ErrSourceNotFound
		}
		seq = last
	}
	role, owner, found, err := w.Store.MessageSource(ctx, conversationID, seq)
	if err != nil {
		return Source{}, err
	}
	if !found {
		return Source{}, fmt.Errorf("%w: %d", ErrSourceNotFound, seq)
	}
	if owner != userID {
		return Source{}, ErrSourceForeign
	}
	if role != "user" {
		return Source{}, ErrSourceNotUser
	}
	return Source{ConversationID: conversationID, Seq: seq}, nil
}
