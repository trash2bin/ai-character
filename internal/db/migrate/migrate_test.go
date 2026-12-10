// Тест пустого набора миграций: прокладка не падает, пока схема не написана.
package migrate

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestNoMigrationsDetectsEmptyDirectory(t *testing.T) {
	t.Parallel()
	empty := fstest.MapFS{"migrations/README.md": &fstest.MapFile{Data: []byte("placeholder")}}
	dir, err := fs.Sub(empty, "migrations")
	if err != nil {
		t.Fatalf("sub: %v", err)
	}
	if empty, err := noMigrations(dir); err != nil || !empty {
		t.Fatalf("noMigrations = %t, %v, want true, nil", empty, err)
	}
}

func TestNoMigrationsFindsSQLFile(t *testing.T) {
	t.Parallel()
	withMigration := fstest.MapFS{
		"migrations/README.md":             &fstest.MapFile{Data: []byte("placeholder")},
		"migrations/00001_schema.sql":      &fstest.MapFile{Data: []byte("-- +goose Up")},
		"migrations/00001_schema.down.sql": &fstest.MapFile{Data: []byte("-- +goose Down")},
	}
	dir, err := fs.Sub(withMigration, "migrations")
	if err != nil {
		t.Fatalf("sub: %v", err)
	}
	if empty, err := noMigrations(dir); err != nil || empty {
		t.Fatalf("noMigrations = %t, %v, want false, nil", empty, err)
	}
}
