// Правка и удаление фактов человеком: хранилище держит историю, сервис держит индекс.
package memory

import (
	"context"
	"errors"
	"log/slog"
)

// FactAdmin это то, что транспорт просит у памяти о человеке.
type FactAdmin interface {
	ListFacts(ctx context.Context, userID string) ([]Fact, error)
	CountActiveFacts(ctx context.Context, userID string) (int, error)
	ListFactHistory(ctx context.Context, userID string, factID int64) ([]FactEvent, error)
	FixFact(ctx context.Context, userID string, factID int64, value string, importance int) (Fact, error)
	DeleteFact(ctx context.Context, userID string, factID int64) error
}

// Service отдаёт факты человеку и не даёт индексу разойтись с базой.
type Service struct {
	Store FactAdmin
	// Index необязателен: без него правка меняет базу, но не поиск
	Index FactIndexer
	Log   *slog.Logger
}

func (s *Service) ListFacts(ctx context.Context, userID string) ([]Fact, error) {
	return s.Store.ListFacts(ctx, userID)
}

func (s *Service) CountActiveFacts(ctx context.Context, userID string) (int, error) {
	return s.Store.CountActiveFacts(ctx, userID)
}

func (s *Service) ListFactHistory(ctx context.Context, userID string, factID int64) ([]FactEvent, error) {
	return s.Store.ListFactHistory(ctx, userID, factID)
}

func (s *Service) DeleteFact(ctx context.Context, userID string, factID int64) error {
	return s.Store.DeleteFact(ctx, userID, factID)
}

// FixFact пишет новую версию и индексирует её: старая запись гаснет в транзакции хранилища.
func (s *Service) FixFact(ctx context.Context, userID string, factID int64, value string, importance int) (Fact, error) {
	fact, err := s.Store.FixFact(ctx, userID, factID, value, importance)
	if err != nil {
		return Fact{}, err
	}
	if s.Index == nil {
		return fact, nil
	}
	// сбой индексации не отменяет правку: факт уже в базе
	if err := s.Index.IndexFact(ctx, userID, fact.ID, fact.Property+": "+fact.Value); err != nil && !errors.Is(err, ErrSearchDisabled) {
		s.log().Warn("fixed fact is not indexed", "fact", fact.ID, "error", err)
	}
	return fact, nil
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}
