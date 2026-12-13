// Тесты админских маршрутов жизни: список, правка события, переключение арки и закрытость без флага.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/trash2bin/ai-character/internal/life"
)

type stubLife struct {
	catalog    life.Catalog
	saved      []life.Event
	arcs       []life.Arc
	err        error
	advanced   []int
	advanceErr error
}

func (s *stubLife) Advance(_ context.Context, conversationID string, hours int) (life.Result, error) {
	if s.advanceErr != nil {
		return life.Result{}, s.advanceErr
	}
	s.advanced = append(s.advanced, hours)
	return life.Result{Slots: hours, Published: []life.Occurrence{{EventID: "e1"}}}, nil
}

func (s *stubLife) List(context.Context) (life.Catalog, error) {
	return s.catalog, s.err
}

func (s *stubLife) SaveEvent(_ context.Context, event life.Event) error {
	if s.err != nil {
		return s.err
	}
	s.saved = append(s.saved, event)
	return nil
}

func (s *stubLife) SaveArc(_ context.Context, arc life.Arc) error {
	if s.err != nil {
		return s.err
	}
	s.arcs = append(s.arcs, arc)
	return nil
}

func adminLifeDeps(stub *stubLife) Deps {
	deps := testDeps(nil)
	deps.Admin = true
	deps.Life = stub
	return deps
}

func TestLifeCatalogIsServed(t *testing.T) {
	stub := &stubLife{catalog: life.Catalog{
		Arcs:   []life.Arc{{ID: "remont", Title: "Ремонт", Active: true}},
		Events: []life.Event{{ID: "kresla", Kind: life.KindWork, Text: "Вывезли кресла", Active: true}},
	}}
	rec := do(t, Routes(adminLifeDeps(stub)), http.MethodGet, "/api/admin/life", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	// ключи snake_case: клиент не переводит имена полей
	var body struct {
		Arcs   []struct{ ID, Title string } `json:"arcs"`
		Events []struct {
			ID       string  `json:"id"`
			Arc      string  `json:"arc"`
			TellUser bool    `json:"tell_user"`
			Chance   float64 `json:"chance_per_hour"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Arcs) != 1 || len(body.Events) != 1 || body.Arcs[0].ID != "remont" {
		t.Fatalf("catalog = %+v", body)
	}
	if body.Events[0].ID != "kresla" || body.Events[0].TellUser {
		t.Fatalf("event = %+v", body.Events[0])
	}
}

func TestLifeEventIsSavedFromTheForm(t *testing.T) {
	stub := &stubLife{}
	body := `{"arc":"remont","kind":"work","text":"Вывезли кресла","place":"avrora","friends":["marina"],` +
		`"mood_impact":{"valence":0.1,"energy":-0.05,"tension":0.02},"tell_user":true,"chance_per_hour":0.04,"min_gap_hours":72}`
	rec := do(t, Routes(adminLifeDeps(stub)), http.MethodPut, "/api/admin/life/events/kresla", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.saved) != 1 {
		t.Fatalf("saved %d", len(stub.saved))
	}
	event := stub.saved[0]
	if event.ID != "kresla" || event.ArcID != "remont" || !event.Active || event.Impact.Valence != 0.1 {
		t.Fatalf("event = %+v", event)
	}
}

func TestLifeEventCanBeSwitchedOff(t *testing.T) {
	stub := &stubLife{}
	rec := do(t, Routes(adminLifeDeps(stub)), http.MethodPut, "/api/admin/life/events/kresla",
		`{"kind":"work","text":"Вывезли кресла","chance_per_hour":0.04,"active":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if stub.saved[0].Active {
		t.Fatal("event stayed active")
	}
}

func TestLifeArcIsSaved(t *testing.T) {
	stub := &stubLife{}
	rec := do(t, Routes(adminLifeDeps(stub)), http.MethodPut, "/api/admin/life/arcs/remont",
		`{"title":"Ремонт","summary":"Кресла и звук","active":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.arcs) != 1 || stub.arcs[0].ID != "remont" || stub.arcs[0].Active {
		t.Fatalf("arcs = %+v", stub.arcs)
	}
}

func TestLifeAdminIsClosedWithoutTheFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.Life = &stubLife{}
	rec := do(t, Routes(deps), http.MethodGet, "/api/admin/life", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

// отказ хранилища это не ошибка ввода: клиент получает внутреннюю ошибку, а не «диалог не найден»
func TestAdvanceStoreFailureIsInternalError(t *testing.T) {
	stub := &stubLife{advanceErr: errors.New("connection refused")}
	recorder := do(t, Routes(adminLifeDeps(stub)), http.MethodPost, "/api/admin/life/advance", `{"conversation_id":"c1","hours":5}`)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500, body %s", recorder.Code, recorder.Body)
	}
	if payload := decodeError(t, recorder); payload.Code != CodeInternal {
		t.Fatalf("code = %q, want %q", payload.Code, CodeInternal)
	}
	if strings.Contains(recorder.Body.String(), "диалог не найден") {
		t.Fatalf("store failure is reported as a missing dialog: %s", recorder.Body)
	}
}

// прожить больше недели за раз нельзя: это не пауза, а ошибка ввода
func TestAdvanceRejectsHoursOutOfRange(t *testing.T) {
	stub := &stubLife{}
	handler := Routes(adminLifeDeps(stub))
	for _, hours := range []string{`{"conversation_id":"c1","hours":0}`, `{"conversation_id":"c1","hours":400}`} {
		recorder := do(t, handler, http.MethodPost, "/api/admin/life/advance", hours)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("hours %s: status = %d, want 400", hours, recorder.Code)
		}
	}
	if len(stub.advanced) != 0 {
		t.Fatalf("advance was called: %v", stub.advanced)
	}
}
