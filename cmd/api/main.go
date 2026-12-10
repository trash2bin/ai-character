// Точка входа API: конфигурация, логгер, HTTP-сервер и завершение по сигналу.
// run собирает зависимости и передаёт их в httpapi.Routes.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/trash2bin/ai-character/internal/app"
	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/db"
	"github.com/trash2bin/ai-character/internal/httpapi"
	"github.com/trash2bin/ai-character/internal/obs"
)

func main() {
	if err := run(); err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(config.FromEnv())
	if err != nil {
		return err
	}

	log, err := obs.New(envOr("LOG_LEVEL", "info"), os.Stdout)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	log.Info("database ready", "max_conns", cfg.DB.MaxConns, "min_conns", cfg.DB.MinConns)

	built, err := app.New(app.Deps{Config: cfg, Pool: pool, Log: log})
	if err != nil {
		return err
	}
	signer, err := auth.NewSigner(cfg.Auth.CookieName, []byte(cfg.Auth.SignKey.Value()), cfg.Auth.TTL)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr: cfg.HTTP.Addr,
		Handler: httpapi.Routes(httpapi.Deps{
			Log:          log,
			Ready:        pool,
			ReadyTimeout: cfg.HTTP.ReadyTimeout,
			BodyLimit:    cfg.HTTP.BodyLimit,
			Identity:     &httpapi.Identity{Signer: signer, Users: built.Store},
			Chat:         built.Chat,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		// контекст запроса рвётся вместе с сигналом, иначе открытый поток событий держит Shutdown
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	errs := make(chan error, 1)
	go func() {
		log.Info("http listening", "addr", cfg.HTTP.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- err
		}
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
