// Генерация подробности в тишине: вложенный прогон ядра, результат уходит только в скрытую заметку.
package life

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"text/template"
	"time"

	"github.com/trash2bin/ai-character/internal/jobs"
)

//go:embed prompts/*.tmpl
var prompts embed.FS

// инструкция модели лежит файлом на английском: контент приходит из канона.
const generationSystemFile = "prompts/generation.tmpl"

// контекст генерации это данные канона, а не инструкция: подписи остаются на языке персонажа.
const generationContextFile = "prompts/context.tmpl"

// скрытая заметка тоже текст для модели: её подписи лежат файлом.
const detailNoteFile = "prompts/note.tmpl"

// сколько прошлых событий видит модель: больше не нужно, а промпт растёт.
const CanonEvents = 10

// запись журнала короткая: отдельный срок нужен, чтобы она пережила отмену хода.
const closeTimeout = 5 * time.Second

// исход попытки: строка журнала закрывает слот от повторного прогона.
type GenerationOutcome string

const (
	GenerationInProgress GenerationOutcome = "in_progress"
	GenerationGenerated  GenerationOutcome = "generated"
	GenerationRefused    GenerationOutcome = "refused"
	GenerationFailed     GenerationOutcome = "failed"
)

// Place и Friend это канон, на который модели разрешено ссылаться.
type Place struct {
	Slug string
	Name string
}

type Friend struct {
	Slug string
	Name string
}

// Canon вход генерации: кто персонаж, места, люди и последние наступившие события.
type Canon struct {
	// Character это строка о персонаже: без неё модель пишет о нём в чужом роде
	Character string
	Places    []Place
	Friends   []Friend
	Events    []Occurrence
}

// Generated принятая подробность вместе со ссылкой на слот: по ней же пишется журнал настроения.
type Generated struct {
	Detail Detail
	Ref    string
}

// JobRunner запускает вложенный прогон ядра.
type JobRunner interface {
	Run(ctx context.Context, spec jobs.Spec) (json.RawMessage, error)
}

type GenerationStore interface {
	LifeCanon(ctx context.Context, characterID, conversationID string) (Canon, error)
	LastLifeOccurrences(ctx context.Context, conversationID string) (map[string]time.Time, error)
	ClaimLifeGeneration(ctx context.Context, conversationID string, slot time.Time) (bool, error)
	// CloseLifeGeneration пишет заметку и исход одной транзакцией; пустой текст оставляет попытку без заметки
	CloseLifeGeneration(ctx context.Context, conversationID string, slot time.Time, outcome GenerationOutcome, reason, noteText, noteRef string) (int64, error)
}

// Generator придумывает подробность, когда канон молчит дольше Quiet.
type Generator struct {
	Store       GenerationStore
	Runner      JobRunner
	CharacterID string
	Quiet       time.Duration
	Timeout     time.Duration
	Location    *time.Location
	Clock       func() time.Time
	Log         *slog.Logger
}

// Maybe возвращает подробность, если она появилась в этом слоте. Ошибки не выходят наружу:
// генерация не имеет права мешать ходу.
func (g *Generator) Maybe(ctx context.Context, conversationID string) (Generated, bool) {
	// нулевая тишина выключает генерацию: иначе подробность появлялась бы на каждом ходу
	if g == nil || g.Store == nil || g.Runner == nil || g.CharacterID == "" || conversationID == "" || g.Quiet <= 0 {
		return Generated{}, false
	}
	now := g.now()
	slot := SlotOf(now, g.location())
	if !g.quiet(ctx, conversationID, now) {
		return Generated{}, false
	}
	claimed, err := g.Store.ClaimLifeGeneration(ctx, conversationID, slot)
	if err != nil {
		g.log().Warn("life generation is not claimed", "conversation_id", conversationID, "error", err)
		return Generated{}, false
	}
	// слот закрыт прошлой попыткой: иначе каждая реплика стоила бы отдельного прогона
	if !claimed {
		return Generated{}, false
	}
	detail, err := g.generate(ctx, conversationID, now)
	if err != nil {
		g.log().Warn("life detail is not generated", "conversation_id", conversationID, "error", err)
		_ = g.close(ctx, conversationID, slot, GenerationFailed, err.Error(), "", "")
		return Generated{}, false
	}
	if detail.None {
		_ = g.close(ctx, conversationID, slot, GenerationRefused, "model said nothing happened", "", "")
		return Generated{}, false
	}
	ref := GeneratedRef(slot)
	note, err := detailNote(detail)
	if err != nil {
		g.log().Warn("life detail is not saved", "conversation_id", conversationID, "error", err)
		_ = g.close(ctx, conversationID, slot, GenerationFailed, err.Error(), "", "")
		return Generated{}, false
	}
	if err := g.close(ctx, conversationID, slot, GenerationGenerated, "", note, ref); err != nil {
		g.log().Warn("life detail is not saved", "conversation_id", conversationID, "error", err)
		return Generated{}, false
	}
	return Generated{Detail: detail, Ref: ref}, true
}

func (g *Generator) generate(ctx context.Context, conversationID string, now time.Time) (Detail, error) {
	canon, err := g.Store.LifeCanon(ctx, g.CharacterID, conversationID)
	if err != nil {
		return Detail{}, fmt.Errorf("life canon: %w", err)
	}
	known := knownOf(canon)
	result, err := CreateEventSpec(known)
	if err != nil {
		return Detail{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, g.timeout())
	defer cancel()
	system, err := generationSystem()
	if err != nil {
		return Detail{}, err
	}
	prompt, err := generationPrompt(canon, now, g.location())
	if err != nil {
		return Detail{}, err
	}
	answer, err := g.Runner.Run(runCtx, jobs.Spec{
		Kind:           "life",
		ConversationID: conversationID,
		SystemPrompt:   system,
		Prompt:         prompt,
		Result:         result,
	})
	if err != nil {
		return Detail{}, fmt.Errorf("generation run: %w", err)
	}
	return ParseCreateEvent(answer, known)
}

// тишина считается по последнему наступившему событию: у диалога без событий она наступила сразу.
func (g *Generator) quiet(ctx context.Context, conversationID string, now time.Time) bool {
	seen, err := g.Store.LastLifeOccurrences(ctx, conversationID)
	if err != nil {
		g.log().Warn("last life occurrences are not read", "conversation_id", conversationID, "error", err)
		return false
	}
	var last time.Time
	for _, at := range seen {
		if at.After(last) {
			last = at
		}
	}
	return now.Sub(last) >= g.Quiet
}

// запись журнала не должна отменяться обрывом клиента: слот обязан закрыться с исходом.
func (g *Generator) close(ctx context.Context, conversationID string, slot time.Time, outcome GenerationOutcome, reason, noteText, noteRef string) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	if _, err := g.Store.CloseLifeGeneration(writeCtx, conversationID, slot, outcome, reason, noteText, noteRef); err != nil {
		g.log().Warn("life generation is not closed", "conversation_id", conversationID, "error", err)
		return err
	}
	return nil
}

func (g *Generator) now() time.Time {
	if g.Clock == nil {
		return time.Now()
	}
	return g.Clock()
}

func (g *Generator) location() *time.Location {
	if g.Location == nil {
		return time.UTC
	}
	return g.Location
}

func (g *Generator) timeout() time.Duration {
	if g.Timeout <= 0 {
		return 20 * time.Second
	}
	return g.Timeout
}

func (g *Generator) log() *slog.Logger {
	if g.Log == nil {
		return slog.Default()
	}
	return g.Log
}

// knownOf переводит канон в словарь тула: ссылка на выдуманную сущность отклоняется.
func knownOf(canon Canon) Known {
	known := Known{
		Places:  make([]string, 0, len(canon.Places)),
		Friends: make([]string, 0, len(canon.Friends)),
		Events:  make([]string, 0, len(canon.Events)),
	}
	for _, place := range canon.Places {
		known.Places = append(known.Places, place.Slug)
	}
	for _, friend := range canon.Friends {
		known.Friends = append(known.Friends, friend.Slug)
	}
	for _, occurrence := range canon.Events {
		known.Events = append(known.Events, occurrence.EventID)
	}
	return known
}

// generationSystem читает инструкцию из файла: правка текста не трогает код.
func generationSystem() (string, error) {
	text, err := prompts.ReadFile(generationSystemFile)
	if err != nil {
		return "", fmt.Errorf("read generation system prompt: %w", err)
	}
	return strings.TrimSpace(string(text)), nil
}

// generationPrompt собирает данные канона в контекст: инструкция к ним не относится.
func generationPrompt(canon Canon, now time.Time, location *time.Location) (string, error) {
	text, err := prompts.ReadFile(generationContextFile)
	if err != nil {
		return "", fmt.Errorf("read generation context prompt: %w", err)
	}
	tmpl, err := template.New("context").Parse(string(text))
	if err != nil {
		return "", fmt.Errorf("parse generation context: %w", err)
	}
	view := struct {
		Canon
		When string
	}{Canon: canon, When: humanTime(now.In(location))}
	var out strings.Builder
	if err := tmpl.Execute(&out, view); err != nil {
		return "", fmt.Errorf("render generation context: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
}

// GeneratedRef это ссылка на слот генерации: повторная запись в тот же час отклоняется индексом заметок.
func GeneratedRef(slot time.Time) string {
	return "life:generated@" + slot.UTC().Format(time.RFC3339)
}

// detailNote собирает скрытую заметку: текст, место и люди слагами, потому что другого словаря у модели нет.
func detailNote(detail Detail) (string, error) {
	text, err := prompts.ReadFile(detailNoteFile)
	if err != nil {
		return "", fmt.Errorf("read detail note: %w", err)
	}
	tmpl, err := template.New("note").Funcs(template.FuncMap{"join": strings.Join}).Parse(string(text))
	if err != nil {
		return "", fmt.Errorf("parse detail note: %w", err)
	}
	var out strings.Builder
	if err := tmpl.Execute(&out, detail); err != nil {
		return "", fmt.Errorf("render detail note: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
}
