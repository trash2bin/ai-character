// Реализации store-интерфейсов ядра поверх Postgres: сессии, история, учёт и диалоги.
package pgstore

import (
	"errors"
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
	// канон принадлежит одному персонажу: темы нужны словарю отбора новостей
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

// передаёт объявленные пределы настроения: без них затухание и кламп не работают.
func (s *Store) SetMoodSettings(settings mood.Settings) { s.mood = settings }

// привязывает хранилище к персонажу приложения: новости отбираются по его темам.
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
