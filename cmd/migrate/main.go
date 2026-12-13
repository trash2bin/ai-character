// Команда наката схемы: up, down, down-to, status, version. Отдельный бинарь, чтобы API не катил
// миграции на старте: накат видно в логах и можно откатить.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/db"
	"github.com/trash2bin/ai-character/internal/db/migrate"
)

func main() {
	if err := run(); err != nil {
		slog.Error("migrate failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: migrate <up|down|down-to|status|version> [version]")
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

	switch command := os.Args[1]; command {
	case "up":
		version, err := migrate.Up(ctx, pool)
		if err != nil {
			return err
		}
		fmt.Printf("schema version: %d\n", version)
	case "down":
		version, err := migrate.Down(ctx, pool)
		if err != nil {
			return err
		}
		fmt.Printf("schema version: %d\n", version)
	case "down-to":
		target, err := strconv.ParseInt(os.Args[2], 10, 64)
		if err != nil {
			return fmt.Errorf("parse target version: %w", err)
		}
		version, err := migrate.DownTo(ctx, pool, target)
		if err != nil {
			return err
		}
		fmt.Printf("schema version: %d\n", version)
	case "status":
		entries, err := migrate.Status(ctx, pool)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			state := "pending"
			if entry.Applied {
				state = "applied"
			}
			fmt.Printf("%-8s %d %s\n", state, entry.Version, entry.Path)
		}
	case "version":
		version, err := migrate.Version(ctx, pool)
		if err != nil {
			return err
		}
		fmt.Printf("schema version: %d\n", version)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	return nil
}
