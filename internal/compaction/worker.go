// Фоновый тик и хук после сессии идут одной дорогой: иначе появятся две политики.
package compaction

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

const (
	// сколько диалогов тик смотрит за один проход.
	tickBatch = 20
	// предел сжатия после хода.
	afterSessionTimeout = 5 * time.Minute
)

type Worker struct {
	Service *Service
	Log     *slog.Logger

	// обход идёт по курсору: иначе тик смотрел бы одни и те же первые диалоги
	mu     sync.Mutex
	cursor IdleCursor
}

// Сжатие простаивающих диалогов до отмены контекста.
func (w *Worker) Run(ctx context.Context) {
	tick := w.Service.settings().Tick
	if tick <= 0 {
		tick = 5 * time.Minute
	}
	timer := time.NewTimer(tick)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		w.once(ctx)
		timer.Reset(tick)
	}
}

// Ожидание идущего сжатия: реплика встаёт в очередь, а не отклоняется.
func (w *Worker) Await(ctx context.Context, conversationID string) error {
	return w.Service.Await(ctx, conversationID)
}

// Проверка сразу после хода: жёсткий триггер не ждёт тика.
func (w *Worker) AfterSession(ctx context.Context, conversationID string) {
	if conversationID == "" {
		return
	}
	// предел нужен и здесь: зависший провайдер не должен держать запись сессии в памяти
	ctx, cancel := context.WithTimeout(ctx, afterSessionTimeout)
	defer cancel()
	if err := w.Service.MaybeCompact(ctx, conversationID); err != nil && !errors.Is(err, ErrNotNeeded) && !errors.Is(err, ErrBusy) {
		w.log().Warn("dialog is not compacted after the turn", "conversation", conversationID, "error", err)
	}
}

func (w *Worker) once(ctx context.Context) {
	idle := w.Service.settings().Idle
	if idle <= 0 {
		return
	}
	conversations, err := w.Service.Store.IdleConversations(ctx, time.Now().Add(-idle), w.cursorNow(), tickBatch)
	if err != nil {
		w.log().Warn("idle dialogs are not listed", "error", err)
		return
	}
	for _, conversation := range conversations {
		w.advance(conversation)
		if err := w.Service.MaybeCompact(ctx, conversation.ID); err != nil && !errors.Is(err, ErrNotNeeded) && !errors.Is(err, ErrBusy) {
			w.log().Warn("idle dialog is not compacted", "conversation", conversation.ID, "error", err)
		}
	}
	// короткая страница значит, что обход дошёл до конца: следующий тик начнёт сначала
	if len(conversations) < tickBatch {
		w.resetCursor()
	}
}

func (w *Worker) cursorNow() IdleCursor {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cursor
}

func (w *Worker) advance(conversation IdleConversation) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cursor = IdleCursor{UpdatedAtMillis: conversation.UpdatedAtMillis, ID: conversation.ID}
}

func (w *Worker) resetCursor() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cursor = IdleCursor{}
}

func (w *Worker) log() *slog.Logger {
	if w.Log == nil {
		return slog.Default()
	}
	return w.Log
}
