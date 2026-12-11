// Настроение: три оси 0..1, метка по порогам и затухание к базовой линии.
package mood

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Source перечисляет причины изменения: другого пути к осям нет.
type Source string

const (
	SourceTool  Source = "tool"
	SourceEvent Source = "event"
	SourceTime  Source = "time"
	SourceReset Source = "reset"
	SourceAdmin Source = "admin"
)

// Axes это состояние в шкале 0..1; дельты отдельным типом, чтобы их не путали местами.
type Axes struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
}

// Delta несёт смещение осей; знак значит направление, а не итоговое значение.
type Delta struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
}

// State это оси на момент чтения вместе с базовой линией из темперамента.
type State struct {
	Axes      Axes
	Baseline  Axes
	UpdatedAt time.Time
}

// Change это запись журнала: что, почему, из чего и во что.
type Change struct {
	Source    Source
	Reason    string
	SourceRef string
	Delta     Delta
	Before    Axes
	After     Axes
	At        time.Time
}

// Limits держит оба предела: за вызов и по диапазону шкалы.
type Limits struct {
	MaxDelta float64
}

// Settings это объявленные скорость возврата и порог записи в журнал.
type Settings struct {
	HalfLife         time.Duration
	MaxDeltaPerTurn  float64
	JournalThreshold float64
}

// ErrEmptyReason не даёт журналу потерять объяснение.
var ErrEmptyReason = errors.New("reason is required")

// Clamp возвращает значение внутри шкалы: граница ближе, чем выход за неё.
func Clamp(value float64) float64 {
	return math.Min(1, math.Max(0, value))
}

// Apply сдвигает оси, урезает дельту до лимита и держит шкалу.
func Apply(before Axes, delta Delta, limits Limits) (Axes, Delta) {
	applied := Delta{
		Valence: clampDelta(delta.Valence, limits.MaxDelta),
		Energy:  clampDelta(delta.Energy, limits.MaxDelta),
		Tension: clampDelta(delta.Tension, limits.MaxDelta),
	}
	after := Axes{
		Valence: Clamp(before.Valence + applied.Valence),
		Energy:  Clamp(before.Energy + applied.Energy),
		Tension: Clamp(before.Tension + applied.Tension),
	}
	// фактическое смещение считается по итогу: у границы оно меньше запрошенного
	return after, Delta{
		Valence: after.Valence - before.Valence,
		Energy:  after.Energy - before.Energy,
		Tension: after.Tension - before.Tension,
	}
}

// ApplyEvent применяет влияние события без лимита за вызов: его задаёт автор события.
func ApplyEvent(before Axes, delta Delta) (Axes, Delta) {
	after := Axes{
		Valence: Clamp(before.Valence + delta.Valence),
		Energy:  Clamp(before.Energy + delta.Energy),
		Tension: Clamp(before.Tension + delta.Tension),
	}
	return after, Delta{
		Valence: after.Valence - before.Valence,
		Energy:  after.Energy - before.Energy,
		Tension: after.Tension - before.Tension,
	}
}

// Decay тянет оси к базовой линии за прошедшее время; порог решает, писать ли журнал.
func Decay(state State, now time.Time, halfLife time.Duration, threshold float64) (State, Delta, bool) {
	elapsed := now.Sub(state.UpdatedAt)
	if elapsed <= 0 || halfLife <= 0 {
		return state, Delta{}, false
	}
	// за каждые полпериода остаётся половина расстояния до базовой линии
	keep := math.Pow(0.5, elapsed.Hours()/halfLife.Hours())
	axes := Axes{
		Valence: state.Baseline.Valence + (state.Axes.Valence-state.Baseline.Valence)*keep,
		Energy:  state.Baseline.Energy + (state.Axes.Energy-state.Baseline.Energy)*keep,
		Tension: state.Baseline.Tension + (state.Axes.Tension-state.Baseline.Tension)*keep,
	}
	delta := Delta{
		Valence: axes.Valence - state.Axes.Valence,
		Energy:  axes.Energy - state.Axes.Energy,
		Tension: axes.Tension - state.Axes.Tension,
	}
	moved := math.Max(math.Abs(delta.Valence), math.Max(math.Abs(delta.Energy), math.Abs(delta.Tension)))
	next := State{Axes: axes, Baseline: state.Baseline, UpdatedAt: now}
	return next, delta, moved >= threshold
}

// Label переводит оси в слова: числа в контекст не попадают.
func Label(axes Axes) string {
	switch {
	case axes.Valence >= 0.65 && axes.Energy >= 0.5 && axes.Tension <= 0.4:
		return "хорошо и спокойно"
	case axes.Valence >= 0.6 && axes.Energy >= 0.45:
		return "скорее хорошо"
	case axes.Valence >= 0.45 && axes.Tension >= 0.65:
		return "напряжённо"
	case axes.Valence >= 0.45 && axes.Energy <= 0.35:
		return "ровно, но устало"
	case axes.Valence >= 0.45:
		return "ровно"
	case axes.Valence >= 0.3 && axes.Tension >= 0.6:
		return "раздражённо"
	case axes.Valence >= 0.3:
		return "скорее нехорошо"
	default:
		return "тяжело"
	}
}

// Validate проверяет запись журнала до вставки: пустая причина до базы не доходит.
func Validate(change Change) error {
	if change.Reason == "" {
		return ErrEmptyReason
	}
	switch change.Source {
	case SourceTool, SourceEvent, SourceTime, SourceReset, SourceAdmin:
	default:
		return fmt.Errorf("unknown source %q", change.Source)
	}
	if change.Source == SourceEvent && change.SourceRef == "" {
		return errors.New("event change needs a reference")
	}
	return nil
}

func clampDelta(value, limit float64) float64 {
	if limit <= 0 {
		return value
	}
	return math.Max(-limit, math.Min(limit, value))
}
