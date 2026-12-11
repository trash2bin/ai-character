// Тесты осей, метки, лимитов и затухания: границы диапазона и порог записи в журнал.
package mood

import (
	"math"
	"testing"
	"time"
)

func TestApplyKeepsAxesInRange(t *testing.T) {
	before := Axes{Valence: 0.95, Energy: 0.05, Tension: 0.5}
	after, applied := Apply(before, Delta{Valence: 0.5, Energy: -0.5, Tension: 0.1}, Limits{MaxDelta: 1})
	if after.Valence != 1 || after.Energy != 0 {
		t.Fatalf("after = %+v", after)
	}
	if math.Abs(applied.Valence-0.05) > 1e-9 || math.Abs(applied.Energy+0.05) > 1e-9 {
		t.Fatalf("applied = %+v", applied)
	}
}

func TestApplyCutsDeltaToTheLimit(t *testing.T) {
	before := Axes{Valence: 0.5, Energy: 0.5, Tension: 0.5}
	after, applied := Apply(before, Delta{Valence: 0.9, Energy: -0.9, Tension: 0.01}, Limits{MaxDelta: 0.15})
	if math.Abs(applied.Valence-0.15) > 1e-9 || math.Abs(applied.Energy+0.15) > 1e-9 {
		t.Fatalf("applied = %+v", applied)
	}
	if math.Abs(after.Valence-0.65) > 1e-9 || math.Abs(after.Energy-0.35) > 1e-9 {
		t.Fatalf("after = %+v", after)
	}
}

func TestApplyEventIgnoresTheLimit(t *testing.T) {
	before := Axes{Valence: 0.5, Energy: 0.5, Tension: 0.5}
	after, applied := ApplyEvent(before, Delta{Valence: -0.4})
	if math.Abs(after.Valence-0.1) > 1e-9 || math.Abs(applied.Valence+0.4) > 1e-9 {
		t.Fatalf("after = %+v, applied = %+v", after, applied)
	}
}

func TestLabelFollowsThresholds(t *testing.T) {
	cases := []struct {
		axes  Axes
		label string
	}{
		{Axes{Valence: 0.8, Energy: 0.6, Tension: 0.2}, "хорошо и спокойно"},
		{Axes{Valence: 0.65, Energy: 0.5, Tension: 0.4}, "хорошо и спокойно"},
		{Axes{Valence: 0.62, Energy: 0.5, Tension: 0.5}, "скорее хорошо"},
		{Axes{Valence: 0.5, Energy: 0.5, Tension: 0.7}, "напряжённо"},
		{Axes{Valence: 0.5, Energy: 0.3, Tension: 0.5}, "ровно, но устало"},
		{Axes{Valence: 0.5, Energy: 0.5, Tension: 0.5}, "ровно"},
		{Axes{Valence: 0.35, Energy: 0.5, Tension: 0.65}, "раздражённо"},
		{Axes{Valence: 0.35, Energy: 0.5, Tension: 0.5}, "скорее нехорошо"},
		{Axes{Valence: 0.1, Energy: 0.5, Tension: 0.5}, "тяжело"},
	}
	for _, item := range cases {
		if got := Label(item.axes); got != item.label {
			t.Fatalf("axes %+v: label %q, want %q", item.axes, got, item.label)
		}
	}
}

func TestDecayPullsToBaselineAndWritesOnce(t *testing.T) {
	baseline := Axes{Valence: 0.5, Energy: 0.5, Tension: 0.3}
	state := State{Axes: Axes{Valence: 0.9, Energy: 0.5, Tension: 0.3}, Baseline: baseline, UpdatedAt: time.Now()}
	day := state.UpdatedAt.Add(24 * time.Hour)
	after, delta, journal := Decay(state, day, 12*time.Hour, 0.02)
	if !journal {
		t.Fatal("a day of idling must reach the journal")
	}
	if after.Axes.Valence >= 0.7 || after.Axes.Valence < baseline.Valence {
		t.Fatalf("after a day valence = %v, want closer to the baseline %v", after.Axes.Valence, baseline.Valence)
	}
	if delta.Valence >= 0 {
		t.Fatalf("delta = %+v, want a fall towards the baseline", delta)
	}
}

func TestDecayBelowThresholdSkipsTheJournal(t *testing.T) {
	state := State{
		Axes:      Axes{Valence: 0.7, Energy: 0.5, Tension: 0.3},
		Baseline:  Axes{Valence: 0.5, Energy: 0.5, Tension: 0.3},
		UpdatedAt: time.Now(),
	}
	after, _, journal := Decay(state, state.UpdatedAt.Add(2*time.Minute), 12*time.Hour, 0.02)
	if journal {
		t.Fatal("a couple of minutes must not reach the journal")
	}
	if after.Axes.Valence >= state.Axes.Valence {
		t.Fatalf("valence %v did not move towards the baseline", after.Axes.Valence)
	}
}

func TestValidateRequiresReasonAndEventRef(t *testing.T) {
	if err := Validate(Change{Source: SourceTool}); err == nil {
		t.Fatal("empty reason accepted")
	}
	if err := Validate(Change{Source: SourceEvent, Reason: "событие"}); err == nil {
		t.Fatal("event change without a reference accepted")
	}
	if err := Validate(Change{Source: "dream", Reason: "причина"}); err == nil {
		t.Fatal("unknown source accepted")
	}
	if err := Validate(Change{Source: SourceTool, Reason: "разговор задел"}); err != nil {
		t.Fatalf("valid change rejected: %v", err)
	}
}
