// Генерация подробности в тишине: вложенный прогон ядра, результат уходит только в скрытую заметку.
package life

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/trash2bin/ai-character/internal/jobs"
)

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
	if err := g.close(ctx, conversationID, slot, GenerationGenerated, "", detailNote(detail), ref); err != nil {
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
	answer, err := g.Runner.Run(runCtx, jobs.Spec{
		Kind:           "life",
		ConversationID: conversationID,
		SystemPrompt:   generationSystem,
		Prompt:         generationPrompt(canon, now, g.location()),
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

const generationSystem = `Ты придумываешь, что случилось с персонажем, пока с ним не разговаривали. Пиши от первого лица, коротко и бытово: одна-две фразы. Опирайся только на перечисленные места, людей и прошлые события. Ты не пишешь сообщение человеку: подробность уходит в заметки. Если ничего правдоподобного не было, верни none. Результат верни вызовом инструмента.`

func generationPrompt(canon Canon, now time.Time, location *time.Location) string {
	var text strings.Builder
	if canon.Character != "" {
		text.WriteString("Ты — " + canon.Character + ".\n")
	}
	if len(canon.Places) > 0 {
		text.WriteString("Места (slug — название):\n")
		for _, place := range canon.Places {
			text.WriteString("- " + place.Slug + " — " + place.Name + "\n")
		}
	}
	if len(canon.Friends) > 0 {
		text.WriteString("Люди (slug — имя):\n")
		for _, friend := range canon.Friends {
			text.WriteString("- " + friend.Slug + " — " + friend.Name + "\n")
		}
	}
	if len(canon.Events) > 0 {
		text.WriteString("Прошлые события:\n")
		for _, occurrence := range canon.Events {
			text.WriteString("- " + occurrence.EventID + " — " + occurrence.Text + "\n")
		}
	}
	text.WriteString("Сейчас " + humanTime(now.In(location)) + ".\n")
	text.WriteString("Придумай одну подробность за последние несколько часов.")
	return text.String()
}

var months = [...]string{
	"января", "февраля", "марта", "апреля", "мая", "июня",
	"июля", "августа", "сентября", "октября", "ноября", "декабря",
}

func humanTime(at time.Time) string {
	return fmt.Sprintf("%d %s, %02d:%02d", at.Day(), months[at.Month()-1], at.Hour(), at.Minute())
}

// GeneratedRef это ссылка на слот генерации: повторная запись в тот же час отклоняется индексом заметок.
func GeneratedRef(slot time.Time) string {
	return "life:generated@" + slot.UTC().Format(time.RFC3339)
}

// подробность в заметке: текст, место и люди слагами, потому что другого словаря у модели нет.
func detailNote(detail Detail) string {
	parts := []string{detail.Text}
	if detail.Place != "" {
		parts = append(parts, "место: "+detail.Place)
	}
	if len(detail.Friends) > 0 {
		parts = append(parts, "рядом: "+strings.Join(detail.Friends, ", "))
	}
	return strings.Join(parts, "; ")
}
