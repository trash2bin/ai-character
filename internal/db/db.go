// Пул соединений Postgres: настройки из конфига и проверка доступности на старте.
// Open собирает pgxpool и пингует базу; Ready даёт проверке готовности зависимость без пула.
package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/trash2bin/ai-character/internal/config"
)

const (
	maxConnLifetime   = time.Hour
	maxConnIdleTime   = 5 * time.Minute
	healthCheckPeriod = time.Minute
)

// минимальная зависимость готовности: пул в проде, заглушка в тестах.
type Pinger interface {
	Ping(context.Context) error
}

// поднимает пул и проверяет, что база отвечает: приложение не стартует вслепую.
func Open(ctx context.Context, cfg config.DB) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN.Value())
	if err != nil {
		// текст ошибки pgx содержит строку подключения с паролем
		return nil, errors.New("db: DATABASE_URL is not a valid connection string")
	}
	poolCfg.MaxConns = cfg.MaxConns
	poolCfg.MinConns = cfg.MinConns
	poolCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	poolCfg.MaxConnLifetime = maxConnLifetime
	poolCfg.MaxConnIdleTime = maxConnIdleTime
	poolCfg.HealthCheckPeriod = healthCheckPeriod

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	if err := ping(ctx, pool, cfg.ConnectTimeout); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// сообщает, что база принимает запросы; живость процесса проверяется отдельно.
func Ready(ctx context.Context, p Pinger, timeout time.Duration) error {
	return ping(ctx, p, timeout)
}

func ping(ctx context.Context, p Pinger, timeout time.Duration) error {
	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := p.Ping(pingCtx); err != nil {
		return fmt.Errorf("db: ping: %w", err)
	}
	return nil
}
