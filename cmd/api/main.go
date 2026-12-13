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
	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/obs"
	"github.com/trash2bin/ai-character/web"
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
	log.Info("admin tools", "enabled", cfg.Admin)

	built, err := app.New(app.Deps{Config: cfg, Pool: pool, Log: log})
	if err != nil {
		return err
	}
	if _, err := built.Character.Card(ctx); err != nil {
		log.Warn("character canon is not loaded", "character", cfg.Character.ID, "hint", "make seed-character")
	}
	signer, err := auth.NewSigner(cfg.Auth.CookieName, []byte(cfg.Auth.SignKey.Value()), cfg.Auth.TTL)
	if err != nil {
		return err
	}

	assets, err := web.FS()
	if err != nil {
		return err
	}
	if _, err := assets.Open("index.html"); err != nil {
		log.Warn("client bundle is missing", "hint", "make web-build")
	}

	inFlight := &httpapi.InFlight{}
	srv := newServer(cfg.HTTP, ctx, httpapi.Routes(httpapi.Deps{
		Log:           log,
		Ready:         pool,
		ReadyTimeout:  cfg.HTTP.ReadyTimeout,
		BodyLimit:     cfg.HTTP.BodyLimit,
		Identity:      &httpapi.Identity{Signer: signer, Users: built.Store},
		Chat:          built.Chat,
		Character:     built.Character,
		Conversations: built.Store,
		Life:          &life.Admin{Store: built.Store, Engine: built.Life},
		Mood:          built.Mood,
		News:          built.News,
		Compaction:    built.Compaction,
		Memory:        built.MemoryAdmin,
		Reactions:     built.Store,
		Admin:         cfg.Admin,
		Static:        assets,
		InFlight:      inFlight,
	}))

	// сжатие простаивающих диалогов идёт отдельной горутиной и гаснет вместе с процессом
	go built.CompactionWorker.Run(ctx)
	// очередь реплик разбирается обходом: так она переживает перезапуск
	go built.Chat.RunQueue(ctx)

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
	if err := srv.Shutdown(shutdownCtx); err != nil {
		for _, request := range inFlight.Open() {
			log.Warn("request did not finish",
				"method", request.Method,
				"path", request.Path,
				"duration_ms", request.Duration.Milliseconds(),
			)
		}
		return err
	}
	// переиндексация лора идёт своей горутиной: пул закрывается после неё, а не под ней
	if err := built.Lore.Wait(shutdownCtx); err != nil {
		log.Warn("lore refresh did not finish", "error", err)
	}
	return nil
}

// собирает сервер так, чтобы сигнал завершения рвал и открытые потоки.
func newServer(cfg config.HTTP, base context.Context, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		// контекст запроса рвётся вместе с сигналом, иначе открытый поток событий держит Shutdown
		BaseContext: func(net.Listener) context.Context { return base },
	}
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
