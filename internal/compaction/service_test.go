// Тесты сжатия: триггеры, единственный прогон, запись журнала и откат.
package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/meter"

	"github.com/trash2bin/ai-character/internal/jobs"
)

type fakeStore struct {
	mu       sync.Mutex
	summary  *Summary
	previous []Summary
	messages []Message
	runs     []Run
	idle     bool
	active   bool
	locked   bool
	nextID   int64
}

func (f *fakeStore) ActiveSummary(context.Context, string) (Summary, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.summary == nil {
		return Summary{}, false, nil
	}
	return *f.summary, true, nil
}

func (f *fakeStore) UncoveredMessages(_ context.Context, _ string, after int64) ([]Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	uncovered := make([]Message, 0, len(f.messages))
	for _, message := range f.messages {
		if message.Seq > after {
			uncovered = append(uncovered, message)
		}
	}
	return uncovered, nil
}

func (f *fakeStore) SaveSummary(_ context.Context, _ string, summary Summary, coversUntil int64) (Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	if f.summary != nil {
		f.previous = append(f.previous, *f.summary)
	}
	summary.ID = f.nextID
	summary.CoversUntilSeq = coversUntil
	f.summary = &summary
	return summary, nil
}

func (f *fakeStore) RollbackSummary(context.Context, string) (Summary, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.previous) == 0 {
		return Summary{}, false, nil
	}
	previous := f.previous[len(f.previous)-1]
	f.previous = f.previous[:len(f.previous)-1]
	f.summary = &previous
	return previous, true, nil
}

func (f *fakeStore) SaveRun(_ context.Context, _ string, run Run) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run.ID = int64(len(f.runs) + 1)
	f.runs = append(f.runs, run)
	return run.ID, nil
}

func (f *fakeStore) Runs(context.Context, string, int) ([]Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs, nil
}

func (f *fakeStore) SummaryMissing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.summary == nil
}

func (f *fakeStore) Idle(context.Context, string, time.Duration) (bool, error) { return f.idle, nil }

func (f *fakeStore) IdleConversations(context.Context, time.Time, IdleCursor, int) ([]IdleConversation, error) {
	return nil, nil
}

func (f *fakeStore) UncoveredCount(_ context.Context, _ string, after int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, message := range f.messages {
		if message.Seq > after && message.Message.Role != core.RoleSystem {
			count++
		}
	}
	return count, nil
}

func (f *fakeStore) SessionActive(context.Context, string) (bool, error) { return f.active, nil }

func (f *fakeStore) SessionCost(context.Context, string) (float64, error) { return 0.5, nil }

func (f *fakeStore) TryLock(context.Context, string) (func(), bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked {
		return nil, false, nil
	}
	f.locked = true
	return func() {
		f.mu.Lock()
		f.locked = false
		f.mu.Unlock()
	}, true, nil
}

type fakeRunner struct {
	mu      sync.Mutex
	calls   []jobs.Spec
	block   chan struct{}
	summary string
	err     error
}

func (f *fakeRunner) Run(_ context.Context, spec jobs.Spec) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, spec)
	block, err, summary := f.block, f.err, f.summary
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	if err != nil {
		return nil, err
	}
	threads := []map[string]any{{"text": "обещала рассказать про кино", "status": "open", "since_seq": 1}}
	return json.Marshal(map[string]any{"narrative": summary, "open_threads": threads})
}

func newService(store Store, runner Runner, settings Settings) *Service {
	return &Service{
		Store:    store,
		Runner:   runner,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Settings: settings,
	}
}

func testSettings() Settings {
	return Settings{
		SoftTokens: 300, HardTokens: 600,
		TailMessages: 2, TailBudgetTokens: 120,
		MaxNotes: 20, MaxThreads: 2, MaxNarrative: 60,
		Idle: 30 * time.Minute, Tick: time.Minute,
	}
}

// диалог на десять реплик: сводка покрывает всё, кроме хвоста
func filledStore(t *testing.T) *fakeStore {
	t.Helper()
	store := &fakeStore{}
	for i := 1; i <= 10; i++ {
		role := core.RoleUser
		if i%2 == 0 {
			role = core.RoleAssistant
		}
		store.messages = append(store.messages, Message{
			Seq:     int64(i),
			Message: core.Message{Role: role, Parts: []core.Part{{Kind: "text", Text: strings.Repeat("я", 150)}}},
		})
	}
	return store
}

func TestHardTriggerCompactsAndJournals(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были"}
	service := newService(store, runner, testSettings())
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if store.summary == nil {
		t.Fatal("summary is not saved")
	}
	// покрытие стыкуется с началом хвоста: два сообщения остались дословно
	if store.summary.CoversUntilSeq != 8 {
		t.Fatalf("covers until %d, want 8", store.summary.CoversUntilSeq)
	}
	if len(store.runs) != 1 || store.runs[0].Trigger != TriggerHard || store.runs[0].Error != "" {
		t.Fatalf("runs = %+v", store.runs)
	}
	// сжатие это один прогон модели: второго прохода за подсказкой больше нет
	if len(runner.calls) != 1 || runner.calls[0].Kind != "compaction" {
		t.Fatalf("calls = %+v", runner.calls)
	}
	// в промпте суммаризатора есть отрезок с номерами сообщений
	if !strings.Contains(runner.calls[0].Prompt, "[1] человек") {
		t.Fatalf("summarizer prompt has no transcript: %s", runner.calls[0].Prompt)
	}
}

func TestSoftTriggerWaitsForIdle(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были"}
	service := newService(store, runner, testSettings())
	store.idle = false
	if err := service.MaybeCompact(context.Background(), "c1"); !errors.Is(err, ErrNotNeeded) {
		t.Fatalf("fresh dialog: %v", err)
	}
	if store.summary != nil {
		t.Fatal("summary appeared without idle")
	}
	store.idle = true
	// объём держится ниже жёсткого порога: сработать должен мягкий триггер
	if err := service.MaybeCompact(context.Background(), "c1"); err != nil {
		t.Fatalf("idle dialog: %v", err)
	}
	if len(store.runs) != 1 || store.runs[0].Trigger != TriggerSoft {
		t.Fatalf("runs = %+v", store.runs)
	}
	if store.runs[0].AfterTokens == 0 {
		t.Fatal("the run has no volume after compaction")
	}
}

func TestShortDialogIsLeftAlone(t *testing.T) {
	store := &fakeStore{messages: []Message{{Seq: 1, Message: core.Message{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "привет"}}}}}}
	service := newService(store, &fakeRunner{}, testSettings())
	if err := service.MaybeCompact(context.Background(), "c1"); !errors.Is(err, ErrNotNeeded) {
		t.Fatalf("short dialog: %v", err)
	}
}

func TestSecondRunIsRefusedWhileTheFirstIsRunning(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были", block: make(chan struct{})}
	service := newService(store, runner, testSettings())
	done := make(chan error, 1)
	go func() { done <- service.Compact(context.Background(), "c1", TriggerHard) }()
	// дождаться, пока первый прогон захватит диалог
	deadline := time.Now().Add(2 * time.Second)
	for service.inFlight("c1") == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := service.Compact(context.Background(), "c1", TriggerHard); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run: %v", err)
	}
	close(runner.block)
	if err := <-done; err != nil {
		t.Fatalf("first run: %v", err)
	}
	if len(store.runs) != 1 {
		t.Fatalf("runs = %d", len(store.runs))
	}
}

// промпт и хвост сами больше мягкого порога: сжатие ничего не изменит
// после сжатия оценка обязана упасть ниже мягкого порога
func TestEstimateDropsBelowSoftAfterCompaction(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	settings := testSettings()
	before := Estimate("", nil, messagesOf(store.messages))
	if before < settings.SoftTokens {
		t.Fatalf("fixture is too small: %d", before)
	}
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("compact: %v", err)
	}
	after := Estimate("", store.summary, nil)
	if after >= settings.SoftTokens {
		t.Fatalf("after = %d, want below soft %d", after, settings.SoftTokens)
	}
	// второй тик не запускает сжатие повторно
	if err := service.MaybeCompact(context.Background(), "c1"); !errors.Is(err, ErrNotNeeded) {
		t.Fatalf("second tick: %v", err)
	}
}

func TestCompactionIsSkippedWhenItCannotHelp(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	// хвост из двух сообщений по 50 токенов уже равен мягкому порогу
	service.Prompter = fixedPrompt{text: strings.Repeat("я", 900)}
	if err := service.Compact(context.Background(), "c1", TriggerHard); !errors.Is(err, ErrNotNeeded) {
		t.Fatalf("hopeless compaction: %v", err)
	}
	if store.summary != nil {
		t.Fatal("summary is written even though it cannot help")
	}
}

type fixedPrompt struct{ text string }

func (f fixedPrompt) Prompt(context.Context, string) (string, int, error) { return f.text, 1, nil }

func TestActiveSessionStopsCompaction(t *testing.T) {
	store := filledStore(t)
	store.active = true
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	if err := service.Compact(context.Background(), "c1", TriggerHard); !errors.Is(err, ErrBusy) {
		t.Fatalf("active session: %v", err)
	}
	if store.summary != nil {
		t.Fatal("summary appeared during a session")
	}
}

func TestFailedSummaryLeavesThePreviousOne(t *testing.T) {
	store := filledStore(t)
	memory := meter.NewMemory()
	service := newService(store, &fakeRunner{err: errors.New("gateway is down")}, testSettings())
	service.Meter = memory
	if err := service.Compact(context.Background(), "c1", TriggerHard); err == nil {
		t.Fatal("failure is not reported")
	}
	if store.summary != nil {
		t.Fatal("summary is applied after a failure")
	}
	if len(store.runs) != 1 || store.runs[0].Error == "" {
		t.Fatalf("runs = %+v", store.runs)
	}
	if got := memory.Labeled("compaction_failed", meter.Label{Key: "trigger", Value: TriggerHard}); got != 1 {
		t.Fatalf("failure metric = %v", got)
	}
}

// объём сводки ограничен: пересказ длиннее предела не применяется
func TestTooLongNarrativeIsRefused(t *testing.T) {
	settings := testSettings()
	settings.MaxNarrative = 10
	answer, _ := json.Marshal(map[string]any{"narrative": strings.Repeat("я", 11), "open_threads": []any{}})
	if _, err := ParseSummary(answer, settings); !errors.Is(err, ErrInvalidSummary) {
		t.Fatalf("long narrative: %v", err)
	}
	settings.MaxThreads = 1
	answer, _ = json.Marshal(map[string]any{
		"narrative": "ok",
		"open_threads": []map[string]any{
			{"text": "первая", "status": "open", "since_seq": 1},
			{"text": "вторая", "status": "open", "since_seq": 2},
		},
	})
	if _, err := ParseSummary(answer, settings); !errors.Is(err, ErrInvalidSummary) {
		t.Fatalf("too many threads: %v", err)
	}
}

func TestInvalidSummaryIsRefusedBySchema(t *testing.T) {
	settings := testSettings()
	answer := json.RawMessage(`{"narrative":"","open_threads":[]}`)
	if _, err := ParseSummary(answer, settings); !errors.Is(err, ErrInvalidSummary) {
		t.Fatalf("empty narrative: %v", err)
	}
	answer = json.RawMessage(`{"narrative":"ok","open_threads":[{"text":"x","status":"strange","since_seq":1}]}`)
	if _, err := ParseSummary(answer, settings); !errors.Is(err, ErrInvalidSummary) {
		t.Fatalf("unknown status: %v", err)
	}
	answer = json.RawMessage(`{"narrative":"ok","open_threads":[{"text":"x","status":"open","since_seq":1}],"extra":true}`)
	if _, err := ParseSummary(answer, settings); !errors.Is(err, ErrInvalidSummary) {
		t.Fatalf("unknown field: %v", err)
	}
}

func TestRollbackReturnsThePreviousSummary(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "первая"}, testSettings())
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("first: %v", err)
	}
	first := *store.summary
	store.messages = append(store.messages, Message{Seq: 11, Message: core.Message{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: strings.Repeat("я", 150)}}}})
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("second: %v", err)
	}
	if store.summary.Narrative != "первая" {
		t.Fatalf("second summary = %q", store.summary.Narrative)
	}
	rolled, err := service.Rollback(context.Background(), "c1")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// откат тоже попадает в журнал
	if last := store.runs[len(store.runs)-1]; last.Trigger != TriggerManual || last.SummaryID != rolled.ID {
		t.Fatalf("rollback run = %+v", last)
	}
	if rolled.CoversUntilSeq != first.CoversUntilSeq {
		t.Fatalf("rolled back to %d, want %d", rolled.CoversUntilSeq, first.CoversUntilSeq)
	}
	// лог не менялся: откат трогает только активную сводку
	if len(store.messages) != 11 {
		t.Fatalf("messages = %d", len(store.messages))
	}
}

func TestAwaitWaitsForTheRunningCompaction(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были", block: make(chan struct{})}
	service := newService(store, runner, testSettings())
	done := make(chan error, 1)
	go func() { done <- service.Compact(context.Background(), "c1", TriggerHard) }()
	deadline := time.Now().Add(2 * time.Second)
	for service.inFlight("c1") == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	waited := make(chan error, 1)
	go func() { waited <- service.Await(context.Background(), "c1") }()
	select {
	case err := <-waited:
		t.Fatalf("await returned before the compaction finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(runner.block)
	if err := <-done; err != nil {
		t.Fatalf("compact: %v", err)
	}
	if err := <-waited; err != nil {
		t.Fatalf("await: %v", err)
	}
}

type fakeIndexer struct {
	mu          sync.Mutex
	summaries   []string
	deactivated []string
	err         error
}

func (f *fakeIndexer) DeactivateSummary(_ context.Context, conversationID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deactivated = append(f.deactivated, conversationID)
	return f.err
}

func (f *fakeIndexer) IndexSummary(_ context.Context, conversationID string, summaryID int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.summaries = append(f.summaries, conversationID+":"+strconv.FormatInt(summaryID, 10)+"|"+text)
	return f.err
}

// сжатый разговор должен находиться поиском: иначе человек теряет память после сжатия
func TestCompactedSummaryGoesToTheSearchIndex(t *testing.T) {
	store := filledStore(t)
	indexer := &fakeIndexer{}
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	service.Indexer = indexer
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if len(indexer.summaries) != 1 {
		t.Fatalf("indexed = %v", indexer.summaries)
	}
	// повествование и открытые нити вместе: поиск должен находить обе части
	want := "c1:" + strconv.FormatInt(store.summary.ID, 10) + "|жили были\nобещала рассказать про кино"
	if indexer.summaries[0] != want {
		t.Fatalf("indexed = %q, want %q", indexer.summaries[0], want)
	}
}

// отказ индексации не отменяет сжатие и не роняет ход
func TestSummaryIndexingFailureDoesNotFailCompaction(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	service.Indexer = &fakeIndexer{err: errors.New("провайдер недоступен")}
	if err := service.Compact(context.Background(), "c1", TriggerHard); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if store.summary == nil || len(store.runs) != 1 || store.runs[0].Error != "" {
		t.Fatalf("summary = %+v, runs = %+v", store.summary, store.runs)
	}
}

// Ручной запуск не смотрит на мягкий порог: человек решает сам.
func TestManualCompactionRunsBelowTheSoftThreshold(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были"}
	settings := testSettings()
	settings.SoftTokens = 5000
	settings.HardTokens = 6000
	service := newService(store, runner, settings)
	if err := service.MaybeCompact(context.Background(), "c1"); !errors.Is(err, ErrNotNeeded) {
		t.Fatalf("automatic trigger on a small context: %v", err)
	}
	if err := service.CompactNow(context.Background(), "c1"); err != nil {
		t.Fatalf("manual compaction: %v", err)
	}
	if store.summary == nil {
		t.Fatal("summary is not saved")
	}
	if len(store.runs) != 1 || store.runs[0].Trigger != TriggerManual {
		t.Fatalf("runs = %+v", store.runs)
	}
}

// Слишком короткий отрезок не сжимается: сводка и хвост займут не меньше него.
func TestManualCompactionRefusesAShortSegment(t *testing.T) {
	tests := []struct {
		name     string
		messages int
		text     string
	}{
		{name: "по числу реплик", messages: 4, text: strings.Repeat("я", 150)},
		{name: "по объёму", messages: 10, text: "ок"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeStore{}
			for i := 1; i <= test.messages; i++ {
				store.messages = append(store.messages, Message{
					Seq:     int64(i),
					Message: core.Message{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: test.text}}},
				})
			}
			runner := &fakeRunner{summary: "жили были"}
			service := newService(store, runner, testSettings())
			err := service.CompactNow(context.Background(), "c1")
			if !errors.Is(err, ErrNothingToCompact) {
				t.Fatalf("short segment: %v", err)
			}
			if store.summary != nil || len(store.runs) != 0 || len(runner.calls) != 0 {
				t.Fatalf("compaction ran: summary %v, runs %+v, calls %d", store.summary, store.runs, len(runner.calls))
			}
		})
	}
}

// Состояние показывает объём, непокрытые реплики и границу сводки.
func TestStateShowsTheContextAndTheSummaryBoundary(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	before, err := service.State(context.Background(), "c1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if before.HasSummary || before.Uncovered != 10 || before.Estimate == 0 {
		t.Fatalf("state without a summary = %+v", before)
	}
	if before.TailMessages != 2 || before.SoftTokens != 300 {
		t.Fatalf("state has no settings: %+v", before)
	}
	if err := service.CompactNow(context.Background(), "c1"); err != nil {
		t.Fatalf("compact: %v", err)
	}
	after, err := service.State(context.Background(), "c1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if !after.HasSummary || after.SummaryCoversUntilSeq != 8 || after.Uncovered != 2 {
		t.Fatalf("state with a summary = %+v", after)
	}
	if after.Estimate >= before.Estimate {
		t.Fatalf("context did not shrink: %d -> %d", before.Estimate, after.Estimate)
	}
}

// Откат без предыдущей сводки это отдельный отказ, а не «нечего сжимать».
func TestRollbackWithoutPreviousSummaryIsItsOwnRefusal(t *testing.T) {
	store := filledStore(t)
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	if err := service.CompactNow(context.Background(), "c1"); err != nil {
		t.Fatalf("compact: %v", err)
	}
	_, err := service.Rollback(context.Background(), "c1")
	if !errors.Is(err, ErrNoPreviousSummary) {
		t.Fatalf("rollback of the only summary: %v", err)
	}
	if errors.Is(err, ErrNothingToCompact) || errors.Is(err, ErrNotNeeded) {
		t.Fatalf("rollback refusal is mixed with compaction refusals: %v", err)
	}
}

// Запуск из приёмки идёт в фоне: ответ не ждёт прогон модели.
func TestManualStartRunsInTheBackground(t *testing.T) {
	store := filledStore(t)
	runner := &fakeRunner{summary: "жили были", block: make(chan struct{})}
	service := newService(store, runner, testSettings())
	state, err := service.Start(context.Background(), "c1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !state.Running || state.Uncovered != 10 || state.Estimate == 0 {
		t.Fatalf("state after start = %+v", state)
	}
	// второй запуск при идущем прогоне отклоняется
	if _, err := service.Start(context.Background(), "c1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	close(runner.block)
	deadline := time.Now().Add(2 * time.Second)
	for store.SummaryMissing() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if store.SummaryMissing() {
		t.Fatal("the background run saved no summary")
	}
}

// Запуск из приёмки не идёт при активной сессии.
func TestManualStartRefusesWhileTheSessionIsRunning(t *testing.T) {
	store := filledStore(t)
	store.active = true
	service := newService(store, &fakeRunner{summary: "жили были"}, testSettings())
	if _, err := service.Start(context.Background(), "c1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("start during a session: %v", err)
	}
}
