// Проверка загрузчика черновиков: файлы репозитория разбираются в валидный снимок канона.
package seed

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCharacterFromDrafts(t *testing.T) {
	snapshot, err := LoadCharacter(
		filepath.Join("..", "..", "docs", "seed", "character.yaml"),
		filepath.Join("..", "..", "docs", "seed", "topics.yaml"),
	)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if snapshot.Profile.ID != "nina" || snapshot.Profile.Greeting == "" {
		t.Fatalf("profile = %+v", snapshot.Profile)
	}
	if len(snapshot.Friends) == 0 || len(snapshot.Topics) == 0 {
		t.Fatalf("friends = %d, topics = %d", len(snapshot.Friends), len(snapshot.Topics))
	}
	for _, friend := range snapshot.Friends {
		if friend.Kind == "" {
			t.Fatalf("friend %s has no kind", friend.Slug)
		}
	}
}

func TestLoadLifeFromDrafts(t *testing.T) {
	snapshot, err := LoadLife(filepath.Join("..", "..", "docs", "seed", "life.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(snapshot.Arcs) == 0 || len(snapshot.Events) == 0 {
		t.Fatalf("arcs = %d, events = %d", len(snapshot.Arcs), len(snapshot.Events))
	}
	arcs := map[string]bool{}
	for _, arc := range snapshot.Arcs {
		arcs[arc.ID] = true
	}
	for _, event := range snapshot.Events {
		if event.ArcID != "" && !arcs[event.ArcID] {
			t.Fatalf("event %s refers to unknown arc %s", event.ID, event.ArcID)
		}
		if event.ChancePerHour <= 0 {
			t.Fatalf("event %s has no chance", event.ID)
		}
	}
}

func TestLoadLifeRejectsUnknownKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "life.yaml")
	body := "arcs: []\nevents:\n  - slug: a\n    type: weather\n    text: x\n    chance_per_hour: 0.1\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadLife(path); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

// город грузится первым: на его места ссылаются события и новости
func TestCitySeedKeepsLevelsAndActivity(t *testing.T) {
	loaded, err := LoadCity("../../docs/seed/city.yaml")
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	places, sources := loaded.Places, loaded.Sources
	if len(places) == 0 || len(sources) == 0 {
		t.Fatalf("places = %d, sources = %d", len(places), len(sources))
	}
	// профиль города несёт страну и таймзону, которых раньше не было в базе
	if loaded.Profile.Slug != "spb" || loaded.Profile.Country == "" || loaded.Profile.Timezone == "" {
		t.Fatalf("profile = %+v", loaded.Profile)
	}
	for _, place := range places {
		if place.ID == loaded.Profile.Slug {
			t.Fatalf("city is loaded as a place: %+v", place)
		}
	}
	levels := map[string]int{}
	for _, source := range sources {
		levels[source.Level]++
		if source.Name == "" || source.URL == "" {
			t.Fatalf("source = %+v", source)
		}
	}
	if levels["city"] == 0 || levels["country"] == 0 {
		t.Fatalf("levels = %v", levels)
	}
}

// черновик города во временном файле: тест проверяет разбор, а не данные сида
func cityDraft(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "city.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write draft: %v", err)
	}
	return path
}

// флаг активности читается из черновика: источник можно выключить данными
func TestCitySeedReadsTheActiveFlag(t *testing.T) {
	path := cityDraft(t, `city:
  slug: spb
  name: Питер
  country: Россия
  timezone: Europe/Moscow
  language: ru
districts: []
places: []
news_sources:
  - slug: on
    level: city
    language: ru
    url: https://example.ru/on.rss
    active: true
  - slug: off
    level: country
    language: ru
    url: https://example.ru/off.rss
    active: false
  - slug: default
    level: country
    language: ru
    url: https://example.ru/default.rss
`)
	loaded, err := LoadCity(path)
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	active := map[string]bool{}
	for _, source := range loaded.Sources {
		active[source.ID] = source.Active
	}
	if !active["on"] || active["off"] || !active["default"] {
		t.Fatalf("active = %v", active)
	}
}

// вид источника больше не поле черновика: опечатка в ключе не должна проходить молча
func TestCitySeedRejectsAnUnknownSourceKind(t *testing.T) {
	path := cityDraft(t, `city:
  slug: spb
  name: Питер
  country: Россия
  timezone: Europe/Moscow
  language: ru
districts: []
places: []
news_sources:
  - slug: afisha
    level: city
    kind: manual
    language: ru
    url: https://example.ru/
`)
	if _, err := LoadCity(path); err == nil {
		t.Fatal("a source with a manual kind was loaded")
	}
}

// город без таймзоны или без страны не грузится: профиль обязан быть полным
func TestCitySeedNeedsAWholeProfile(t *testing.T) {
	cases := map[string]string{
		"без города":   "districts: []\nplaces: []\nnews_sources: []\n",
		"без страны":   "city:\n  slug: spb\n  name: Питер\n  timezone: Europe/Moscow\n  language: ru\n",
		"без таймзоны": "city:\n  slug: spb\n  name: Питер\n  country: Россия\n  language: ru\n",
		"чужая зона":   "city:\n  slug: spb\n  name: Питер\n  country: Россия\n  timezone: Mars/Olympus\n  language: ru\n",
	}
	for name, body := range cases {
		path := filepath.Join(t.TempDir(), "city.yaml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("%s: write: %v", name, err)
		}
		if _, err := LoadCity(path); err == nil {
			t.Fatalf("%s: incomplete profile accepted", name)
		}
	}
}

// место в неизвестном районе роняет загрузку: половина справочника хуже пустого
func TestCitySeedRejectsUnknownDistrict(t *testing.T) {
	body := "city:\n  slug: spb\n  name: Питер\n  country: Россия\n  timezone: Europe/Moscow\n  language: ru\n" +
		"districts:\n  - slug: centralny\n    name: Центральный\n" +
		"places:\n  - slug: cafe\n    name: Пышечная\n    kind: cafe\n    district: vyborgskiy\n"
	path := filepath.Join(t.TempDir(), "city.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadCity(path); err == nil {
		t.Fatal("place in an unknown district accepted")
	}
}

// город не может одновременно быть местом: на его slug ссылаются как на профиль
func TestCitySeedRejectsPlaceWithCitySlug(t *testing.T) {
	body := "city:\n  slug: spb\n  name: Питер\n  country: Россия\n  timezone: Europe/Moscow\n  language: ru\n" +
		"places:\n  - slug: spb\n    name: Питер\n    kind: city\n"
	path := filepath.Join(t.TempDir(), "city.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadCity(path); err == nil {
		t.Fatal("place with the city slug accepted")
	}
}
