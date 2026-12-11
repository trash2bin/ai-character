// Тесты маршрутов новостей: что попало в разговор, ручное обновление и состояние источников.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	kstore "github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/news"
)

type stubNews struct {
	used      []news.Used
	status    news.Status
	refresh   news.Result
	refreshes int
	err       error
}

func (s *stubNews) Used(_ context.Context, userID, conversationID string) ([]news.Used, error) {
	if conversationID != "c-1" || userID == "" {
		return nil, kstore.ErrNotFound
	}
	return s.used, s.err
}

func (s *stubNews) Refresh(context.Context) (news.Result, error) {
	s.refreshes++
	return s.refresh, s.err
}

func (s *stubNews) Status(context.Context) (news.Status, error) {
	return s.status, s.err
}

// doAsUser прогоняет запрос с идентичностью: маршрут новостей требует человека
func doAsUser(t *testing.T, handler http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, nil)
	request = request.WithContext(auth.WithUser(request.Context(), "user-1"))
	handler.ServeHTTP(rec, request)
	return rec
}

func newsDeps(stub *stubNews) Deps {
	deps := testDeps(nil)
	deps.Admin = true
	deps.News = stub
	return deps
}

func TestConversationNewsCarrySourceAndLink(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	stub := &stubNews{used: []news.Used{{
		ID: 1, Title: "На Невском открыли кинотеатр", Summary: "коротко",
		URL: "https://example.ru/a", SourceName: "Фонтанка", Level: news.LevelCity, PublishedAt: at,
	}}}
	rec := doAsUser(t, Routes(newsDeps(stub)), http.MethodGet, "/api/news?conversation_id=c-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Items []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Source      string `json:"source"`
			Level       string `json:"level"`
			PublishedAt string `json:"published_at"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %+v", body.Items)
	}
	item := body.Items[0]
	if item.URL != "https://example.ru/a" || item.Source != "Фонтанка" || item.Level != "city" {
		t.Fatalf("item = %+v", item)
	}
	if item.PublishedAt != "2026-03-06T09:00:00Z" {
		t.Fatalf("published = %q", item.PublishedAt)
	}
}

func TestConversationNewsNeedAConversation(t *testing.T) {
	rec := doAsUser(t, Routes(newsDeps(&stubNews{})), http.MethodGet, "/api/news")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want a validation error", rec.Code)
	}
}

// чужой диалог отвечает 404, как будто его нет
func TestConversationNewsRefuseAnotherUsersDialog(t *testing.T) {
	rec := doAsUser(t, Routes(newsDeps(&stubNews{})), http.MethodGet, "/api/news?conversation_id=c-2")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestManualRefreshReportsWhatHappened(t *testing.T) {
	stub := &stubNews{
		refresh: news.Result{Sources: 3, Saved: 12, Failed: []news.Failure{{Source: "bumaga", Error: "timeout"}}},
		status: news.Status{
			LastSuccessAt: time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC),
			Sources: []news.SourceStatus{
				{Source: news.Source{ID: "fontanka", Name: "Фонтанка", Level: news.LevelCity, Active: true}},
			},
		},
	}
	rec := doAsUser(t, Routes(newsDeps(stub)), http.MethodPost, "/api/admin/news/refresh")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Sources int `json:"sources"`
		Saved   int `json:"saved"`
		Failed  []struct {
			Source string `json:"source"`
			Error  string `json:"error"`
		} `json:"failed"`
		Status struct {
			LastSuccessAt string `json:"last_success_at"`
			Sources       []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"sources"`
		} `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Sources != 3 || body.Saved != 12 || len(body.Failed) != 1 || body.Failed[0].Source != "bumaga" {
		t.Fatalf("body = %+v", body)
	}
	if body.Status.LastSuccessAt != "2026-03-06T09:00:00Z" || len(body.Status.Sources) != 1 {
		t.Fatalf("status = %+v", body.Status)
	}
	if stub.refreshes != 1 {
		t.Fatalf("refresh called %d times", stub.refreshes)
	}
}

func TestNewsAdminRoutesAreClosedWithoutTheFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.News = &stubNews{}
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/admin/news/refresh"},
		{http.MethodGet, "/api/admin/news"},
	} {
		if rec := do(t, Routes(deps), route.method, route.path, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404 without the flag", route.method, route.path, rec.Code)
		}
	}
}
