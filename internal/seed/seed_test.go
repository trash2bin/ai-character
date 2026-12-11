// Проверка загрузчика черновиков: файлы репозитория разбираются в валидный снимок канона.
package seed

import (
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
