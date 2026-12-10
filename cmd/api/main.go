// Точка входа API: конфигурация, логгер, HTTP-сервер и завершение по сигналу.
// run собирает зависимости, routes описывает маршруты.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/db"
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

	ready := readiness{db: pool, timeout: cfg.HTTP.ReadyTimeout, log: log}
	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           routes(log, ready),
		ReadHeaderTimeout: 5 * time.Second,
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

func routes(log *slog.Logger, ready http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", liveness())
	mux.Handle("GET /readyz", ready)
	return withRequestLog(log, mux)
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
