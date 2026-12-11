// Тесты маршрутов сжатия: журнал прогонов и откат сводки в приёмке.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	kstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/compaction"
)

type stubCompaction struct {
	runs     []compaction.Run
	summary  compaction.Summary
	rollback int
	err      error
}

func (s *stubCompaction) Runs(_ context.Context, conversationID string, _ int) ([]compaction.Run, error) {
	if conversationID != "c-1" {
		return nil, kstore.ErrNotFound
	}
	return s.runs, s.err
}

func (s *stubCompaction) Rollback(_ context.Context, conversationID string) (compaction.Summary, error) {
	if conversationID != "c-1" {
		return compaction.Summary{}, kstore.ErrNotFound
	}
	s.rollback++
	return s.summary, s.err
}

func compactionDeps(stub *stubCompaction) Deps {
	deps := testDeps(nil)
	deps.Admin = true
	deps.Compaction = stub
	return deps
}

func TestCompactionJournalIsServed(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	stub := &stubCompaction{runs: []compaction.Run{
		{ID: 2, Trigger: compaction.TriggerHard, BeforeTokens: 41000, AfterTokens: 9000, SummaryID: 7, Model: "background", CostUSD: 0.02, At: at},
		{ID: 1, Trigger: compaction.TriggerSoft, Error: "gateway is down", At: at},
	}}
	handler := Routes(compactionDeps(stub))
	rec := doAsUser(t, handler, http.MethodGet, "/api/admin/compaction?conversation_id=c-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer struct {
		Runs []struct {
			Trigger      string  `json:"trigger"`
			BeforeTokens int     `json:"before_tokens"`
			AfterTokens  int     `json:"after_tokens"`
			SummaryID    int64   `json:"summary_id"`
			CostUSD      float64 `json:"cost_usd"`
			Error        string  `json:"error"`
			At           string  `json:"at"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(answer.Runs) != 2 {
		t.Fatalf("runs = %d", len(answer.Runs))
	}
	if answer.Runs[0].Trigger != compaction.TriggerHard || answer.Runs[0].AfterTokens != 9000 {
		t.Fatalf("first run = %+v", answer.Runs[0])
	}
	if answer.Runs[1].Error == "" {
		t.Fatalf("failed run has no error: %+v", answer.Runs[1])
	}
}

func TestRollbackSwitchesTheSummary(t *testing.T) {
	stub := &stubCompaction{summary: compaction.Summary{CoversUntilSeq: 12, Narrative: "жили были"}}
	handler := Routes(compactionDeps(stub))
	rec := doAsUser(t, handler, http.MethodPost, "/api/admin/compaction/rollback?conversation_id=c-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer struct {
		CoversUntilSeq int64  `json:"covers_until_seq"`
		Narrative      string `json:"narrative"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if answer.CoversUntilSeq != 12 || stub.rollback != 1 {
		t.Fatalf("answer = %+v, rollbacks = %d", answer, stub.rollback)
	}
}

// без флага приёмки маршрутов сжатия нет вовсе
func TestCompactionRoutesAreClosedWithoutAdminMode(t *testing.T) {
	deps := testDeps(nil)
	deps.Compaction = &stubCompaction{}
	handler := Routes(deps)
	for _, path := range []string{"/api/admin/compaction?conversation_id=c-1"} {
		rec := doAsUser(t, handler, http.MethodGet, path)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s = %d", path, rec.Code)
		}
	}
}
