// Хранилище новостей: источники, состояние сбора, записи и след в диалоге.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/news"
)

func (s *Store) NewsSources(ctx context.Context, onlyActive bool) ([]news.Source, error) {
	sources := make([]news.Source, 0, 8)
	if onlyActive {
		rows, err := s.q.ListActiveNewsSources(ctx)
		if err != nil {
			return nil, fmt.Errorf("list active news sources: %w", err)
		}
		for _, row := range rows {
			sources = append(sources, news.Source{
				ID: row.ID, Name: row.Name, Level: news.Level(row.Level), Kind: news.Kind(row.Kind),
				Language: row.Language, URL: row.Url, Active: row.Active,
			})
		}
		return sources, nil
	}
	rows, err := s.q.ListNewsSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("list news sources: %w", err)
	}
	for _, row := range rows {
		sources = append(sources, news.Source{
			ID: row.ID, Name: row.Name, Level: news.Level(row.Level), Kind: news.Kind(row.Kind),
			Language: row.Language, URL: row.Url, Active: row.Active,
		})
	}
	return sources, nil
}

func (s *Store) SaveNewsSource(ctx context.Context, source news.Source) error {
	if err := s.q.UpsertNewsSource(ctx, sqlcdb.UpsertNewsSourceParams{
		ID:       source.ID,
		Name:     source.Name,
		Level:    string(source.Level),
		Kind:     string(source.Kind),
		Language: source.Language,
		Url:      source.URL,
		Active:   source.Active,
	}); err != nil {
		return fmt.Errorf("save news source %s: %w", source.ID, err)
	}
	return nil
}

func (s *Store) SaveCityPlace(ctx context.Context, place news.Place) error {
	if err := s.q.UpsertCityPlace(ctx, sqlcdb.UpsertCityPlaceParams{
		ID:       place.ID,
		Name:     place.Name,
		Kind:     place.Kind,
		District: place.District,
	}); err != nil {
		return fmt.Errorf("save city place %s: %w", place.ID, err)
	}
	return nil
}

func (s *Store) CityPlaces(ctx context.Context) ([]news.Place, error) {
	rows, err := s.q.ListCityPlaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("list city places: %w", err)
	}
	places := make([]news.Place, 0, len(rows))
	for _, row := range rows {
		places = append(places, news.Place{ID: row.ID, Name: row.Name, Kind: row.Kind, District: row.District})
	}
	return places, nil
}

func (s *Store) NewsSourceState(ctx context.Context, sourceID string) (news.State, error) {
	row, err := s.q.LoadNewsSourceState(ctx, sourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return news.State{SourceID: sourceID}, nil
	}
	if err != nil {
		return news.State{}, fmt.Errorf("load news state %s: %w", sourceID, err)
	}
	return news.State{
		SourceID:      row.SourceID,
		LastSuccessAt: timeOf(row.LastSuccessAt),
		LastAttemptAt: timeOf(row.LastAttemptAt),
		ETag:          row.Etag,
		LastModified:  row.LastModified,
		LastError:     row.LastError,
	}, nil
}

func (s *Store) SaveNewsSourceState(ctx context.Context, state news.State) error {
	if err := s.q.SaveNewsSourceState(ctx, sqlcdb.SaveNewsSourceStateParams{
		SourceID:      state.SourceID,
		LastSuccessAt: stamp(state.LastSuccessAt),
		LastAttemptAt: stamp(state.LastAttemptAt),
		Etag:          state.ETag,
		LastModified:  state.LastModified,
		LastError:     state.LastError,
	}); err != nil {
		return fmt.Errorf("save news state %s: %w", state.SourceID, err)
	}
	return nil
}

func (s *Store) LatestNewsAttempt(ctx context.Context) (time.Time, error) {
	at, err := s.q.LatestNewsAttempt(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("latest news attempt: %w", err)
	}
	return timeOf(at), nil
}

// ConversationOwner отдаёт владельца диалога: по нему проверяется доступ к новостям разговора.
func (s *Store) ConversationOwner(ctx context.Context, conversationID string) (string, error) {
	userID, err := s.q.ConversationOwner(ctx, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("conversation owner: %w", err)
	}
	return userID, nil
}

func (s *Store) LatestNewsSuccess(ctx context.Context) (time.Time, error) {
	at, err := s.q.LatestNewsSuccess(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("latest news success: %w", err)
	}
	return timeOf(at), nil
}

// SaveNews возвращает число действительно новых записей: повторный сбор не создаёт копий.
// Один источник пишется одной транзакцией: половина ленты не должна осесть в базе при сбое.
func (s *Store) SaveNews(ctx context.Context, items []news.Item) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin news insert: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	saved := 0
	for _, item := range items {
		inserted, err := q.InsertNewsItem(ctx, sqlcdb.InsertNewsItemParams{
			SourceID:     item.SourceID,
			Title:        item.Title,
			Summary:      item.Summary,
			Url:          item.URL,
			CanonicalUrl: item.CanonicalURL,
			Language:     item.Language,
			Level:        string(item.Level),
			PublishedAt:  stamp(item.PublishedAt),
			Places:       emptyIfNil(item.Places),
			Topics:       emptyIfNil(item.Topics),
		})
		if err != nil {
			return 0, fmt.Errorf("save news %s: %w", item.CanonicalURL, err)
		}
		saved += int(inserted)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit news insert: %w", err)
	}
	return saved, nil
}

func (s *Store) RecentNews(ctx context.Context, since time.Time, limit int, level news.Level) ([]news.Item, error) {
	rows, err := s.q.ListRecentNews(ctx, sqlcdb.ListRecentNewsParams{
		PublishedAt: stamp(since),
		Limit:       int32(limit),
		Column3:     string(level),
	})
	if err != nil {
		return nil, fmt.Errorf("list recent news: %w", err)
	}
	items := make([]news.Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, news.Item{
			ID:           row.ID,
			SourceID:     row.SourceID,
			SourceName:   row.SourceName,
			Title:        row.Title,
			Summary:      row.Summary,
			URL:          row.Url,
			CanonicalURL: row.CanonicalUrl,
			Language:     row.Language,
			Level:        news.Level(row.Level),
			PublishedAt:  timeOf(row.PublishedAt),
			Places:       row.Places,
			Topics:       row.Topics,
		})
	}
	return items, nil
}

// SaveConversationNews запоминает новости контекста вместе с причиной отбора.
func (s *Store) SaveConversationNews(ctx context.Context, conversationID string, selected []news.Selected) error {
	for _, item := range selected {
		if err := s.q.SaveConversationNews(ctx, sqlcdb.SaveConversationNewsParams{
			ConversationID: conversationID,
			NewsID:         item.ID,
			Reason:         item.Why,
		}); err != nil {
			return fmt.Errorf("save conversation news: %w", err)
		}
	}
	return nil
}

// ConversationNews отдаёт новости, которые были в контексте диалога, с источником и ссылкой.
func (s *Store) ConversationNews(ctx context.Context, conversationID string) ([]news.Used, error) {
	rows, err := s.q.ListConversationNews(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list conversation news: %w", err)
	}
	used := make([]news.Used, 0, len(rows))
	for _, row := range rows {
		used = append(used, news.Used{
			ID:          row.ID,
			Title:       row.Title,
			Summary:     row.Summary,
			URL:         row.CanonicalUrl,
			SourceID:    row.SourceID,
			SourceName:  row.SourceName,
			Level:       news.Level(row.Level),
			PublishedAt: timeOf(row.PublishedAt),
			SelectedAt:  timeOf(row.SelectedAt),
			Why:         row.Reason,
		})
	}
	return used, nil
}

func stamp(at time.Time) pgtype.Timestamptz {
	if at.IsZero() {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: at, Valid: true}
}

func timeOf(stamp pgtype.Timestamptz) time.Time {
	if !stamp.Valid {
		return time.Time{}
	}
	return stamp.Time
}

func emptyIfNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// Vocabulary собирает слова, по которым новость узнаётся как близкая персонажу.
func (s *Store) Vocabulary(ctx context.Context) (news.Vocabulary, error) {
	places, err := s.CityPlaces(ctx)
	if err != nil {
		return news.Vocabulary{}, err
	}
	topics, err := s.Topics(ctx, s.characterID)
	if err != nil {
		return news.Vocabulary{}, err
	}
	vocabulary := news.Vocabulary{
		Places: make(map[string][]string, len(places)),
		Topics: make(map[string][]string, len(topics)),
	}
	for _, place := range places {
		// название места без служебных слов: «дом» и «большой» узнаются в любой новости
		vocabulary.Places[place.ID] = news.PlaceWords(place.Name)
	}
	for _, topic := range topics {
		vocabulary.Topics[topic.Slug] = append([]string{topic.Label}, topic.Synonyms...)
	}
	return vocabulary, nil
}

// CityName отдаёт город персонажа из справочника: он идёт в контекст отдельным блоком.
func (s *Store) CityName(ctx context.Context) (string, error) {
	name, err := s.q.CityName(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("city name: %w", err)
	}
	return name, nil
}
