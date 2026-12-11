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
	places, sources, err := LoadCity("../../docs/seed/city.yaml")
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	if len(places) == 0 || len(sources) == 0 {
		t.Fatalf("places = %d, sources = %d", len(places), len(sources))
	}
	// сам город тоже место: местные новости узнаются по его названию
	if places[0].ID != "spb" || places[0].Kind != "city" {
		t.Fatalf("first place = %+v", places[0])
	}
	levels := map[string]int{}
	inactive := 0
	for _, source := range sources {
		levels[source.Level]++
		if !source.Active {
			inactive++
		}
		if source.Name == "" || source.URL == "" {
			t.Fatalf("source = %+v", source)
		}
	}
	if levels["city"] == 0 || levels["country"] == 0 {
		t.Fatalf("levels = %v", levels)
	}
	if inactive == 0 {
		t.Fatal("no inactive source in the draft, the flag cannot be checked")
	}
}
