// Тесты справочника города: идемпотентный сид, выборки, архивирование и запрет удаления.
package pgstore

import (
	"context"
	"errors"
	"testing"

	agstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/news"
)

// повторная загрузка сида не плодит записи: справочник остаётся тем же
func TestCitySeedIsIdempotent(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	places, err := store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		t.Fatalf("places: %v", err)
	}
	sources, err := store.NewsSources(ctx, false)
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	seedCityDraft(t, store)
	again, err := store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		t.Fatalf("places: %v", err)
	}
	more, err := store.NewsSources(ctx, false)
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	if len(again) != len(places) || len(more) != len(sources) {
		t.Fatalf("places %d -> %d, sources %d -> %d", len(places), len(again), len(sources), len(more))
	}
}

func TestCityProfileCarriesTheCountryAndTheZone(t *testing.T) {
	store := newStore(t)
	profile, err := store.CityProfile(context.Background())
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if !profile.Empty() {
		t.Fatalf("profile before the seed = %+v", profile)
	}
	seedCity(t, store)
	profile, err = store.CityProfile(context.Background())
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if profile.Country != "Россия" || profile.Timezone != "Europe/Moscow" {
		t.Fatalf("profile = %+v", profile)
	}
}

// места отбираются по типу и району, архивные не попадают ни в одну выборку
func TestCityPlacesAreFilteredAndArchived(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	cafes, err := store.CityPlaces(ctx, city.PlaceFilter{Kind: "cafe"})
	if err != nil {
		t.Fatalf("places by kind: %v", err)
	}
	if len(cafes) == 0 {
		t.Fatal("no cafes in the draft")
	}
	for _, place := range cafes {
		if place.Kind != "cafe" {
			t.Fatalf("place of another kind = %+v", place)
		}
	}
	central, err := store.CityPlaces(ctx, city.PlaceFilter{District: "centralny"})
	if err != nil {
		t.Fatalf("places by district: %v", err)
	}
	if len(central) == 0 {
		t.Fatal("no places in the central district")
	}
	for _, place := range central {
		if place.DistrictSlug != "centralny" {
			t.Fatalf("place of another district = %+v", place)
		}
		if place.District == "" {
			t.Fatalf("place without a district name = %+v", place)
		}
	}
	if err := store.ArchiveCityPlace(ctx, cafes[0].ID); err != nil {
		t.Fatalf("archive place: %v", err)
	}
	left, err := store.CityPlaces(ctx, city.PlaceFilter{Kind: "cafe"})
	if err != nil {
		t.Fatalf("places by kind: %v", err)
	}
	if len(left) != len(cafes)-1 {
		t.Fatalf("cafes = %d, want %d after archiving", len(left), len(cafes)-1)
	}
	if err := store.ArchiveCityPlace(ctx, "no-such-place"); !errors.Is(err, agstore.ErrNotFound) {
		t.Fatalf("archive unknown place = %v, want ErrNotFound", err)
	}
}

// архивный источник не попадает в сбор, но остаётся в базе для истории ссылок
func TestArchivedSourceLeavesThePollingList(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	active, err := store.NewsSources(ctx, true)
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	if len(active) == 0 {
		t.Fatal("no active sources in the draft")
	}
	if err := store.ArchiveNewsSource(ctx, active[0].ID); err != nil {
		t.Fatalf("archive source: %v", err)
	}
	after, err := store.NewsSources(ctx, true)
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	if len(after) != len(active)-1 {
		t.Fatalf("active = %d, want %d", len(after), len(active)-1)
	}
	all, err := store.NewsSources(ctx, false)
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	kept := false
	for _, source := range all {
		if source.ID == active[0].ID {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("archived source %s left the table", active[0].ID)
	}
	if err := store.ArchiveNewsSource(ctx, "no-such-source"); !errors.Is(err, agstore.ErrNotFound) {
		t.Fatalf("archive unknown source = %v, want ErrNotFound", err)
	}
}

// место, на которое ссылается история жизни, удалить нельзя: ссылка должна открываться
func TestPlaceWithHistoryCannotBeDeleted(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	snapshot := loadLifeSeed(t)
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("save life: %v", err)
	}
	if _, err := store.pool.Exec(ctx, "delete from city_places where id = $1", "avrora"); err == nil {
		t.Fatal("place with history was deleted")
	}
	if _, err := store.pool.Exec(ctx, "delete from cities where slug = $1", "spb"); err == nil {
		t.Fatal("city with places was deleted")
	}
	if _, err := store.pool.Exec(ctx, "delete from city_places where id = $1", "yusupovskiy-sad"); err != nil {
		t.Fatalf("place without history is not deletable: %v", err)
	}
}

// локальный источник привязан к городу, всероссийский остаётся без привязки
func TestCitySourcesPointAtTheCity(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	rows, err := store.pool.Query(ctx, "select level, city_id from news_sources")
	if err != nil {
		t.Fatalf("read sources: %v", err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var level string
		var cityID *string
		if err := rows.Scan(&level, &cityID); err != nil {
			t.Fatalf("scan: %v", err)
		}
		seen++
		if level == "city" && (cityID == nil || *cityID != "spb") {
			t.Fatalf("city source without a city: %s %v", level, cityID)
		}
		if level == "country" && cityID != nil {
			t.Fatalf("country source is bound to a city: %s", *cityID)
		}
	}
	if seen == 0 {
		t.Fatal("no sources were seeded")
	}
}

// второй город отклоняется: приложение читает один профиль, и подмена сломала бы ссылки
func TestSecondCityIsRefused(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	other := city.Profile{Slug: "msk", Name: "Москва", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if err := store.SaveCity(ctx, other); !errors.Is(err, ErrOneCity) {
		t.Fatalf("second city = %v, want ErrOneCity", err)
	}
	// повторная загрузка того же города обновляет профиль, а не считается вторым
	updated := city.Profile{Slug: "spb", Name: "Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if err := store.SaveCity(ctx, updated); err != nil {
		t.Fatalf("same city: %v", err)
	}
	profile, err := store.CityProfile(ctx)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if profile.Name != "Петербург" {
		t.Fatalf("profile = %+v", profile)
	}
}

// миграция 00014 переносит город из строки места и оставляет страну с таймзоной пустыми
func seedMigrationPlaceholder(t *testing.T, store *Store) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(),
		`insert into cities (slug, name) values ('old-city', 'Старый город')`); err != nil {
		t.Fatalf("placeholder city: %v", err)
	}
}

func countCities(t *testing.T, store *Store) int {
	t.Helper()
	var count int
	if err := store.pool.QueryRow(context.Background(), "select count(*) from cities").Scan(&count); err != nil {
		t.Fatalf("count cities: %v", err)
	}
	return count
}

// заглушка миграции не считается вторым городом: сид переименовывает её на месте
func TestCitySeedReplacesTheMigrationPlaceholder(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedMigrationPlaceholder(t, store)
	profile := city.Profile{Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if err := store.SaveCity(ctx, profile); err != nil {
		t.Fatalf("save city over the placeholder: %v", err)
	}
	if count := countCities(t, store); count != 1 {
		t.Fatalf("cities = %d, want one", count)
	}
	saved, err := store.CityProfile(ctx)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if saved.Slug != "spb" || saved.Timezone != "Europe/Moscow" {
		t.Fatalf("profile = %+v, the placeholder is still read", saved)
	}
}

// места, привязанные к заглушке, переезжают вместе с переименованием города
func TestCitySeedMovesPlacesOfThePlaceholder(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedMigrationPlaceholder(t, store)
	if _, err := store.pool.Exec(ctx,
		`insert into city_places (id, city_id, name, kind) values ('avrora', 'old-city', 'Аврора', 'work')`); err != nil {
		t.Fatalf("place of the placeholder: %v", err)
	}
	profile := city.Profile{Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if err := store.SaveCity(ctx, profile); err != nil {
		t.Fatalf("save city over the placeholder: %v", err)
	}
	places, err := store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		t.Fatalf("places: %v", err)
	}
	if len(places) != 1 || places[0].ID != "avrora" {
		t.Fatalf("places = %+v, they stayed with the old slug", places)
	}
}

// заполненный профиль вторым городом не перезаписывается
func TestSecondCityIsRefusedOnceTheProfileIsFilled(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	other := city.Profile{Slug: "msk", Name: "Москва", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if err := store.SaveCityDraft(ctx, other, nil, nil); !errors.Is(err, ErrOneCity) {
		t.Fatalf("second city = %v, want ErrOneCity", err)
	}
	if count := countCities(t, store); count != 1 {
		t.Fatalf("cities = %d, want one", count)
	}
}

// сид одной транзакцией: ошибка в источнике не оставляет город без половины мест
func TestCityDraftIsOneTransaction(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	profile := city.Profile{Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	places := []city.Place{{ID: "avrora", Name: "Аврора", Kind: "work", District: "Центральный", DistrictSlug: "centralny"}}
	// источник без языка нарушает ограничение схемы: транзакция обязана откатиться целиком
	broken := []news.Source{{ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity, Language: "", URL: "https://example.ru/rss", Active: true}}
	if err := store.SaveCityDraft(ctx, profile, places, broken); err == nil {
		t.Fatal("draft with a broken source was saved")
	}
	profile, err := store.CityProfile(ctx)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if !profile.Empty() {
		t.Fatalf("city profile survived a failed draft: %+v", profile)
	}
	saved, err := store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		t.Fatalf("places: %v", err)
	}
	if len(saved) != 0 {
		t.Fatalf("places survived a failed draft: %+v", saved)
	}
}

// места идут по важности типа: работа и дом видны раньше кафе
func TestPlacesComeInTheOrderOfTheDay(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	places, err := store.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		t.Fatalf("places: %v", err)
	}
	rank := map[string]int{"work": 0, "home": 1, "transport": 2, "cafe": 3, "park": 4, "other": 5}
	for index := 1; index < len(places); index++ {
		if rank[places[index-1].Kind] > rank[places[index].Kind] {
			t.Fatalf("place %s comes after %s", places[index-1].Kind, places[index].Kind)
		}
	}
}

// источник с собранными новостями нельзя удалить: история ссылок должна открываться
func TestSourceWithNewsCannotBeDeleted(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedCityDraft(t, store)
	if _, err := store.pool.Exec(ctx, "delete from news_sources where id = 'fontanka'"); err == nil {
		t.Fatal("news source was deleted")
	}
}
