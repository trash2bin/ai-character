// Публикация наступивших событий в видимый лог и хук перед стартом сессии.
package life

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/trash2bin/ai-character/internal/mood"
)

// схлопнутая строка ограничена, иначе неделя отсутствия превращается в простыню.
const (
	collapsedIntro  = "Пока тебя не было: "
	collapsedLimit  = 3
	collapsedLength = 400
)

// Publication это машинное сообщение с обязательной ссылкой на источник.
type Publication struct {
	Text      string
	SourceRef string
	EventID   string
	SlotAt    time.Time
}

// вид скрытой заметки: подробности события человеку не показываются.
const noteKind = "life"

// Writer вторая дверь записи: номер выдаёт приложение, вставка идемпотентна по источнику.
type Writer interface {
	AppendMachineMessage(ctx context.Context, conversationID string, publication Publication) (int64, bool, error)
	// MarkPublished закрывает событие без отдельного сообщения: оно ушло строкой остатка
	MarkPublished(ctx context.Context, conversationID string, occurrence Occurrence) error
	// SaveNote пишет подробности в скрытый поток; повтор по тому же источнику отклоняется
	SaveNote(ctx context.Context, conversationID, kind, text, sourceRef string) (int64, error)
}

type Publisher struct {
	Store Writer
}

// Publish пишет по сообщению на событие и одну строку на схлопнутый остаток.
func (p *Publisher) Publish(ctx context.Context, conversationID string, published, collapsed []Occurrence) (int, error) {
	written := 0
	for _, occurrence := range published {
		seq, inserted, err := p.Store.AppendMachineMessage(ctx, conversationID, Publication{
			Text:      occurrence.Text,
			SourceRef: SourceRef(occurrence),
			EventID:   occurrence.EventID,
			SlotAt:    occurrence.SlotAt,
		})
		if err != nil {
			return written, fmt.Errorf("publish %s: %w", occurrence.EventID, err)
		}
		if inserted && seq > 0 {
			written++
		}
		note, err := noteText(occurrence)
		if err != nil {
			return written, fmt.Errorf("note of %s: %w", occurrence.EventID, err)
		}
		if _, err := p.Store.SaveNote(ctx, conversationID, noteKind, note, SourceRef(occurrence)); err != nil {
			return written, fmt.Errorf("note %s: %w", occurrence.EventID, err)
		}
	}
	// строка остатка без единой публикации выглядела бы взятой из ниоткуда:
	// такие события остаются непомеченными и ждут следующей попытки
	if len(collapsed) == 0 || written == 0 {
		return written, nil
	}
	line := collapsedLine(collapsed)
	seq, inserted, err := p.Store.AppendMachineMessage(ctx, conversationID, Publication{
		Text:      line,
		SourceRef: collapsedRef(collapsed),
	})
	if err != nil {
		return written, fmt.Errorf("publish collapsed events: %w", err)
	}
	if inserted && seq > 0 {
		written++
	}
	// подробности остатка идут одной заметкой: строка в логе держит только первые фразы
	note, err := collapsedNote(collapsed)
	if err != nil {
		return written, fmt.Errorf("collapsed note: %w", err)
	}
	if _, err := p.Store.SaveNote(ctx, conversationID, noteKind, note, collapsedRef(collapsed)); err != nil {
		return written, fmt.Errorf("note of collapsed events: %w", err)
	}
	// схлопнутые события закрываются без своих сообщений: иначе следующий ход
	// опубликует их по отдельности и лимит паузы перестанет действовать
	for _, occurrence := range collapsed {
		if err := p.Store.MarkPublished(ctx, conversationID, occurrence); err != nil {
			return written, fmt.Errorf("mark collapsed %s: %w", occurrence.EventID, err)
		}
	}
	return written, nil
}

// ссылка на событие вместе со слотом: одно событие может наступить в разные дни.
func SourceRef(occurrence Occurrence) string {
	return "life:" + occurrence.EventID + "@" + occurrence.SlotAt.UTC().Format(time.RFC3339)
}

// догон отдаёт одни и те же события дважды: строка остатка не должна повторять ссылки.
func uniqueOccurrences(occurrences []Occurrence) []Occurrence {
	seen := make(map[string]bool, len(occurrences))
	unique := make([]Occurrence, 0, len(occurrences))
	for _, occurrence := range occurrences {
		ref := SourceRef(occurrence)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		unique = append(unique, occurrence)
	}
	return unique
}

// ссылка на остаток строится из всех его событий, поэтому повторный догон не перепишет строку.
func collapsedRef(collapsed []Occurrence) string {
	refs := make([]string, 0, len(collapsed))
	for _, occurrence := range collapsed {
		refs = append(refs, SourceRef(occurrence))
	}
	return "life:collapsed@" + strings.Join(refs, ",")
}

// подробности события: в лог идёт текст, а место и люди остаются в скрытой заметке.
func noteText(occurrence Occurrence) (string, error) {
	return detailNote(Detail{Text: occurrence.Text, Place: occurrence.PlaceSlug, Friends: occurrence.Friends})
}

// остаток получает одну заметку на все события, иначе неделя паузы забьёт блок заметок.
func collapsedNote(collapsed []Occurrence) (string, error) {
	texts := make([]string, 0, len(collapsed))
	for _, occurrence := range collapsed {
		text, err := noteText(occurrence)
		if err != nil {
			return "", err
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "; "), nil
}

// в строку идёт первая фраза каждого события: подробности живут в заметках, а не в логе.
func collapsedLine(collapsed []Occurrence) string {
	phrases := make([]string, 0, collapsedLimit)
	for _, occurrence := range collapsed {
		if len(phrases) == collapsedLimit {
			break
		}
		phrases = append(phrases, firstSentence(occurrence.Text))
	}
	line := collapsedIntro + strings.Join(phrases, "; ")
	if utf8.RuneCountInString(line) <= collapsedLength {
		return line
	}
	runes := []rune(line)
	return string(runes[:collapsedLength-1]) + "…"
}

func firstSentence(text string) string {
	for index, r := range text {
		if r == '.' || r == '!' || r == '?' {
			return strings.TrimSpace(text[:index+len(string(r))])
		}
	}
	return strings.TrimSpace(text)
}

// MoodSink получает влияние наступившего события ровно один раз.
type MoodSink interface {
	ApplyEvent(ctx context.Context, sourceRef, reason string, impact mood.Delta) (mood.State, bool, error)
}

// Engine связывает догон, настроение, публикацию и генерацию в одну точку перед стартом сессии.
type Engine struct {
	CatchUp   *Service
	Publisher *Publisher
	// Mood необязателен: без него события не двигают настроение.
	Mood MoodSink
	// Generator необязателен: без него в тишине подробность не появляется.
	Generator *Generator
	Log       *slog.Logger
}

// BeforeTurn никогда не мешает переписке: сбой жизни логируется, а ход идёт дальше.
func (e *Engine) BeforeTurn(ctx context.Context, conversationID string) {
	result, err := e.CatchUp.CatchUp(ctx, conversationID)
	if err != nil {
		e.log().Warn("life catch up failed", "conversation_id", conversationID, "error", err)
		return
	}
	e.after(ctx, conversationID, result)
}

// Advance проживает hours часов: события, настроение и публикации идут тем же путём.
func (e *Engine) Advance(ctx context.Context, conversationID string, hours int) (Result, error) {
	result, err := e.CatchUp.Advance(ctx, conversationID, hours)
	if err != nil {
		return Result{}, err
	}
	e.after(ctx, conversationID, result)
	return result, nil
}

func (e *Engine) after(ctx context.Context, conversationID string, result Result) {
	// влияние применяется ко всем наступившим событиям, включая внутренние
	if e.Mood != nil {
		for _, occurrence := range result.Occurred {
			if _, _, err := e.Mood.ApplyEvent(ctx, SourceRef(occurrence), occurrence.Text, mood.Delta{
				Valence: occurrence.Impact.Valence,
				Energy:  occurrence.Impact.Energy,
				Tension: occurrence.Impact.Tension,
			}); err != nil {
				e.log().Warn("life impact is not applied", "event", occurrence.EventID, "error", err)
			}
		}
	}
	e.publish(ctx, conversationID, result)
	e.generate(ctx, conversationID)
}

// публикуется всё непомеченное, включая отложенное прошлым ходом: лимит паузы
// применяется и к накопленному, иначе отложенные ходы обойдут его
func (e *Engine) publish(ctx context.Context, conversationID string, result Result) {
	pending := result.Published
	if left, err := e.CatchUp.Pending(ctx, conversationID); err != nil {
		e.log().Warn("pending life publications are not read", "conversation_id", conversationID, "error", err)
	} else {
		pending = left
	}
	published, collapsed := Split(pending, e.CatchUp.MaxPublications())
	collapsed = uniqueOccurrences(append(result.Collapsed, collapsed...))
	if len(published) == 0 && len(collapsed) == 0 {
		return
	}
	written, err := e.Publisher.Publish(ctx, conversationID, published, collapsed)
	if err != nil {
		e.log().Warn("life publication failed", "conversation_id", conversationID, "error", err)
		return
	}
	e.log().Info("life published", "conversation_id", conversationID, "messages", written, "slots", result.Slots)
}

// сгенерированная подробность влияет на настроение один раз, как авторское событие.
func (e *Engine) generate(ctx context.Context, conversationID string) {
	if e.Generator == nil {
		return
	}
	generated, ok := e.Generator.Maybe(ctx, conversationID)
	if !ok {
		return
	}
	if e.Mood != nil {
		impact := generated.Detail.Impact
		if _, _, err := e.Mood.ApplyEvent(ctx, generated.Ref, generated.Detail.Text, mood.Delta{
			Valence: impact.Valence,
			Energy:  impact.Energy,
			Tension: impact.Tension,
		}); err != nil {
			e.log().Warn("generated detail does not move the mood", "conversation_id", conversationID, "error", err)
		}
	}
	e.log().Info("life detail generated", "conversation_id", conversationID)
}

func (e *Engine) log() *slog.Logger {
	if e.Log == nil {
		return slog.Default()
	}
	return e.Log
}
