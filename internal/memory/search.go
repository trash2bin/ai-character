// Поиск по индексу: скоуп из сессии, виды из аргументов, близость от порога.
package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// SearchStore ищет по индексу; фильтр по пользователю и модели обязателен.
type SearchStore interface {
	SearchIndex(ctx context.Context, query SearchQuery) ([]Hit, error)
}

// Searcher переводит запрос в вектор и отдаёт найденное.
type Searcher struct {
	Store         SearchStore
	Embedder      Embedder
	DefaultLimit  int
	MinSimilarity float64
}

var ErrSearchDisabled = errors.New("semantic search is off: the embedding model is not configured")

// Search ищет записи указанных видов: пустой список видов значит все доступные.
func (s *Searcher) Search(ctx context.Context, userID string, kinds []Kind, query string, limit int) ([]Hit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	if s.Embedder == nil || s.Embedder.ModelName() == "" {
		return nil, ErrSearchDisabled
	}
	if limit <= 0 || limit > 20 {
		limit = s.DefaultLimit
	}
	vectors, err := s.Embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, fmt.Errorf("embed the query: %w", err)
	}
	if len(vectors) != 1 {
		return nil, errors.New("the embedder returned no vector for the query")
	}
	return s.Store.SearchIndex(ctx, SearchQuery{
		UserID:        userID,
		Vector:        vectors[0],
		Model:         s.Embedder.ModelName(),
		Kinds:         kinds,
		Limit:         limit,
		MinSimilarity: s.MinSimilarity,
	})
}
