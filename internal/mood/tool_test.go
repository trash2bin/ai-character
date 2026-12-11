// Тесты тула настроения: причина обязательна, лишние поля и нулевые дельты отклоняются.
package mood

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/trash2bin/agentygo/core"
)

type fakeChanger struct {
	change Change
	err    error
}

func (f *fakeChanger) ChangeMood(_ context.Context, _ string, change Change, _ Settings) (State, Delta, bool, error) {
	f.change = change
	if f.err != nil {
		return State{}, Delta{}, false, f.err
	}
	// хранилище режет дельту: тул обязан отвечать фактическим смещением
	return State{Axes: Axes{Valence: 0.7, Energy: 0.5, Tension: 0.3}}, Delta{Valence: 0.15}, true, nil
}

func TestSetMoodRequiresReason(t *testing.T) {
	if _, err := ParseSetMood(json.RawMessage(`{"valence":0.1}`)); !errors.Is(err, ErrEmptyReason) {
		t.Fatalf("parse = %v, want ErrEmptyReason", err)
	}
}

func TestSetMoodRejectsExtraFields(t *testing.T) {
	if _, err := ParseSetMood(json.RawMessage(`{"valence":0.1,"reason":"задело","mood":"радость"}`)); err == nil {
		t.Fatal("extra field accepted")
	}
}

func TestSetMoodRejectsEmptyDelta(t *testing.T) {
	if _, err := ParseSetMood(json.RawMessage(`{"reason":"задело"}`)); err == nil {
		t.Fatal("call without any movement accepted")
	}
}

func TestSetMoodRejectsDeltaOutsideRange(t *testing.T) {
	if _, err := ParseSetMood(json.RawMessage(`{"valence":2,"reason":"задело"}`)); err == nil {
		t.Fatal("delta outside -1..1 accepted")
	}
}

func TestSetMoodReturnsTheNewState(t *testing.T) {
	changer := &fakeChanger{}
	handler := NewTool("nina", changer, Settings{MaxDeltaPerTurn: 0.15}, 3)(core.SessionRef{})
	if handler.Def().Name != setMoodName || handler.Def().CallLimit == nil || *handler.Def().CallLimit != 3 {
		t.Fatalf("definition = %+v", handler.Def())
	}
	raw, err := handler.Execute(context.Background(), json.RawMessage(`{"valence":-0.1,"reason":"разговор задел"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var answer struct {
		Label   string `json:"label"`
		Applied Delta  `json:"applied"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if answer.Label != Label(Axes{Valence: 0.7, Energy: 0.5, Tension: 0.3}) {
		t.Fatalf("label = %q", answer.Label)
	}
	if answer.Applied.Valence != 0.15 {
		t.Fatalf("applied = %+v, want the actual movement", answer.Applied)
	}
	if changer.change.Source != SourceTool || changer.change.Reason != "разговор задел" {
		t.Fatalf("change = %+v", changer.change)
	}
}
