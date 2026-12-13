// Тесты маршрутов сжатия: журнал прогонов и откат сводки в приёмке.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	kstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/compaction"
)

type stubCompaction struct {
	runs     []compaction.Run
	state    compaction.State
	summary  compaction.Summary
	rollback int
	started  int
	startErr error
	err      error
}

func (s *stubCompaction) Runs(_ context.Context, conversationID string, _ int) ([]compaction.Run, error) {
	if conversationID != "c-1" {
		return nil, kstore.ErrNotFound
	}
	return s.runs, s.err
}

func (s *stubCompaction) State(_ context.Context, conversationID string) (compaction.State, error) {
	if conversationID != "c-1" {
		return compaction.State{}, kstore.ErrNotFound
	}
	return s.state, s.err
}

func (s *stubCompaction) Start(_ context.Context, conversationID string) (compaction.State, error) {
	if conversationID != "c-1" {
		return compaction.State{}, kstore.ErrNotFound
	}
	s.started++
	return s.state, s.startErr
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
	get := doAsUser(t, handler, http.MethodGet, "/api/admin/compaction?conversation_id=c-1")
	if get.Code != http.StatusNotFound {
		t.Fatalf("journal = %d", get.Code)
	}
	start := doAsUserBody(t, handler, http.MethodPost, "/api/admin/compaction", `{"conversation_id":"c-1"}`)
	if start.Code != http.StatusNotFound {
		t.Fatalf("start = %d", start.Code)
	}
}

// ручной запуск отвечает сразу: прогон идёт в фоне
func TestManualCompactionIsAccepted(t *testing.T) {
	stub := &stubCompaction{state: compaction.State{Estimate: 3820, Uncovered: 42, TailMessages: 4, SoftTokens: 6000, HardTokens: 8000}}
	handler := Routes(compactionDeps(stub))
	rec := doAsUserBody(t, handler, http.MethodPost, "/api/admin/compaction", `{"conversation_id":"c-1"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer compactionStartAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !answer.Started || answer.State.Estimate != 3820 || answer.State.Uncovered != 42 {
		t.Fatalf("answer = %+v", answer)
	}
	if stub.started != 1 {
		t.Fatalf("starts = %d", stub.started)
	}
}

// «сжимать нечего» это успех с причиной, а не 404
func TestManualCompactionWithoutWorkIsSuccess(t *testing.T) {
	stub := &stubCompaction{
		state:    compaction.State{Estimate: 900, Uncovered: 3, TailMessages: 4},
		startErr: compaction.ErrNothingToCompact,
	}
	handler := Routes(compactionDeps(stub))
	rec := doAsUserBody(t, handler, http.MethodPost, "/api/admin/compaction", `{"conversation_id":"c-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer compactionStartAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if answer.Started || !strings.Contains(answer.Reason, "сжимать нечего") {
		t.Fatalf("answer = %+v", answer)
	}
}

// идущий прогон и активная сессия отвечают занятостью
func TestManualCompactionIsRefusedWhileBusy(t *testing.T) {
	stub := &stubCompaction{startErr: compaction.ErrBusy}
	handler := Routes(compactionDeps(stub))
	rec := doAsUserBody(t, handler, http.MethodPost, "/api/admin/compaction", `{"conversation_id":"c-1"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

// без идентификатора диалога запускать нечего
func TestManualCompactionNeedsAConversation(t *testing.T) {
	handler := Routes(compactionDeps(&stubCompaction{}))
	rec := doAsUserBody(t, handler, http.MethodPost, "/api/admin/compaction", `{"conversation_id":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if answer.Error.Code != "validation" {
		t.Fatalf("code = %q", answer.Error.Code)
	}
}

// журнал отдаёт цифры контекста вместе с прогонами
func TestCompactionJournalCarriesTheState(t *testing.T) {
	stub := &stubCompaction{
		runs:  []compaction.Run{{ID: 1, Trigger: compaction.TriggerManual}},
		state: compaction.State{Estimate: 3820, Uncovered: 42, HasSummary: true, SummaryCoversUntilSeq: 27, TailMessages: 4},
	}
	handler := Routes(compactionDeps(stub))
	rec := doAsUser(t, handler, http.MethodGet, "/api/admin/compaction?conversation_id=c-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer compactionJournalAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(answer.Runs) != 1 || answer.State.Estimate != 3820 || answer.State.SummaryCoversUntilSeq != 27 {
		t.Fatalf("answer = %+v", answer)
	}
}

// откат без предыдущей сводки объясняется, а не прячется за 404
func TestRollbackWithoutPreviousSummaryIsExplained(t *testing.T) {
	stub := &stubCompaction{err: compaction.ErrNoPreviousSummary}
	handler := Routes(compactionDeps(stub))
	rec := doAsUser(t, handler, http.MethodPost, "/api/admin/compaction/rollback?conversation_id=c-1")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var answer struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(answer.Error.Message, "откатывать некуда") {
		t.Fatalf("message = %q", answer.Error.Message)
	}
}
