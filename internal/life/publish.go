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

// Writer вторая дверь записи: номер выдаёт приложение, вставка идемпотентна по источнику.
type Writer interface {
	AppendMachineMessage(ctx context.Context, conversationID string, publication Publication) (int64, bool, error)
	// MarkPublished закрывает событие без отдельного сообщения: оно ушло строкой остатка
	MarkPublished(ctx context.Context, conversationID string, occurrence Occurrence) error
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

// ссылка на остаток строится из всех его событий, поэтому повторный догон не перепишет строку.
func collapsedRef(collapsed []Occurrence) string {
	refs := make([]string, 0, len(collapsed))
	for _, occurrence := range collapsed {
		refs = append(refs, SourceRef(occurrence))
	}
	return "life:collapsed@" + strings.Join(refs, ",")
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

// Engine связывает догон, настроение и публикацию в одну точку перед стартом сессии.
type Engine struct {
	CatchUp   *Service
	Publisher *Publisher
	// Mood необязателен: без него события не двигают настроение.
	Mood MoodSink
	Log  *slog.Logger
}

// BeforeTurn никогда не мешает переписке: сбой жизни логируется, а ход идёт дальше.
func (e *Engine) BeforeTurn(ctx context.Context, conversationID string) {
	result, err := e.CatchUp.CatchUp(ctx, conversationID)
	if err != nil {
		e.log().Warn("life catch up failed", "conversation_id", conversationID, "error", err)
		return
	}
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
	// публикуется всё непомеченное, включая отложенное прошлым ходом: лимит паузы
	// применяется и к накопленному, иначе отложенные ходы обойдут его
	pending := result.Published
	if left, err := e.CatchUp.Pending(ctx, conversationID); err != nil {
		e.log().Warn("pending life publications are not read", "conversation_id", conversationID, "error", err)
	} else {
		pending = left
	}
	published, collapsed := Split(pending, e.CatchUp.MaxPublications())
	collapsed = append(result.Collapsed, collapsed...)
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

func (e *Engine) log() *slog.Logger {
	if e.Log == nil {
		return slog.Default()
	}
	return e.Log
}
