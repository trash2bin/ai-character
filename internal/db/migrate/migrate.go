// Миграции схемы: SQL лежит в embed.FS рядом с кодом, накат и откат идут через goose.
// Выполняются отдельной командой cmd/migrate, а не на старте API.
package migrate

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations
var files embed.FS

// описывает строку состояния миграций: файл, версия и признак наката.
type Entry struct {
	Version int64
	Path    string
	Applied bool
}

func Up(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return apply(pool, func(p *goose.Provider) (int64, error) {
		if _, err := p.Up(ctx); err != nil {
			return 0, err
		}
		return p.GetDBVersion(ctx)
	})
}

// откатывает всё накатанное: пустая база остаётся пустой
func Down(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return apply(pool, func(p *goose.Provider) (int64, error) {
		if _, err := p.DownTo(ctx, 0); err != nil {
			return 0, err
		}
		return p.GetDBVersion(ctx)
	})
}

// откатывает до указанной версии: точечный откат не трогает соседние миграции
func DownTo(ctx context.Context, pool *pgxpool.Pool, version int64) (int64, error) {
	return apply(pool, func(p *goose.Provider) (int64, error) {
		if _, err := p.DownTo(ctx, version); err != nil {
			return 0, err
		}
		return p.GetDBVersion(ctx)
	})
}

func Version(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return apply(pool, func(p *goose.Provider) (int64, error) { return p.GetDBVersion(ctx) })
}

func Status(ctx context.Context, pool *pgxpool.Pool) ([]Entry, error) {
	var entries []Entry
	_, err := apply(pool, func(p *goose.Provider) (int64, error) {
		statuses, err := p.Status(ctx)
		if err != nil {
			return 0, err
		}
		entries = make([]Entry, 0, len(statuses))
		for _, status := range statuses {
			entries = append(entries, Entry{
				Version: status.Source.Version,
				Path:    status.Source.Path,
				Applied: status.State == goose.StateApplied,
			})
		}
		return p.GetDBVersion(ctx)
	})
	return entries, err
}

// отдаёт goose соединения из пула: лимиты и жизненный цикл остаются общими с API.
func apply(pool *pgxpool.Pool, fn func(*goose.Provider) (int64, error)) (int64, error) {
	if pool == nil {
		return 0, errors.New("migrate: pool is nil")
	}
	dir, err := fs.Sub(files, "migrations")
	if err != nil {
		return 0, fmt.Errorf("migrate: open embedded migrations: %w", err)
	}
	empty, err := noMigrations(dir)
	if err != nil {
		return 0, err
	}
	// пока миграций нет, goose нечего накатывать, а таблицы версий в базе ещё нет
	if empty {
		return 0, nil
	}
	// Close у обёртки не закрывает пул, поэтому API не теряет соединения после миграций
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, dir)
	if err != nil {
		return 0, fmt.Errorf("migrate: build provider: %w", err)
	}
	version, err := fn(provider)
	if err != nil {
		return version, fmt.Errorf("migrate: %w", err)
	}
	return version, nil
}

func noMigrations(dir fs.FS) (bool, error) {
	found := false
	err := fs.WalkDir(dir, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".sql") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return !found, err
}
