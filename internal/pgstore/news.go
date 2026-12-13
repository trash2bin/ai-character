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

	"github.com/trash2bin/ai-character/internal/city"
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
				ID: row.ID, Name: row.Name, Level: news.Level(row.Level),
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
			ID: row.ID, Name: row.Name, Level: news.Level(row.Level),
			Language: row.Language, URL: row.Url, Active: row.Active,
		})
	}
	return sources, nil
}

// пишет источник: локальный получает город, всероссийский остаётся без него.
func (s *Store) SaveNewsSource(ctx context.Context, source news.Source, citySlug string) error {
	var cityID pgtype.Text
	if source.Level == news.LevelCity && citySlug != "" {
		cityID = pgtype.Text{String: citySlug, Valid: true}
	}
	if err := s.q.UpsertNewsSource(ctx, sqlcdb.UpsertNewsSourceParams{
		ID:       source.ID,
		Name:     source.Name,
		Level:    string(source.Level),
		Language: source.Language,
		Url:      source.URL,
		Active:   source.Active,
		CityID:   cityID,
	}); err != nil {
		return fmt.Errorf("save news source %s: %w", source.ID, err)
	}
	return nil
}

func (s *Store) SaveCityPlace(ctx context.Context, place city.Place, cityID string) error {
	if err := s.q.UpsertCityPlace(ctx, sqlcdb.UpsertCityPlaceParams{
		ID:           place.ID,
		CityID:       cityID,
		Name:         place.Name,
		Kind:         place.Kind,
		District:     place.District,
		DistrictSlug: place.DistrictSlug,
	}); err != nil {
		return fmt.Errorf("save city place %s: %w", place.ID, err)
	}
	return nil
}

// отдаёт места города без архивных: по ним собирается блок города.
func (s *Store) CityPlaces(ctx context.Context, filter city.PlaceFilter) ([]city.Place, error) {
	rows, err := s.q.ListCityPlaces(ctx, sqlcdb.ListCityPlacesParams{
		Kind:     optionalText(filter.Kind),
		District: optionalText(filter.District),
	})
	if err != nil {
		return nil, fmt.Errorf("list city places: %w", err)
	}
	places := make([]city.Place, 0, len(rows))
	for _, row := range rows {
		places = append(places, city.Place{
			ID: row.ID, Name: row.Name, Kind: row.Kind,
			District: row.District, DistrictSlug: row.DistrictSlug,
		})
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

// отдаёт владельца диалога: по нему проверяется доступ к новостям разговора.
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

// возвращает число действительно новых записей: повторный сбор не создаёт копий.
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
		})
	}
	return items, nil
}

// отдаёт сохранённую новость по номеру: инструмент чтения не ходит в сеть.
func (s *Store) NewsItem(ctx context.Context, id int64) (news.Item, error) {
	row, err := s.q.GetNewsItem(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return news.Item{}, news.ErrNotFound
	}
	if err != nil {
		return news.Item{}, fmt.Errorf("news item %d: %w", id, err)
	}
	return news.Item{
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
	}, nil
}

// запоминает прочитанные новости вместе с причиной.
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

// отдаёт новости, которые были в контексте диалога, с источником и ссылкой.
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

// берёт блокировку сбора: в отличие от мьютекса, её видит другой процесс.
func (s *Store) TryLockNewsRefresh(ctx context.Context) (func(), bool, error) {
	return s.tryLock(ctx, newsRefreshLock)
}

// отдаёт город персонажа: без сида профиль пуст, и блок города не собирается.
func (s *Store) CityProfile(ctx context.Context) (city.Profile, error) {
	row, err := s.q.GetCity(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return city.Profile{}, nil
		}
		return city.Profile{}, fmt.Errorf("city profile: %w", err)
	}
	return city.Profile{
		Slug: row.Slug, Name: row.Name, Country: row.Country,
		Timezone: row.Timezone, Language: row.Language,
	}, nil
}

// пишет профиль города: сид обновляет его upsert'ом по slug.
func (s *Store) SaveCity(ctx context.Context, profile city.Profile) error {
	if err := saveCityProfile(ctx, s.q, profile); err != nil {
		return fmt.Errorf("save city %s: %w", profile.Slug, err)
	}
	return nil
}

// убирает место из выбора, оставляя ссылки из истории живыми.
func (s *Store) ArchiveCityPlace(ctx context.Context, id string) error {
	affected, err := s.q.ArchiveCityPlace(ctx, id)
	if err != nil {
		return fmt.Errorf("archive city place %s: %w", id, err)
	}
	if affected == 0 {
		return fmt.Errorf("archive city place %s: %w", id, store.ErrNotFound)
	}
	return nil
}

// выключает источник навсегда: история ссылок на него остаётся.
func (s *Store) ArchiveNewsSource(ctx context.Context, id string) error {
	affected, err := s.q.ArchiveNewsSource(ctx, id)
	if err != nil {
		return fmt.Errorf("archive news source %s: %w", id, err)
	}
	if affected == 0 {
		return fmt.Errorf("archive news source %s: %w", id, store.ErrNotFound)
	}
	return nil
}

// пишет город, места и источники одной транзакцией: частичный справочник хуже пустого.
func (s *Store) SaveCityDraft(ctx context.Context, profile city.Profile, places []city.Place, sources []news.Source) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin city draft: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := sqlcdb.New(tx)
	if err := saveCityProfile(ctx, queries, profile); err != nil {
		return err
	}
	for _, place := range places {
		if err := queries.UpsertCityPlace(ctx, sqlcdb.UpsertCityPlaceParams{
			ID:           place.ID,
			CityID:       profile.Slug,
			Name:         place.Name,
			Kind:         place.Kind,
			District:     place.District,
			DistrictSlug: place.DistrictSlug,
		}); err != nil {
			return fmt.Errorf("save city place %s: %w", place.ID, err)
		}
	}
	for _, source := range sources {
		var cityID pgtype.Text
		if source.Level == news.LevelCity {
			cityID = pgtype.Text{String: profile.Slug, Valid: true}
		}
		if err := queries.UpsertNewsSource(ctx, sqlcdb.UpsertNewsSourceParams{
			ID: source.ID, Name: source.Name, Level: string(source.Level),
			Language: source.Language, Url: source.URL, Active: source.Active, CityID: cityID,
		}); err != nil {
			return fmt.Errorf("save news source %s: %w", source.ID, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit city draft: %w", err)
	}
	return nil
}

// город один на инсталляцию: второй отклоняется, а заглушка миграции переименовывается.
func saveCityProfile(ctx context.Context, queries *sqlcdb.Queries, profile city.Profile) error {
	count, err := queries.CountCities(ctx)
	if err != nil {
		return fmt.Errorf("count cities: %w", err)
	}
	if count > 0 {
		row, err := queries.GetCity(ctx)
		if err != nil {
			return fmt.Errorf("city profile: %w", err)
		}
		if row.Slug != profile.Slug {
			current := city.Profile{
				Slug: row.Slug, Name: row.Name, Country: row.Country,
				Timezone: row.Timezone, Language: row.Language,
			}
			if !current.Empty() {
				return ErrOneCity
			}
			// слаг заглушки пришёл из старого справочника мест: сид задаёт свой, дети едут каскадом
			if err := queries.RenameCity(ctx, sqlcdb.RenameCityParams{
				Slug: row.Slug, Slug_2: profile.Slug, Name: profile.Name,
				Country: profile.Country, Timezone: profile.Timezone, Language: profile.Language,
			}); err != nil {
				return fmt.Errorf("rename city %s to %s: %w", row.Slug, profile.Slug, err)
			}
			return nil
		}
	}
	if err := queries.UpsertCity(ctx, sqlcdb.UpsertCityParams{
		Slug: profile.Slug, Name: profile.Name, Country: profile.Country,
		Timezone: profile.Timezone, Language: profile.Language,
	}); err != nil {
		return fmt.Errorf("save city %s: %w", profile.Slug, err)
	}
	return nil
}
