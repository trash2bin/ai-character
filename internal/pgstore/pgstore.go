// Реализации store-интерфейсов ядра поверх Postgres: сессии, история, учёт и диалоги.
package pgstore

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

var (
	_ store.SessionStore      = (*Store)(nil)
	_ store.SessionSink       = (*Store)(nil)
	_ store.SessionIndex      = (*Store)(nil)
	_ store.UsageSink         = (*Store)(nil)
	_ store.UsageReader       = (*Store)(nil)
	_ store.PlanResolver      = (*Store)(nil)
	_ store.ConversationStore = (*Store)(nil)
)

// Store один на процесс: пул, запросы и бюджет по умолчанию для всех пользователей.
type Store struct {
	pool   *pgxpool.Pool
	q      *sqlcdb.Queries
	log    *slog.Logger
	budget core.Budget
}

func New(pool *pgxpool.Pool, log *slog.Logger, budget core.Budget) *Store {
	return &Store{pool: pool, q: sqlcdb.New(pool), log: log, budget: budget}
}
