// Тул create_life_event: единственный способ модели добавить подробность, и только в скрытую историю.
package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

const (
	createEventName    = "create_life_event"
	createEventTimeout = 5_000
)

// ограничивает стоимость вложенного прогона.
const CreateEventTurns = 5

// это канон, на который модели разрешено ссылаться: выдуманная ссылка отклоняется.
type Known struct {
	Places  []string
	Friends []string
	Events  []string
}

// это принятая подробность: она уходит в скрытую заметку и никогда в видимый лог.
type Detail struct {
	Text     string
	Place    string
	Friends  []string
	Impact   Impact
	EventRef string
	None     bool
}

// аргументы тула: всё необязательно, потому что вызов может сообщить «события нет».
type createEventArgs struct {
	None       bool     `json:"none,omitempty" jsonschema:"description=true если за это время ничего не произошло"`
	Text       string   `json:"text,omitempty" jsonschema:"description=что произошло одной-двумя фразами от первого лица"`
	Place      string   `json:"place,omitempty" jsonschema:"description=slug места из списка"`
	Friends    []string `json:"friends,omitempty" jsonschema:"maxItems=3,description=slug друзей из списка"`
	EventRef   string   `json:"event_ref,omitempty" jsonschema:"description=slug наступившего события из журнала"`
	MoodImpact impact   `json:"mood_impact,omitempty" jsonschema:"description=влияние на настроение"`
}

type impact struct {
	Valence float64 `json:"valence,omitempty" jsonschema:"minimum=-1,maximum=1,description=насколько хорошо"`
	Energy  float64 `json:"energy,omitempty" jsonschema:"minimum=-1,maximum=1,description=бодрость"`
	Tension float64 `json:"tension,omitempty" jsonschema:"minimum=-1,maximum=1,description=натянутость"`
}

var createEventSchema = tools.MustSchema[createEventArgs]()

// собирает тул под вложенный прогон: прогон один, поэтому приём один.
func CreateEventTool(known Known) (tools.Builder, *Collector) {
	collector := &Collector{}
	return func(core.SessionRef) tools.Handler {
		return createEventHandler{known: known, collector: collector}
	}, collector
}

type Collector struct {
	detail Detail
	found  bool
}

func (c *Collector) Detail() (Detail, bool) { return c.detail, c.found }

type createEventHandler struct {
	known     Known
	collector *Collector
}

func (h createEventHandler) Def() core.ToolDef {
	return core.ToolDef{
		Name:          createEventName,
		Description:   "Записать, что произошло с персонажем за это время. Если ничего не было, верни none.",
		InputSchema:   createEventSchema,
		TimeoutMillis: createEventTimeout,
	}
}

func (h createEventHandler) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	detail, err := ParseCreateEvent(args, h.known)
	if err != nil {
		return nil, err
	}
	h.collector.detail = detail
	h.collector.found = true
	if detail.None {
		return json.RawMessage(`{"ok":true,"saved":false}`), nil
	}
	return json.RawMessage(`{"ok":true,"saved":true}`), nil
}

// ParseCreateEvent проверяет аргументы до записи: лишние поля и выдуманные ссылки отклоняются.
func ParseCreateEvent(args json.RawMessage, known Known) (Detail, error) {
	parsed, err := tools.Decode[createEventArgs](args)
	if err != nil {
		return Detail{}, fmt.Errorf("arguments are not valid: %w", err)
	}
	if parsed.None {
		return Detail{None: true}, nil
	}
	if parsed.Text == "" {
		return Detail{}, errors.New("text is required unless none is true")
	}
	if parsed.Place != "" && !contains(known.Places, parsed.Place) {
		return Detail{}, fmt.Errorf("unknown place %q", parsed.Place)
	}
	if parsed.EventRef != "" && !contains(known.Events, parsed.EventRef) {
		return Detail{}, fmt.Errorf("unknown event %q", parsed.EventRef)
	}
	for _, friend := range parsed.Friends {
		if !contains(known.Friends, friend) {
			return Detail{}, fmt.Errorf("unknown friend %q", friend)
		}
	}
	detail := Detail{
		Text:     parsed.Text,
		Place:    parsed.Place,
		Friends:  parsed.Friends,
		EventRef: parsed.EventRef,
		Impact: Impact{
			Valence: parsed.MoodImpact.Valence,
			Energy:  parsed.MoodImpact.Energy,
			Tension: parsed.MoodImpact.Tension,
		},
	}
	if err := detail.validateImpact(); err != nil {
		return Detail{}, err
	}
	return detail, nil
}

func (d Detail) validateImpact() error {
	for name, value := range map[string]float64{"valence": d.Impact.Valence, "energy": d.Impact.Energy, "tension": d.Impact.Tension} {
		if value < -1 || value > 1 {
			return fmt.Errorf("%s is outside -1..1", name)
		}
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
