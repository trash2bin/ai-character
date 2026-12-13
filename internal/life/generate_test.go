// Тесты генерации подробности: тишина, один прогон на слот, отказ и сбой закрывают слот.
package life

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/jobs"
)

type fakeGenerationStore struct {
	mu       sync.Mutex
	canon    Canon
	seen     map[string]time.Time
	claimed  bool
	claimErr error
	attempts []string
	reasons  []string
	slots    []time.Time
	notes    []string
	noteRefs []string
	noteErr  error
}

func (f *fakeGenerationStore) LifeCanon(_ context.Context, _, _ string) (Canon, error) {
	return f.canon, nil
}

func (f *fakeGenerationStore) LastLifeOccurrences(_ context.Context, _ string) (map[string]time.Time, error) {
	return f.seen, nil
}

func (f *fakeGenerationStore) ClaimLifeGeneration(_ context.Context, _ string, _ time.Time) (bool, error) {
	return f.claimed, f.claimErr
}

func (f *fakeGenerationStore) CloseLifeGeneration(_ context.Context, _ string, slot time.Time, outcome GenerationOutcome, reason, noteText, noteRef string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.slots = append(f.slots, slot)
	f.attempts = append(f.attempts, string(outcome))
	f.reasons = append(f.reasons, reason)
	if f.noteErr != nil {
		return 0, f.noteErr
	}
	if noteText == "" {
		return 0, nil
	}
	f.notes = append(f.notes, noteText)
	f.noteRefs = append(f.noteRefs, noteRef)
	return int64(len(f.notes)), nil
}

type fakeRunner struct {
	mu     sync.Mutex
	calls  []jobs.Spec
	answer string
	err    error
	wait   bool
}

func (f *fakeRunner) Run(ctx context.Context, spec jobs.Spec) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, spec)
	f.mu.Unlock()
	if f.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(f.answer), nil
}

func (f *fakeRunner) specs() []jobs.Spec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]jobs.Spec(nil), f.calls...)
}

var testNow = time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)

func testCanon() Canon {
	return Canon{
		Character: "Нина Ковалёва, помощник киномеханика",
		Places:    []Place{{Slug: "avrora", Name: "Кинотеатр «Аврора»"}},
		Friends:   []Friend{{Slug: "marina", Name: "Марина"}},
		Events:    []Occurrence{{EventID: "remont-kresla", Text: "Вывезли кресла."}},
	}
}

func testGenerator(store *fakeGenerationStore, runner *fakeRunner) *Generator {
	return &Generator{
		Store:       store,
		Runner:      runner,
		CharacterID: "character-1",
		Quiet:       2 * time.Hour,
		Timeout:     time.Second,
		Location:    time.UTC,
		Clock:       func() time.Time { return testNow },
	}
}

func quietStore() *fakeGenerationStore {
	return &fakeGenerationStore{
		canon:   testCanon(),
		seen:    map[string]time.Time{"remont-kresla": testNow.Add(-5 * time.Hour)},
		claimed: true,
	}
}

func TestGeneratorWritesTheNoteIntoTheHiddenStream(t *testing.T) {
	store := quietStore()
	runner := &fakeRunner{answer: `{"text":"Вымыла подоконник в зале.","place":"avrora","friends":["marina"],"event_ref":"remont-kresla"}`}

	generated, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1")
	if !ok {
		t.Fatal("detail was not generated")
	}
	if generated.Detail.Place != "avrora" || len(generated.Detail.Friends) != 1 || generated.Detail.EventRef != "remont-kresla" {
		t.Fatalf("detail = %+v", generated.Detail)
	}
	slot := SlotOf(testNow, time.UTC)
	if generated.Ref != GeneratedRef(slot) {
		t.Fatalf("ref = %q, want the slot reference", generated.Ref)
	}
	if len(store.notes) != 1 || store.noteRefs[0] != generated.Ref {
		t.Fatalf("notes = %v, refs = %v", store.notes, store.noteRefs)
	}
	for _, part := range []string{"Вымыла подоконник в зале.", "место: avrora", "рядом: marina"} {
		if !strings.Contains(store.notes[0], part) {
			t.Fatalf("note %q is missing %q", store.notes[0], part)
		}
	}
	if len(store.attempts) != 1 || store.attempts[0] != string(GenerationGenerated) {
		t.Fatalf("attempts = %v", store.attempts)
	}
	if store.slots[0] != SlotOf(testNow, time.UTC) {
		t.Fatalf("closed slot = %s, want the current hour", store.slots[0])
	}
	specs := runner.specs()
	if len(specs) != 1 || specs[0].Kind != "life" || specs[0].ConversationID != "conv-1" {
		t.Fatalf("specs = %+v", specs)
	}
	if specs[0].Result.Name != createEventName {
		t.Fatalf("tool = %q, want %q", specs[0].Result.Name, createEventName)
	}
}

// пока события наступают, модель ничего не придумывает
func TestGeneratorKeepsSilenceWhileEventsHappen(t *testing.T) {
	store := quietStore()
	store.seen = map[string]time.Time{"remont-kresla": testNow.Add(-time.Hour)}
	runner := &fakeRunner{answer: `{"text":"Было."}`}

	if _, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1"); ok {
		t.Fatal("detail appeared during an eventful hour")
	}
	if len(runner.specs()) != 0 {
		t.Fatalf("runs = %d, want none", len(runner.specs()))
	}
}

// слот закрыт прошлой попыткой: второй прогон не запускается
func TestGeneratorRunsOncePerSlot(t *testing.T) {
	store := quietStore()
	store.claimed = false
	runner := &fakeRunner{answer: `{"text":"Было."}`}

	if _, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1"); ok {
		t.Fatal("detail appeared in a closed slot")
	}
	if len(runner.specs()) != 0 {
		t.Fatalf("runs = %d, want none", len(runner.specs()))
	}
}

// отказ модели закрывает слот и не создаёт заметку
func TestGeneratorRefusalClosesTheSlot(t *testing.T) {
	store := quietStore()
	runner := &fakeRunner{answer: `{"none":true}`}

	if _, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1"); ok {
		t.Fatal("refusal produced a detail")
	}
	if len(store.notes) != 0 {
		t.Fatalf("notes = %v, want none", store.notes)
	}
	if len(store.attempts) != 1 || store.attempts[0] != string(GenerationRefused) {
		t.Fatalf("attempts = %v", store.attempts)
	}
}

// сбой прогона закрывает слот и не роняет ход
func TestGeneratorFailureClosesTheSlot(t *testing.T) {
	store := quietStore()
	runner := &fakeRunner{err: errors.New("job session failed: turns exhausted")}

	if _, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1"); ok {
		t.Fatal("failed run produced a detail")
	}
	if len(store.notes) != 0 || len(store.attempts) != 1 || store.attempts[0] != string(GenerationFailed) {
		t.Fatalf("notes = %v, attempts = %v", store.notes, store.attempts)
	}
	if !strings.Contains(store.reasons[0], "turns exhausted") {
		t.Fatalf("reason = %q", store.reasons[0])
	}
}

// выдуманная ссылка не доходит до заметки, даже если прогон вернул её как результат
func TestGeneratorRejectsInventedReferences(t *testing.T) {
	for name, answer := range map[string]string{
		"place":  `{"text":"Гуляла по Марсу.","place":"mars"}`,
		"friend": `{"text":"Гуляла с Олей.","friends":["olya"]}`,
		"event":  `{"text":"До сих пор чиню кресла.","event_ref":"remont-vitrin"}`,
	} {
		t.Run(name, func(t *testing.T) {
			store := quietStore()
			runner := &fakeRunner{answer: answer}
			if _, ok := testGenerator(store, runner).Maybe(context.Background(), "conv-1"); ok {
				t.Fatal("invented reference produced a detail")
			}
			if len(store.notes) != 0 {
				t.Fatalf("notes = %v, want none", store.notes)
			}
			if len(store.attempts) != 1 || store.attempts[0] != string(GenerationFailed) {
				t.Fatalf("attempts = %v", store.attempts)
			}
		})
	}
}

// срок генерации ограничен отдельным таймаутом: зависший прогон не держит ход
func TestGeneratorGivesUpAfterTheTimeout(t *testing.T) {
	store := quietStore()
	runner := &fakeRunner{wait: true}
	generator := testGenerator(store, runner)
	generator.Timeout = 20 * time.Millisecond

	started := time.Now()
	if _, ok := generator.Maybe(context.Background(), "conv-1"); ok {
		t.Fatal("hung run produced a detail")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("generation waited %s", elapsed)
	}
	if len(store.notes) != 0 || len(store.attempts) != 1 || store.attempts[0] != string(GenerationFailed) {
		t.Fatalf("notes = %v, attempts = %v", store.notes, store.attempts)
	}
}

// канон уходит в промпт слагами и названиями: другого словаря у модели нет
func TestGenerationPromptCarriesTheCanon(t *testing.T) {
	prompt, err := generationPrompt(testCanon(), testNow, time.UTC)
	if err != nil {
		t.Fatalf("generation prompt: %v", err)
	}
	for _, part := range []string{"Ты — Нина Ковалёва, помощник киномеханика.", "avrora — Кинотеатр «Аврора»", "marina — Марина", "remont-kresla — Вывезли кресла.", "4 марта, 12:30"} {
		if !strings.Contains(prompt, part) {
			t.Fatalf("prompt is missing %q:\n%s", part, prompt)
		}
	}
}
