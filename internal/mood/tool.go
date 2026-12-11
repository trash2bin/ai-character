// Тул set_mood: единственный путь модели к осям настроения, с обязательной причиной словами.
package mood

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

const (
	setMoodName    = "set_mood"
	setMoodTimeout = 5_000
)

// Changer применяет изменение и отдаёт состояние после него.
type Changer interface {
	ChangeMood(ctx context.Context, characterID string, change Change, settings Settings) (State, Delta, bool, error)
}

type setMoodArgs struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
	Reason  string  `json:"reason"`
}

// SetMoodSchema требует причину и запрещает лишние поля: иначе модель считает, что её учли.
func SetMoodSchema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["reason"],
  "properties": {
    "valence": {"type": "number", "minimum": -1, "maximum": 1, "description": "сдвиг «насколько хорошо», минус вниз"},
    "energy": {"type": "number", "minimum": -1, "maximum": 1, "description": "сдвиг бодрости"},
    "tension": {"type": "number", "minimum": -1, "maximum": 1, "description": "сдвиг натянутости"},
    "reason": {"type": "string", "minLength": 1, "maxLength": 200, "description": "короткая фраза о том, что задело"}
  }
}`)
}

// NewTool собирает тул под конкретного персонажа: ядро не знает, чьё это настроение.
func NewTool(characterID string, changer Changer, settings Settings, callLimit int) tools.Builder {
	return func(core.SessionRef) tools.Handler {
		return &setMoodHandler{characterID: characterID, changer: changer, settings: settings, callLimit: callLimit}
	}
}

type setMoodHandler struct {
	characterID string
	changer     Changer
	settings    Settings
	callLimit   int
}

func (h *setMoodHandler) Def() core.ToolDef {
	limit := h.callLimit
	return core.ToolDef{
		Name:          setMoodName,
		Description:   "Сдвинуть своё настроение, когда разговор заметно задел. Причина обязательна и пишется словами.",
		InputSchema:   SetMoodSchema(),
		TimeoutMillis: setMoodTimeout,
		CallLimit:     &limit,
	}
}

func (h *setMoodHandler) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	change, err := ParseSetMood(args)
	if err != nil {
		return nil, err
	}
	change.Source = SourceTool
	state, applied, changed, err := h.changer.ChangeMood(ctx, h.characterID, change, h.settings)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errors.New("mood was not changed")
	}
	return json.Marshal(struct {
		Valence float64 `json:"valence"`
		Energy  float64 `json:"energy"`
		Tension float64 `json:"tension"`
		Label   string  `json:"label"`
		Applied Delta   `json:"applied"`
	}{
		Valence: state.Axes.Valence,
		Energy:  state.Axes.Energy,
		Tension: state.Axes.Tension,
		Label:   Label(state.Axes),
		Applied: applied,
	})
}

// ParseSetMood проверяет аргументы до записи: причина обязательна, лишние поля отклоняются.
func ParseSetMood(args json.RawMessage) (Change, error) {
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	var parsed setMoodArgs
	if err := decoder.Decode(&parsed); err != nil {
		return Change{}, fmt.Errorf("arguments are not valid: %w", err)
	}
	if parsed.Reason == "" {
		return Change{}, ErrEmptyReason
	}
	delta := Delta{Valence: parsed.Valence, Energy: parsed.Energy, Tension: parsed.Tension}
	if delta == (Delta{}) {
		return Change{}, errors.New("at least one axis must move")
	}
	for name, value := range map[string]float64{"valence": delta.Valence, "energy": delta.Energy, "tension": delta.Tension} {
		if value < -1 || value > 1 {
			return Change{}, fmt.Errorf("%s is outside -1..1", name)
		}
	}
	return Change{Reason: parsed.Reason, Delta: delta}, nil
}
