// Свежесть индекса лора: переиндексация по сигналу от записи, одна в полёте, в своём бюджете.
package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	// бюджет одной переиндексации: недоделанное чинит make reindex-lore
	loreRefreshTimeout = 10 * time.Second
	// пачка эмбеддингов: провайдер принимает список текстов, поэтому вызов один на пачку
	loreBatch = 32
)

// LoreSource отдаёт лор мира: профиль, друзей, места и события жизни.
type LoreSource interface {
	LoreDocuments(ctx context.Context, characterID string) ([]Document, error)
}

// LoreRefresher держит индекс лора в согласии с источником; сигнал приходит после коммита записи.
type LoreRefresher struct {
	Source      LoreSource
	Indexer     *Indexer
	CharacterID string
	// Budget ограничивает одну переиндексацию, ноль означает loreRefreshTimeout
	Budget time.Duration
	Log    *slog.Logger

	mu      sync.Mutex
	running bool
	pending bool
	done    chan struct{}
}

func NewLoreRefresher(source LoreSource, indexer *Indexer, characterID string) *LoreRefresher {
	return &LoreRefresher{Source: source, Indexer: indexer, CharacterID: characterID}
}

// Notify просит переиндексацию и не ждёт её: повтор во время прогона схлопывается в один.
func (r *LoreRefresher) Notify() {
	if !r.enabled() {
		return
	}
	r.mu.Lock()
	r.pending = true
	if r.running {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.done = make(chan struct{})
	r.mu.Unlock()
	go r.loop()
}

// Refresh переиндексирует лор в вызывающей горутине и отдаёт число записанных документов.
func (r *LoreRefresher) Refresh(ctx context.Context) (int, error) {
	if !r.enabled() {
		return 0, ErrSearchDisabled
	}
	budget := r.Budget
	if budget <= 0 {
		budget = loreRefreshTimeout
	}
	// отмена запроса не бросает пасс на середине: у него свой срок
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	documents, err := r.Source.LoreDocuments(ctx, r.CharacterID)
	if err != nil {
		return 0, fmt.Errorf("lore documents: %w", err)
	}
	return r.Indexer.ReindexLore(ctx, documents)
}

// Wait ждёт, пока идущий и схлопнутый прогоны закончатся.
func (r *LoreRefresher) Wait(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *LoreRefresher) loop() {
	for {
		r.mu.Lock()
		if !r.pending {
			done := r.done
			r.running = false
			r.mu.Unlock()
			close(done)
			return
		}
		r.pending = false
		r.mu.Unlock()
		r.pass()
	}
}

// pass оставляет отказ в логе: переиндексация не имеет права ломать запись, из которой пришла
func (r *LoreRefresher) pass() {
	written, err := r.Refresh(context.Background())
	if err != nil {
		if !errors.Is(err, ErrSearchDisabled) {
			r.log().Warn("lore is not reindexed", "error", err)
		}
		return
	}
	if written > 0 {
		r.log().Info("lore is reindexed", "documents", written)
	}
}

func (r *LoreRefresher) enabled() bool {
	return r != nil && r.Source != nil && r.Indexer != nil &&
		r.Indexer.Embedder != nil && r.Indexer.Embedder.ModelName() != ""
}

func (r *LoreRefresher) log() *slog.Logger {
	if r.Log == nil {
		return slog.Default()
	}
	return r.Log
}
