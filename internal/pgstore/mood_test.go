// Интеграционные тесты настроения: журнал, повтор события, затухание и сброс.
package pgstore

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	kstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/mood"
)

func seededMood(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	snapshot := loadSeed(t)
	if _, _, err := s.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed character: %v", err)
	}
	return snapshot.Profile.ID
}

func TestMoodBaselineComesFromTemperament(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	snapshot := loadSeed(t)
	state, err := store.MoodState(ctx, id)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	baseline := snapshot.Profile.Temperament.Baseline
	if math.Abs(state.Baseline.Valence-baseline.Valence) > 1e-9 || math.Abs(state.Baseline.Tension-baseline.Tension) > 1e-9 {
		t.Fatalf("baseline = %+v, want %+v", state.Baseline, baseline)
	}
}

func TestMoodChangeCutsTheDeltaAndWritesTheJournal(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	before, err := store.MoodState(ctx, id)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	after, applied, changed, err := store.ChangeMood(ctx, id, mood.Change{
		Source: mood.SourceTool,
		Reason: "разговор задел",
		Delta:  mood.Delta{Valence: 0.9},
	}, store.mood)
	if err != nil {
		t.Fatalf("change: %v", err)
	}
	if !changed {
		t.Fatal("change not applied")
	}
	if math.Abs(applied.Valence-store.mood.MaxDeltaPerTurn) > 1e-9 {
		t.Fatalf("applied = %+v, want the turn limit reported", applied)
	}
	if math.Abs(after.Axes.Valence-(before.Axes.Valence+store.mood.MaxDeltaPerTurn)) > 1e-9 {
		t.Fatalf("valence = %v, want the turn limit applied", after.Axes.Valence)
	}
	journal, err := store.MoodJournal(ctx, id, 5)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if len(journal) != 1 || journal[0].Reason != "разговор задел" || journal[0].Source != mood.SourceTool {
		t.Fatalf("journal = %+v", journal)
	}
}

func TestMoodEventIsAppliedOnceAndIgnoresTheTurnLimit(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	before, err := store.MoodState(ctx, id)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	change := mood.Change{
		Source:    mood.SourceEvent,
		Reason:    "в подвале нашли плёнку",
		SourceRef: "life:arhiv-korobka@2026-03-04T12:00:00Z",
		Delta:     mood.Delta{Valence: -0.4},
	}
	after, _, changed, err := store.ChangeMood(ctx, id, change, store.mood)
	if err != nil {
		t.Fatalf("apply event: %v", err)
	}
	if !changed {
		t.Fatal("event not applied")
	}
	if math.Abs(after.Axes.Valence-(before.Axes.Valence-0.4)) > 1e-9 {
		t.Fatalf("valence = %v, the event impact must not be cut", after.Axes.Valence)
	}
	again, _, changed, err := store.ChangeMood(ctx, id, change, store.mood)
	if err != nil {
		t.Fatalf("apply event again: %v", err)
	}
	if changed {
		t.Fatal("the same event changed the mood twice")
	}
	if math.Abs(again.Axes.Valence-after.Axes.Valence) > 1e-6 {
		t.Fatalf("valence = %v after a repeat, want %v", again.Axes.Valence, after.Axes.Valence)
	}
	journal, err := store.MoodJournal(ctx, id, 5)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if len(journal) != 1 || journal[0].SourceRef != change.SourceRef {
		t.Fatalf("journal = %+v", journal)
	}
}

func TestMoodDecayPullsBackAndIsJournalled(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	if _, _, _, err := store.ChangeMood(ctx, id, mood.Change{
		Source: mood.SourceTool,
		Reason: "разговор задел",
		Delta:  mood.Delta{Valence: 0.15, Tension: 0.15},
	}, store.mood); err != nil {
		t.Fatalf("change: %v", err)
	}
	// сутки простоя: строка отодвигается в прошлое, чтобы затухание стало заметным
	if _, err := store.pool.Exec(ctx,
		`update character_mood set updated_at = now() - interval '24 hours' where character_id = $1`, id); err != nil {
		t.Fatalf("age the mood: %v", err)
	}
	state, err := store.MoodState(ctx, id)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if math.Abs(state.Axes.Valence-state.Baseline.Valence) > 0.1 {
		t.Fatalf("valence = %v, want closer to the baseline %v", state.Axes.Valence, state.Baseline.Valence)
	}
	journal, err := store.MoodJournal(ctx, id, 5)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	decayed := 0
	for _, entry := range journal {
		if entry.Source == mood.SourceTime {
			decayed++
		}
	}
	if decayed != 1 {
		t.Fatalf("decay entries = %d, want exactly one", decayed)
	}
}

func TestMoodResetKeepsTheHistory(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	if _, _, _, err := store.ChangeMood(ctx, id, mood.Change{
		Source: mood.SourceTool,
		Reason: "разговор задел",
		Delta:  mood.Delta{Valence: 0.15},
	}, store.mood); err != nil {
		t.Fatalf("change: %v", err)
	}
	state, _, changed, err := store.ChangeMood(ctx, id, mood.Change{Source: mood.SourceReset, Reason: "сброс"}, store.mood)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if !changed {
		t.Fatal("reset not applied")
	}
	if math.Abs(state.Axes.Valence-state.Baseline.Valence) > 1e-9 {
		t.Fatalf("valence = %v, want the baseline %v", state.Axes.Valence, state.Baseline.Valence)
	}
	journal, err := store.MoodJournal(ctx, id, 5)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if len(journal) != 2 {
		t.Fatalf("journal entries = %d, want the reset and the earlier change", len(journal))
	}
}

func TestMoodJournalRejectsAChangeWithoutReason(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	if _, _, _, err := store.ChangeMood(ctx, id, mood.Change{Source: mood.SourceTool}, store.mood); !errors.Is(err, mood.ErrEmptyReason) {
		t.Fatalf("change without a reason = %v, want ErrEmptyReason", err)
	}
}

func TestMoodOfAnUnknownCharacterIsNotFound(t *testing.T) {
	store := newStore(t)
	if _, err := store.MoodState(context.Background(), "nobody"); !errors.Is(err, kstore.ErrNotFound) {
		t.Fatalf("state = %v, want ErrNotFound", err)
	}
}

// два одновременных чтения дают одну запись о затухании, а не две
func TestMoodDecayIsWrittenOnceUnderConcurrentReads(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	if _, _, _, err := store.ChangeMood(ctx, id, mood.Change{
		Source: mood.SourceTool,
		Reason: "разговор задел",
		Delta:  mood.Delta{Valence: 0.15},
	}, store.mood); err != nil {
		t.Fatalf("change: %v", err)
	}
	if _, err := store.pool.Exec(ctx,
		`update character_mood set updated_at = now() - interval '12 hours' where character_id = $1`, id); err != nil {
		t.Fatalf("age the mood: %v", err)
	}
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := store.MoodState(ctx, id)
			done <- err
		}()
	}
	for i := 0; i < 4; i++ {
		if err := <-done; err != nil {
			t.Fatalf("state: %v", err)
		}
	}
	journal, err := store.MoodJournal(ctx, id, 10)
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	decayed := 0
	for _, entry := range journal {
		if entry.Source == mood.SourceTime {
			decayed++
		}
	}
	if decayed != 1 {
		t.Fatalf("decay entries = %d, want exactly one", decayed)
	}
}

// настроение не переписывает канон: версия профиля и черты остаются прежними
func TestMoodDoesNotTouchTheProfile(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	before, err := store.LoadSnapshot(ctx, id, 1)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, _, _, err := store.ChangeMood(ctx, id, mood.Change{
			Source: mood.SourceTool,
			Reason: "разговор задел",
			Delta:  mood.Delta{Valence: -0.1},
		}, store.mood); err != nil {
			t.Fatalf("change %d: %v", i, err)
		}
	}
	after, err := store.LoadSnapshot(ctx, id, 1)
	if err != nil {
		t.Fatalf("snapshot again: %v", err)
	}
	version, err := store.CurrentVersion(ctx, id)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if version != 1 {
		t.Fatalf("version = %d, mood must not create a new canon version", version)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mood changed the canon")
	}
}

// затухание не подменяет причину: модель видит, что именно сдвинуло настроение
func TestDecayKeepsTheReasonOfTheChange(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	id := seededMood(t, store)
	service := &mood.Service{Store: store, CharacterID: id, Settings: mood.Settings{
		HalfLife: time.Hour, MaxDeltaPerTurn: 0.3, JournalThreshold: 0.001,
	}}
	if _, _, err := service.ApplyEvent(ctx, "life:e1@slot", "смена закрыла сеанс", mood.Delta{Valence: 0.4}); err != nil {
		t.Fatalf("apply event: %v", err)
	}
	// затухание пишет запись времени: она не должна стать причиной
	if _, err := store.MoodState(ctx, id); err != nil {
		t.Fatalf("state: %v", err)
	}
	line, err := store.MoodLine(ctx, id)
	if err != nil {
		t.Fatalf("line: %v", err)
	}
	if line.Reason != "смена закрыла сеанс" {
		t.Fatalf("reason = %q, want the event", line.Reason)
	}
}
