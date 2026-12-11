// Команда загрузки канона: читает черновики docs/seed и пишет их в базу.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/db"
	"github.com/trash2bin/ai-character/internal/pgstore"
	"github.com/trash2bin/ai-character/internal/seed"
)

func main() {
	if err := run(); err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	what := flag.String("what", "character", "что грузить: character, life или all")
	characterPath := flag.String("character", "docs/seed/character.yaml", "профиль персонажа и друзья")
	topicsPath := flag.String("topics", "docs/seed/topics.yaml", "словарь тем")
	lifePath := flag.String("life", "docs/seed/life.yaml", "арки и события жизни")
	flag.Parse()

	loadCharacter := *what == "character" || *what == "all"
	loadLife := *what == "life" || *what == "all"
	if !loadCharacter && !loadLife {
		return fmt.Errorf("unknown seed target %q", *what)
	}
	cfg, err := config.LoadDB(config.FromEnv())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	// бюджеты не нужны: команда пишет канон, а не запускает сессии
	store := pgstore.New(pool, slog.Default(), core.Budget{}, core.Budget{})
	if loadCharacter {
		if err := seedCharacter(ctx, store, *characterPath, *topicsPath); err != nil {
			return err
		}
	}
	if loadLife {
		if err := seedLife(ctx, store, *lifePath); err != nil {
			return err
		}
	}
	return nil
}

func seedCharacter(ctx context.Context, store *pgstore.Store, characterPath, topicsPath string) error {
	snapshot, err := seed.LoadCharacter(characterPath, topicsPath)
	if err != nil {
		return err
	}
	version, changed, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		return err
	}
	fmt.Printf("character %s: version %d, changed %t\n", snapshot.Profile.ID, version, changed)
	return nil
}

func seedLife(ctx context.Context, store *pgstore.Store, lifePath string) error {
	snapshot, err := seed.LoadLife(lifePath)
	if err != nil {
		return err
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		return err
	}
	fmt.Printf("life: %d arcs, %d events\n", len(snapshot.Arcs), len(snapshot.Events))
	return nil
}
