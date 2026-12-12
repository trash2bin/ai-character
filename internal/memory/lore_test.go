// Тесты свежести лора: схлопывание прогонов, тихий отказ и работа без модели эмбеддингов.
package memory

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeLoreSource считает обращения и умеет держать пасс открытым до сигнала.
type fakeLoreSource struct {
	documents []Document
	err       error
	gate      chan struct{}
	started   chan struct{}
	once      sync.Once
	calls     atomic.Int64
}

func (f *fakeLoreSource) LoreDocuments(context.Context, string) ([]Document, error) {
	f.calls.Add(1)
	f.once.Do(func() {
		if f.started != nil {
			close(f.started)
		}
	})
	if f.gate != nil {
		<-f.gate
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.documents, nil
}

// countingEmbedder запоминает число вызовов и текстов: по ним видно размер пачки.
type countingEmbedder struct {
	name  string
	err   error
	calls int
	texts int
}

func (c *countingEmbedder) ModelName() string { return c.name }

func (c *countingEmbedder) Dimensions() int { return 4 }

func (c *countingEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	c.calls++
	c.texts += len(texts)
	if c.err != nil {
		return nil, c.err
	}
	vectors := make([][]float32, len(texts))
	for index := range texts {
		vectors[index] = []float32{1, 0, 0, 0}
	}
	return vectors, nil
}

func loreRefresherOf(source LoreSource, embedder Embedder) *LoreRefresher {
	return NewLoreRefresher(source, &Indexer{Store: newFakeIndexStore(), Embedder: embedder}, "nina")
}

// пустая модель эмбеддингов выключает поиск молча: сигнал не доходит до источника
func TestLoreNotifyIsSilentWithoutAModel(t *testing.T) {
	source := &fakeLoreSource{documents: []Document{{RefID: "profile", Text: "Нина Ковалёва"}}}
	refresher := loreRefresherOf(source, &FakeEmbedder{})
	refresher.Notify()
	if err := refresher.Wait(context.Background()); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if calls := source.calls.Load(); calls != 0 {
		t.Fatalf("passes = %d, want none while the model is empty", calls)
	}
	if _, err := refresher.Refresh(context.Background()); !errors.Is(err, ErrSearchDisabled) {
		t.Fatalf("error = %v, want the disabled search", err)
	}
}

// пачка сигналов схлопывается: идущий пасс и один ожидающий, а не очередь на каждый сигнал
func TestLoreNotifyCoalescesARunInFlight(t *testing.T) {
	source := &fakeLoreSource{
		documents: []Document{{RefID: "profile", Text: "Нина Ковалёва"}},
		gate:      make(chan struct{}),
		started:   make(chan struct{}),
	}
	refresher := loreRefresherOf(source, &FakeEmbedder{Name: "fake", Width: 8})
	refresher.Notify()
	<-source.started
	for range 5 {
		refresher.Notify()
	}
	close(source.gate)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := refresher.Wait(ctx); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if calls := source.calls.Load(); calls != 2 {
		t.Fatalf("passes = %d, want the running one and one coalesced", calls)
	}
}

// отказ провайдера не выходит наружу: сигнал приходит из записи, которая уже в базе
func TestLoreRefreshFailureStaysInTheLog(t *testing.T) {
	source := &fakeLoreSource{documents: []Document{{RefID: "profile", Text: "Нина Ковалёва"}}}
	refresher := loreRefresherOf(source, &countingEmbedder{name: "fake", err: errors.New("provider is down")})
	if _, err := refresher.Refresh(context.Background()); err == nil {
		t.Fatal("the provider failure is not reported to a direct caller")
	}
	refresher.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := refresher.Wait(ctx); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if calls := source.calls.Load(); calls != 2 {
		t.Fatalf("passes = %d, want the direct call and the signal", calls)
	}
}

// источник недоступен: ошибка возвращается вызывающему, пасс не доходит до эмбеддингов
func TestLoreRefreshReportsASourceFailure(t *testing.T) {
	source := &fakeLoreSource{err: errors.New("no canon")}
	embedder := &countingEmbedder{name: "fake"}
	refresher := loreRefresherOf(source, embedder)
	if _, err := refresher.Refresh(context.Background()); err == nil {
		t.Fatal("the source failure is not reported")
	}
	if embedder.calls != 0 {
		t.Fatalf("embedding calls = %d, want none without documents", embedder.calls)
	}
}
