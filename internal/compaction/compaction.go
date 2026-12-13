// Производный контекст диалога: что уходит модели вместо всего лога.
// Сводка, хвост и заметки собираются здесь, хранение остаётся у pgstore.
package compaction

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/trash2bin/agentygo/core"
)

// символы считаются по рунам: байты на кириллице дают двойной пересчёт.
const (
	runesPerToken      = 3
	summaryThreadRunes = 120
)

var (
	// сводки нет и она не нужна: диалог короткий.
	ErrNotNeeded = errors.New("compaction is not needed")

	// сжатие уже идёт или диалог занят.
	ErrBusy = errors.New("compaction is already running")

	// модель не вернула годную сводку.
	ErrInvalidSummary = errors.New("summary is not valid")

	// ручной запуск на слишком коротком отрезке: сводка и хвост займут не меньше него.
	ErrNothingToCompact = errors.New("there is nothing to compact")

	// активная сводка одна, откатывать некуда.
	ErrNoPreviousSummary = errors.New("there is no previous summary")
)

// то, что персонаж обещал или ждёт.
type Thread struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Status   string `json:"status"`
	SinceSeq int64  `json:"since_seq"`
}

// покрывает видимые сообщения до covers_until_seq включительно.
type Summary struct {
	ID             int64
	Narrative      string
	OpenThreads    []Thread
	CoversUntilSeq int64
	Model          string
	CreatedAt      time.Time
}

// текст сводки для поиска: повествование и открытые нити вместе.
func summaryText(summary Summary) string {
	text := strings.TrimSpace(summary.Narrative)
	for _, thread := range summary.OpenThreads {
		text += "\n" + thread.Text
	}
	return strings.TrimSpace(text)
}

// скрытая заметка: модель видит, человек нет.
type Note struct {
	Seq       int64
	Kind      string
	Text      string
	SourceRef string
}

// реплика лога вместе с номером и происхождением.
type Message struct {
	Seq     int64
	Message core.Message
	Source  string
}

// диалог из страницы фонового тика.
type IdleConversation struct {
	ID              string
	UpdatedAtMillis int64
}

// место, с которого тик продолжает обход.
type IdleCursor struct {
	UpdatedAtMillis int64
	ID              string
}

// одна попытка сжатия: триггер, объёмы, модель, стоимость и результат.
type Run struct {
	ID           int64
	Trigger      string
	BeforeTokens int
	AfterTokens  int
	SummaryID    int64
	Model        string
	CostUSD      float64
	Error        string
	At           time.Time
}

const (
	TriggerHard   = "hard"
	TriggerSoft   = "soft"
	TriggerManual = "manual"
)

// пороги связаны между собой, иначе сжатие запускается по кругу.
type Settings struct {
	SoftTokens       int
	HardTokens       int
	TailMessages     int
	TailBudgetTokens int
	MaxNotes         int
	MaxThreads       int
	MaxNarrative     int
	Idle             time.Duration
	Tick             time.Duration
	Model            string
}

// умолчания повторяют конфигурацию: ими пользуется хранилище, если пороги ему не передали.
func DefaultSettings() Settings {
	return Settings{
		SoftTokens: 30000, HardTokens: 40000,
		TailMessages: 20, TailBudgetTokens: 10000,
		MaxNotes: 20, MaxThreads: 10, MaxNarrative: 1200,
		Idle: 30 * time.Minute, Tick: 5 * time.Minute,
	}
}

// отказ старта вместо тихой работы с порогами, которые не сходятся.
func (s Settings) Validate() error {
	switch {
	case s.SoftTokens <= 0:
		return errors.New("compaction: soft threshold must be positive")
	case s.HardTokens < s.SoftTokens+s.TailBudgetTokens:
		return fmt.Errorf("compaction: hard threshold %d is below soft %d plus tail budget %d", s.HardTokens, s.SoftTokens, s.TailBudgetTokens)
	case s.TailBudgetTokens <= 0:
		return errors.New("compaction: tail budget must be positive")
	case s.TailBudgetTokens > s.SoftTokens/2:
		return fmt.Errorf("compaction: tail budget %d is more than half of soft threshold %d", s.TailBudgetTokens, s.SoftTokens)
	case s.TailMessages <= 0:
		return errors.New("compaction: tail message count must be positive")
	case s.MaxNotes <= 0 || s.MaxThreads <= 0 || s.MaxNarrative <= 0:
		return errors.New("compaction: summary limits must be positive")
	case s.Idle < 0 || s.Tick <= 0:
		return errors.New("compaction: idle and tick must be set")
	}
	return nil
}

// оценка объёма в токенах: точный счёт даёт провайдер, здесь нужен порядок величины.
func Tokens(text string) int {
	runes := utf8.RuneCountInString(text)
	return (runes + runesPerToken - 1) / runesPerToken
}

func tokensOf(messages []core.Message) int {
	total := 0
	for _, message := range messages {
		total += Tokens(Text(message))
	}
	return total
}

// Текстовые части реплики: по ним считается объём и строится пересказ.
func Text(message core.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		text.WriteString(part.Text)
	}
	return text.String()
}

// Объём того, что реально уйдёт модели. Заметки входят в промпт блоком и отдельно не считаются.
func Estimate(prompt string, summary *Summary, tail []core.Message) int {
	total := Tokens(prompt)
	if summary != nil {
		total += Tokens(SummaryText(*summary))
	}
	return total + tokensOf(tail)
}

// Потолок непокрытого отрезка в запросе: предохранитель на случай, когда сжатие не может помочь.
// Это не порог сжатия, а предел того, что вообще отправляется модели.
const HistoryGuardTokens = 60_000

// Верхняя граница объёма сводки: пересказ и незакрытые линии.
func SummaryReserve(settings Settings) int {
	threads := settings.MaxThreads * summaryThreadRunes
	return Tokens(strings.Repeat("я", settings.MaxNarrative+threads))
}

// Последние сообщения в пределах числа и бюджета, что сработает раньше.
// Свежая реплика остаётся всегда: хвост без неё бесполезен.
func Tail(messages []core.Message, maxMessages, budgetTokens int) []core.Message {
	if len(messages) == 0 {
		return nil
	}
	// нулевое ограничение значит «без ограничения», а не «ничего не брать»
	if maxMessages <= 0 {
		maxMessages = len(messages)
	}
	if budgetTokens <= 0 {
		budgetTokens = math.MaxInt
	}
	start := len(messages)
	used := 0
	for start > 0 && len(messages)-start < maxMessages {
		cost := Tokens(Text(messages[start-1]))
		if used+cost > budgetTokens {
			break
		}
		used += cost
		start--
	}
	if start >= len(messages) {
		// бюджет не вместил даже последнее сообщение: оно важнее бюджета
		start = len(messages) - 1
		for start > 0 && orphaned(messages, start) {
			start--
		}
		return messages[start:]
	}
	// резка не должна разрывать пару «вызов инструмента и его результат»:
	// иначе во главе хвоста окажется результат без вызова, и провайдер откажет запросу
	for start < len(messages) && orphaned(messages, start) {
		start++
	}
	if start >= len(messages) {
		// предел важнее пары: пара тянет за собой вызов, и хвост остаётся непустым
		start = len(messages) - 1
		for start > 0 && orphaned(messages, start) {
			start--
		}
	}
	return messages[start:]
}

// Реплика потеряла начало пары «вызов и результат».
func orphaned(messages []core.Message, start int) bool {
	if messages[start].Role == core.RoleTool {
		return true
	}
	return start > 0 && callsTools(messages[start-1])
}

func callsTools(message core.Message) bool {
	for _, part := range message.Parts {
		if part.ToolCall != nil {
			return true
		}
	}
	return false
}

// Сводка в том виде, в каком её видит модель: без чисел и служебных полей.
func SummaryText(summary Summary) string {
	var text strings.Builder
	text.WriteString("Что было раньше в этом разговоре:\n")
	text.WriteString(summary.Narrative)
	if len(summary.OpenThreads) > 0 {
		text.WriteString("\nНезакрытые линии:")
		for _, thread := range summary.OpenThreads {
			text.WriteString("\n- ")
			text.WriteString(thread.Text)
		}
	}
	return text.String()
}

// Синтетическое сообщение истории: в лог оно не пишется.
func SummaryMessage(summary Summary) core.Message {
	return core.Message{
		Role:  core.RoleSystem,
		Parts: []core.Part{{Kind: "text", Text: SummaryText(summary)}},
	}
}

// История для модели: сводка первой, за ней несжатый хвост.
func Assemble(summary *Summary, tail []core.Message) []core.Message {
	if summary == nil {
		return tail
	}
	messages := make([]core.Message, 0, len(tail)+1)
	messages = append(messages, SummaryMessage(*summary))
	return append(messages, tail...)
}

// Заметки для блока промпта: порядок появления сохраняется.
func NoteLines(notes []Note, limit int) []string {
	if limit > 0 && len(notes) > limit {
		notes = notes[len(notes)-limit:]
	}
	lines := make([]string, 0, len(notes))
	for _, note := range notes {
		if strings.TrimSpace(note.Text) == "" {
			continue
		}
		lines = append(lines, note.Text)
	}
	return lines
}
