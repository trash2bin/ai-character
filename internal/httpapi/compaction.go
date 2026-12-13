// Маршруты сжатия: журнал прогонов с состоянием, ручной запуск и откат сводки в приёмке.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/trash2bin/ai-character/internal/compaction"
)

// то, что транспорт просит у сжатия.
type Compaction interface {
	Runs(ctx context.Context, conversationID string, limit int) ([]compaction.Run, error)
	State(ctx context.Context, conversationID string) (compaction.State, error)
	Start(ctx context.Context, conversationID string) (compaction.State, error)
	Rollback(ctx context.Context, conversationID string) (compaction.Summary, error)
}

type compactionRunAnswer struct {
	ID           int64   `json:"id"`
	Trigger      string  `json:"trigger"`
	BeforeTokens int     `json:"before_tokens"`
	AfterTokens  int     `json:"after_tokens"`
	SummaryID    int64   `json:"summary_id,omitempty"`
	Model        string  `json:"model"`
	CostUSD      float64 `json:"cost_usd"`
	Error        string  `json:"error,omitempty"`
	At           string  `json:"at"`
}

type compactionStateAnswer struct {
	Estimate              int   `json:"estimate"`
	Uncovered             int   `json:"uncovered"`
	UncoveredTokens       int   `json:"uncovered_tokens"`
	HasSummary            bool  `json:"has_summary"`
	SummaryCoversUntilSeq int64 `json:"covers_until_seq,omitempty"`
	TailMessages          int   `json:"tail_messages"`
	TailBudgetTokens      int   `json:"tail_budget_tokens"`
	SoftTokens            int   `json:"soft_tokens"`
	HardTokens            int   `json:"hard_tokens"`
	Running               bool  `json:"running"`
}

type compactionJournalAnswer struct {
	Runs  []compactionRunAnswer `json:"runs"`
	State compactionStateAnswer `json:"state"`
}

type compactionStartRequest struct {
	ConversationID string `json:"conversation_id"`
}

// started значит, что прогон пошёл в фоне; reason объясняет отказ без работы.
type compactionStartAnswer struct {
	Started bool                  `json:"started"`
	Reason  string                `json:"reason,omitempty"`
	State   compactionStateAnswer `json:"state"`
}

type compactionRollbackAnswer struct {
	CoversUntilSeq int64  `json:"covers_until_seq"`
	Narrative      string `json:"narrative"`
}

func (d Deps) compactionJournal() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conversationID := r.URL.Query().Get("conversation_id")
		if conversationID == "" {
			WriteError(w, r, d.Log, Validation("нужен conversation_id"))
			return
		}
		runs, err := d.Compaction.Runs(r.Context(), conversationID, 0)
		if err != nil {
			WriteError(w, r, d.Log, compactionError(err))
			return
		}
		state, err := d.Compaction.State(r.Context(), conversationID)
		if err != nil {
			WriteError(w, r, d.Log, compactionError(err))
			return
		}
		answer := compactionJournalAnswer{
			Runs:  make([]compactionRunAnswer, 0, len(runs)),
			State: compactionStateAnswerOf(state),
		}
		for _, run := range runs {
			answer.Runs = append(answer.Runs, compactionRunAnswer{
				ID:           run.ID,
				Trigger:      run.Trigger,
				BeforeTokens: run.BeforeTokens,
				AfterTokens:  run.AfterTokens,
				SummaryID:    run.SummaryID,
				Model:        run.Model,
				CostUSD:      run.CostUSD,
				Error:        run.Error,
				At:           run.At.UTC().Format(time.RFC3339),
			})
		}
		WriteJSON(w, http.StatusOK, answer)
	}
}

// запуск по требованию человека: прогон идёт в фоне, ответ не ждёт модель
func (d Deps) startCompaction() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body compactionStartRequest
		if err := DecodeJSON(r, &body); err != nil {
			WriteError(w, r, d.Log, err)
			return
		}
		if body.ConversationID == "" {
			WriteError(w, r, d.Log, Validation("нужен conversation_id"))
			return
		}
		state, err := d.Compaction.Start(r.Context(), body.ConversationID)
		// нечего сжимать это не ошибка: человеку нужна причина, а не отказ
		if errors.Is(err, compaction.ErrNothingToCompact) {
			reason := nothingToCompactReason(state)
			d.Log.Info("compaction is not needed", "conversation", body.ConversationID,
				"uncovered", state.Uncovered, "estimate", state.Estimate, "reason", reason)
			WriteJSON(w, http.StatusOK, compactionStartAnswer{Reason: reason, State: compactionStateAnswerOf(state)})
			return
		}
		if err != nil {
			WriteError(w, r, d.Log, compactionError(err))
			return
		}
		WriteJSON(w, http.StatusAccepted, compactionStartAnswer{Started: true, State: compactionStateAnswerOf(state)})
	}
}

// откат меняет активную сводку и не трогает лог
func (d Deps) rollbackSummary() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conversationID := r.URL.Query().Get("conversation_id")
		if conversationID == "" {
			WriteError(w, r, d.Log, Validation("нужен conversation_id"))
			return
		}
		summary, err := d.Compaction.Rollback(r.Context(), conversationID)
		if err != nil {
			WriteError(w, r, d.Log, compactionError(err))
			return
		}
		WriteJSON(w, http.StatusOK, compactionRollbackAnswer{
			CoversUntilSeq: summary.CoversUntilSeq,
			Narrative:      summary.Narrative,
		})
	}
}

func compactionStateAnswerOf(state compaction.State) compactionStateAnswer {
	return compactionStateAnswer{
		Estimate:              state.Estimate,
		Uncovered:             state.Uncovered,
		UncoveredTokens:       state.UncoveredTokens,
		HasSummary:            state.HasSummary,
		SummaryCoversUntilSeq: state.SummaryCoversUntilSeq,
		TailMessages:          state.TailMessages,
		TailBudgetTokens:      state.TailBudgetTokens,
		SoftTokens:            state.SoftTokens,
		HardTokens:            state.HardTokens,
		Running:               state.Running,
	}
}

func nothingToCompactReason(state compaction.State) string {
	return fmt.Sprintf("сжимать нечего: %d непокрытых реплик на %d токенов при хвосте %d реплик и %d токенов",
		state.Uncovered, state.UncoveredTokens, state.TailMessages, state.TailBudgetTokens)
}

func compactionError(err error) error {
	switch {
	case errors.Is(err, compaction.ErrNothingToCompact):
		return Validation("сжимать нечего")
	case errors.Is(err, compaction.ErrNoPreviousSummary):
		return Validation("откатывать некуда: активная сводка одна")
	case errors.Is(err, compaction.ErrNotNeeded):
		return NotFound()
	case errors.Is(err, compaction.ErrBusy):
		return Busy("сжатие уже идёт")
	}
	return err
}
