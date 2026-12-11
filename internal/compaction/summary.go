// Объявления вложенных прогонов сжатия: схема аргументов строится из типов, поэтому
// новый турн это ещё одна структура и ещё один turn, без рукописного JSON Schema.
package compaction

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/trash2bin/ai-character/internal/jobs"
)

// имена тулов, которыми прогоны отдают результат.
const (
	SaveSummaryTool = "save_summary"
	HintTool        = "note_important"
)

// аргументы тула сводки: значения проверяет summaryOf.
type summaryArgs struct {
	Narrative   string       `json:"narrative" jsonschema:"description=Связный пересказ разговора от третьего лица"`
	OpenThreads []threadArgs `json:"open_threads" jsonschema:"description=Линии разговора которые ещё не закрыты"`
}

type threadArgs struct {
	Text     string `json:"text" jsonschema:"description=Что осталось незакрытым"`
	Status   string `json:"status" jsonschema:"enum=open,enum=waiting,description=Ждёт ответа или просто тянется"`
	SinceSeq int64  `json:"since_seq" jsonschema:"minimum=1,description=Номер сообщения расшифровки с которого линия началась"`
}

// аргументы тула подсказки: в контекст они не попадают.
type hintArgs struct {
	Important []string `json:"important" jsonschema:"description=Что в этом отрезке важно не потерять"`
}

// Турн вложенного прогона: вид, системный промпт, задача и объявление результата.
type turn struct {
	Kind         string
	SystemPrompt string
	Prompt       string
	Result       jobs.ResultSpec
}

// Объявление тула сводки: лимиты проверяются по настройкам.
func SummarySpec(settings Settings) (jobs.ResultSpec, error) {
	return jobs.Result[summaryArgs](SaveSummaryTool,
		"Сохранить сводку разговора: пересказ и незакрытые линии.", 5000,
		func(in summaryArgs) error {
			_, err := summaryOf(in, settings)
			return err
		})
}

// Объявление тула подсказки перед сжатием.
func HintSpec() (jobs.ResultSpec, error) {
	return jobs.Result[hintArgs](HintTool,
		"Перечислить, что в этом отрезке разговора важно не потерять.", 5000, nil)
}

// Проверка объёма и формы: сводка сверх лимита не применяется.
func ParseSummary(args json.RawMessage, settings Settings) (Summary, error) {
	in, err := jobs.Decode[summaryArgs](args)
	if err != nil {
		return Summary{}, fmt.Errorf("%w: %w", ErrInvalidSummary, err)
	}
	return summaryOf(in, settings)
}

func summaryOf(in summaryArgs, settings Settings) (Summary, error) {
	narrative := strings.TrimSpace(in.Narrative)
	if narrative == "" {
		return Summary{}, fmt.Errorf("%w: narrative is empty", ErrInvalidSummary)
	}
	if len([]rune(narrative)) > settings.MaxNarrative {
		return Summary{}, fmt.Errorf("%w: narrative is longer than %d characters", ErrInvalidSummary, settings.MaxNarrative)
	}
	if len(in.OpenThreads) > settings.MaxThreads {
		return Summary{}, fmt.Errorf("%w: more than %d open threads", ErrInvalidSummary, settings.MaxThreads)
	}
	summary := Summary{Narrative: narrative, OpenThreads: make([]Thread, 0, len(in.OpenThreads))}
	for _, thread := range in.OpenThreads {
		text := strings.TrimSpace(thread.Text)
		if text == "" {
			return Summary{}, fmt.Errorf("%w: open thread has no text", ErrInvalidSummary)
		}
		if thread.Status != "open" && thread.Status != "waiting" {
			return Summary{}, fmt.Errorf("%w: open thread has status %q", ErrInvalidSummary, thread.Status)
		}
		if thread.SinceSeq <= 0 {
			return Summary{}, fmt.Errorf("%w: open thread has no place in the dialog", ErrInvalidSummary)
		}
		summary.OpenThreads = append(summary.OpenThreads, Thread{
			Text: text, Status: thread.Status, SinceSeq: thread.SinceSeq,
		})
	}
	return summary, nil
}

// Подсказка суммаризатору: в контекст она не попадает.
func ParseHints(args json.RawMessage) ([]string, error) {
	in, err := jobs.Decode[hintArgs](args)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSummary, err)
	}
	hints := make([]string, 0, len(in.Important))
	for _, hint := range in.Important {
		if text := strings.TrimSpace(hint); text != "" {
			hints = append(hints, text)
		}
	}
	return hints, nil
}
