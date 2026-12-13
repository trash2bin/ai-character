// Реализации store-интерфейсов ядра поверх Postgres: сессии, история, учёт и диалоги.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/mood"
)

// курсор страницы истории не является номером реплики.
var ErrInvalidCursor = errors.New("cursor is not a message number")

// на инсталляцию один город: второй профиль сломал бы ссылки мест и источников.
var ErrOneCity = errors.New("only one city is supported")

// блокировка сбора новостей одна на все процессы: опрос лент не должен идти параллельно.
const newsRefreshLock = "news-refresh"

var (
	_ store.SessionStore      = (*Store)(nil)
	_ store.SessionSink       = (*Store)(nil)
	_ store.SessionIndex      = (*Store)(nil)
	_ store.UsageSink         = (*Store)(nil)
	_ store.UsageReader       = (*Store)(nil)
	_ store.PlanResolver      = (*Store)(nil)
	_ store.ConversationStore = (*Store)(nil)
)

// один на процесс: пул, запросы и бюджеты для диалогов и фоновых заданий.
type Store struct {
	pool      *pgxpool.Pool
	q         *sqlcdb.Queries
	log       *slog.Logger
	budget    core.Budget
	jobBudget core.Budget
	mood      mood.Settings
	// сводка идёт своим бюджетом: лимит турнов задания для неё мал
	summaryBudget core.Budget
	// пороги контекста: по ним режется хвост, отдаваемый модели
	compaction compaction.Settings
	// канон принадлежит одному персонажу
	characterID string
	// получатель сигнала об изменении лора: индекс обновляется после коммита, а не в транзакции
	loreHook func()
}

func New(pool *pgxpool.Pool, log *slog.Logger, budget, jobBudget core.Budget) *Store {
	return &Store{
		pool: pool, q: sqlcdb.New(pool), log: log, budget: budget, jobBudget: jobBudget,
		mood:       mood.Settings{HalfLife: 12 * time.Hour, MaxDeltaPerTurn: 0.15, JournalThreshold: 0.02},
		compaction: compaction.DefaultSettings(),
	}
}

// tryLock берёт advisory-лок на отдельном соединении: в отличие от мьютекса, его видит другой процесс.
// Ключ включает схему: у инсталляции она одна, а тестовые схемы делят одну базу.
func (s *Store) tryLock(ctx context.Context, key string) (func(), bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire connection for lock: %w", err)
	}
	scoped := "current_schema() || ':' || $1"
	var acquired bool
	if err := conn.QueryRow(ctx, "select pg_try_advisory_lock(hashtext("+scoped+"))", key).Scan(&acquired); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("take lock %s: %w", key, err)
	}
	if !acquired {
		conn.Release()
		return nil, false, nil
	}
	return func() {
		releaseCtx := context.WithoutCancel(ctx)
		var released bool
		err := conn.QueryRow(releaseCtx, "select pg_advisory_unlock(hashtext("+scoped+"))", key).Scan(&released)
		if err == nil && !released {
			err = errors.New("lock is held by another session")
		}
		if err != nil {
			s.log.Warn("advisory lock is not released", "key", key, "error", err)
			// соединение с локом в пул не возвращаем: закрываем его вместе с блокировкой
			if raw := conn.Hijack(); raw != nil {
				_ = raw.Close(releaseCtx)
			}
			return
		}
		conn.Release()
	}, true, nil
}

// передаёт объявленные пределы настроения: без них затухание и кламп не работают.
func (s *Store) SetMoodSettings(settings mood.Settings) { s.mood = settings }

// привязывает хранилище к персонажу приложения: он нужен записи памяти.
func (s *Store) SetCharacter(characterID string) { s.characterID = characterID }

// задаёт бюджет вложенного прогона сводки.
func (s *Store) SetSummaryBudget(budget core.Budget) { s.summaryBudget = budget }

// задаёт пороги контекста: без них хвост не ограничивается и сжатие теряет смысл.
func (s *Store) SetCompactionSettings(settings compaction.Settings) { s.compaction = settings }

// задаёт получателя сигнала об изменении лора: без него индекс живёт до make reindex-lore.
func (s *Store) SetLoreHook(hook func()) { s.loreHook = hook }

// сообщает об изменении лора вне транзакции: отказ индексации не отменяет запись.
func (s *Store) loreChanged() {
	if s.loreHook != nil {
		s.loreHook()
	}
}
