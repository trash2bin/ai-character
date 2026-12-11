// Тесты маршрутов настроения: чтение, сброс, ручная правка в приёмке и закрытость без флага.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/trash2bin/ai-character/internal/mood"
)

type stubMood struct {
	view    mood.View
	resets  int
	manual  []mood.Delta
	reasons []string
	err     error
}

func (s *stubMood) View(context.Context, int) (mood.View, error) {
	return s.view, s.err
}

func (s *stubMood) Reset(_ context.Context, reason string) (mood.State, error) {
	if s.err != nil {
		return mood.State{}, s.err
	}
	s.resets++
	s.reasons = append(s.reasons, reason)
	return mood.State{Axes: mood.Axes{Valence: 0.5, Energy: 0.4, Tension: 0.2}}, nil
}

func (s *stubMood) Manual(_ context.Context, delta mood.Delta) (mood.State, error) {
	if s.err != nil {
		return mood.State{}, s.err
	}
	s.manual = append(s.manual, delta)
	return mood.State{Axes: mood.Axes{Valence: 0.6, Energy: 0.4, Tension: 0.2}}, nil
}

func moodDeps(stub *stubMood) Deps {
	deps := testDeps(nil)
	deps.Admin = true
	deps.Mood = stub
	return deps
}

func TestMoodViewCarriesTheEventReference(t *testing.T) {
	stub := &stubMood{view: mood.View{
		Label: "ровно",
		Axes:  mood.Axes{Valence: 0.5, Energy: 0.4, Tension: 0.2},
		Changes: []mood.Change{{
			Source:    mood.SourceEvent,
			Reason:    "в подвале нашли плёнку",
			SourceRef: "life:arhiv-korobka@2026-03-04T12:00:00Z",
			Delta:     mood.Delta{Valence: -0.1},
		}},
	}}
	rec := do(t, Routes(moodDeps(stub)), http.MethodGet, "/api/mood", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	// ключи snake_case: клиент не переводит имена полей
	var body struct {
		Label   string `json:"label"`
		Changes []struct {
			Source    string `json:"source"`
			Reason    string `json:"reason"`
			SourceRef string `json:"source_ref"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Label != "ровно" || len(body.Changes) != 1 || body.Changes[0].SourceRef == "" {
		t.Fatalf("body = %+v", body)
	}
	// текст события приходит причиной: человек видит, что именно случилось
	if body.Changes[0].Reason != "в подвале нашли плёнку" || body.Changes[0].Source != "event" {
		t.Fatalf("body = %+v", body)
	}
}

func TestMoodResetIsAvailableToThePerson(t *testing.T) {
	stub := &stubMood{}
	rec := do(t, Routes(moodDeps(stub)), http.MethodPost, "/api/mood/reset", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if stub.resets != 1 {
		t.Fatalf("resets = %d", stub.resets)
	}
}

func TestAdminMoodChangeIsRecordedAsAcceptance(t *testing.T) {
	stub := &stubMood{}
	rec := do(t, Routes(moodDeps(stub)), http.MethodPut, "/api/admin/mood", `{"valence":0.1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(stub.manual) != 1 || stub.manual[0].Valence != 0.1 {
		t.Fatalf("manual = %+v", stub.manual)
	}
	if rec := do(t, Routes(moodDeps(stub)), http.MethodPost, "/api/admin/mood/reset", ""); rec.Code != http.StatusOK {
		t.Fatalf("admin reset status = %d", rec.Code)
	}
	if len(stub.reasons) == 0 || stub.reasons[len(stub.reasons)-1] != "приёмка" {
		t.Fatalf("reasons = %+v", stub.reasons)
	}
}

func TestMoodRoutesAreClosedWithoutTheFlag(t *testing.T) {
	stub := &stubMood{}
	deps := testDeps(nil)
	deps.Mood = stub
	if rec := do(t, Routes(deps), http.MethodPut, "/api/admin/mood", `{"valence":0.1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("admin route status = %d, want 404", rec.Code)
	}
}

// прямого маршрута правки осей нет: только сброс человеком и админский путь
func TestMoodHasNoDirectWriteRoute(t *testing.T) {
	stub := &stubMood{}
	deps := testDeps(nil)
	deps.Mood = stub
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodPost} {
		if rec := do(t, Routes(deps), method, "/api/mood", `{"valence":0.2}`); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/mood status = %d, want it to be absent", method, rec.Code)
		}
	}
}
