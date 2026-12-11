// Маршруты сжатия: журнал прогонов и откат активной сводки в приёмке.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/trash2bin/ai-character/internal/compaction"
)

// то, что транспорт просит у сжатия.
type Compaction interface {
	Runs(ctx context.Context, conversationID string, limit int) ([]compaction.Run, error)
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

type compactionJournalAnswer struct {
	Runs []compactionRunAnswer `json:"runs"`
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
		answer := compactionJournalAnswer{Runs: make([]compactionRunAnswer, 0, len(runs))}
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

func compactionError(err error) error {
	switch {
	case errors.Is(err, compaction.ErrNotNeeded):
		return NotFound()
	case errors.Is(err, compaction.ErrBusy):
		return Busy("сжатие уже идёт")
	}
	return err
}
