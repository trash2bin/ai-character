// Индексация архива после хода: новые эпизоды попадают в поиск, ход их не ждёт.
package memory

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// EpisodeSource это источник реплик диалога вместе с владельцем.
type EpisodeSource interface {
	ConversationMessages(ctx context.Context, conversationID string) (string, []Message, error)
}

// Worker пишет новые эпизоды после завершения хода.
type Worker struct {
	Store   EpisodeSource
	Indexer *Indexer
	Log     *slog.Logger
	Timeout time.Duration
}

// AfterSession не мешает переписке: сбой индексации только логируется.
func (w *Worker) AfterSession(ctx context.Context, conversationID string) {
	if w == nil || w.Store == nil || w.Indexer == nil || conversationID == "" {
		return
	}
	if w.Indexer.Embedder == nil || w.Indexer.Embedder.ModelName() == "" {
		return
	}
	timeout := w.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	userID, messages, err := w.Store.ConversationMessages(ctx, conversationID)
	if err != nil {
		w.log().Warn("dialog is not read for indexing", "conversation", conversationID, "error", err)
		return
	}
	written, err := w.Indexer.IndexEpisodes(ctx, userID, conversationID, messages)
	if err != nil && !errors.Is(err, ErrSearchDisabled) {
		w.log().Warn("dialog is not indexed", "conversation", conversationID, "error", err)
		return
	}
	if written > 0 {
		w.log().Info("episodes are indexed", "conversation", conversationID, "written", written)
	}
}

func (w *Worker) log() *slog.Logger {
	if w.Log == nil {
		return slog.Default()
	}
	return w.Log
}
