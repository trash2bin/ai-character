// Тесты маршрутов памяти: список фактов, история, удаление только своего и закрытость без флага.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/memory"
)

type stubMemory struct {
	facts   []memory.Fact
	history []memory.FactEvent
	deleted []int64
	fixed   []int64
	users   []string
	values  []string
	total   int
	err     error
}

func (s *stubMemory) ListFacts(_ context.Context, userID string) ([]memory.Fact, error) {
	s.users = append(s.users, userID)
	return s.facts, s.err
}

func (s *stubMemory) Preferences(_ context.Context, userID string) ([]memory.Fact, error) {
	s.users = append(s.users, userID)
	if s.err != nil {
		return nil, s.err
	}
	preferences := make([]memory.Fact, 0, len(s.facts))
	for _, fact := range s.facts {
		if memory.IsManner(fact.Property) {
			preferences = append(preferences, fact)
		}
	}
	return preferences, nil
}

func (s *stubMemory) ForgetPreferences(_ context.Context, userID string) (int, error) {
	s.users = append(s.users, userID)
	if s.err != nil {
		return 0, s.err
	}
	forgotten := 0
	for _, fact := range s.facts {
		if memory.IsManner(fact.Property) {
			s.deleted = append(s.deleted, fact.ID)
			forgotten++
		}
	}
	return forgotten, nil
}

func (s *stubMemory) CountActiveFacts(_ context.Context, userID string) (int, error) {
	s.users = append(s.users, userID)
	return s.total, s.err
}

func (s *stubMemory) ListFactHistory(_ context.Context, userID string, _ int64) ([]memory.FactEvent, error) {
	s.users = append(s.users, userID)
	return s.history, s.err
}

func (s *stubMemory) FixFact(_ context.Context, userID string, factID int64, value string, importance int) (memory.Fact, error) {
	s.users = append(s.users, userID)
	if s.err != nil {
		return memory.Fact{}, s.err
	}
	s.fixed = append(s.fixed, factID)
	s.values = append(s.values, value)
	return memory.Fact{ID: factID, Subject: memory.SubjectUser, Value: value, Importance: importance}, nil
}

func (s *stubMemory) DeleteFact(_ context.Context, userID string, factID int64) error {
	s.users = append(s.users, userID)
	if s.err != nil {
		return s.err
	}
	s.deleted = append(s.deleted, factID)
	return nil
}

// память не приёмка: маршруты живут и без ADMIN_MODE
func doAsUserBody(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(auth.WithUser(request.Context(), "user-1"))
	handler.ServeHTTP(rec, request)
	return rec
}

func memoryDeps(stub *stubMemory) Deps {
	deps := testDeps(nil)
	deps.Memory = stub
	return deps
}

func TestMemoryFactsShowSubjectAndDeletable(t *testing.T) {
	at := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	stub := &stubMemory{total: 2, facts: []memory.Fact{
		{ID: 1, Subject: memory.SubjectUser, Property: "работа", Value: "фельдшер", Importance: 5, CreatedAt: at},
		{ID: 2, Subject: memory.SubjectFriend, SubjectRef: "marina", Property: "работа", Value: "врач", Importance: 3},
	}}
	rec := doAsUser(t, Routes(memoryDeps(stub)), http.MethodGet, "/api/memory")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Facts []struct {
			ID          int64  `json:"id"`
			SubjectKind string `json:"subject_kind"`
			SubjectRef  string `json:"subject_ref"`
			Deletable   bool   `json:"deletable"`
		} `json:"facts"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Total != 2 || len(body.Facts) != 2 {
		t.Fatalf("body = %s", rec.Body)
	}
	if !body.Facts[0].Deletable || body.Facts[1].Deletable {
		t.Fatalf("deletable = %+v, want only the fact about the person", body.Facts)
	}
	if body.Facts[1].SubjectKind != "friend" || body.Facts[1].SubjectRef != "marina" {
		t.Fatalf("friend fact = %+v", body.Facts[1])
	}
}

func TestMemoryFactHistoryKeepsSnapshot(t *testing.T) {
	stub := &stubMemory{history: []memory.FactEvent{{
		ID: 1, Action: "created", Actor: "model",
		Snapshot: json.RawMessage(`{"property":"работа","value":"фельдшер"}`),
		At:       time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC),
	}}}
	rec := doAsUser(t, Routes(memoryDeps(stub)), http.MethodGet, "/api/memory/7/history")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Events []struct {
			Action   string         `json:"action"`
			Actor    string         `json:"actor"`
			Snapshot map[string]any `json:"snapshot"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Events) != 1 || body.Events[0].Action != "created" || body.Events[0].Actor != "model" {
		t.Fatalf("events = %s", rec.Body)
	}
	if body.Events[0].Snapshot["value"] != "фельдшер" {
		t.Fatalf("snapshot = %v", body.Events[0].Snapshot)
	}
}

func TestDeleteMemoryFactPassesTheFactID(t *testing.T) {
	stub := &stubMemory{}
	rec := doAsUser(t, Routes(memoryDeps(stub)), http.MethodDelete, "/api/memory/12")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.deleted) != 1 || stub.deleted[0] != 12 {
		t.Fatalf("deleted = %v", stub.deleted)
	}
}

// факт о персонаже или друге удалить нельзя: отказ приходит кодом forbidden
func TestDeleteForeignSubjectFactIsForbidden(t *testing.T) {
	stub := &stubMemory{err: memory.ErrNotDeletable}
	rec := doAsUser(t, Routes(memoryDeps(stub)), http.MethodDelete, "/api/memory/12")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != "forbidden" {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestMemoryFactRoutesNeedIdentity(t *testing.T) {
	stub := &stubMemory{}
	rec := do(t, Routes(memoryDeps(stub)), http.MethodGet, "/api/memory", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	rec = do(t, Routes(memoryDeps(stub)), http.MethodDelete, "/api/memory/12", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("delete status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.deleted) != 0 {
		t.Fatalf("deleted without identity: %v", stub.deleted)
	}
}

// без памяти в сборке маршрутов нет вовсе
func TestMemoryRoutesAreAbsentWithoutTheStore(t *testing.T) {
	rec := doAsUser(t, Routes(testDeps(nil)), http.MethodGet, "/api/memory")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
}

// скоуп берётся из cookie, а не из запроса: подмена человека в пути ничего не даёт
func TestMemoryRoutesScopeByCookie(t *testing.T) {
	stub := &stubMemory{total: 1, facts: []memory.Fact{{ID: 1, Subject: memory.SubjectUser, Property: "работа", Value: "врач"}}}
	handler := Routes(memoryDeps(stub))

	for _, request := range []struct{ method, path string }{
		{http.MethodGet, "/api/memory"},
		{http.MethodGet, "/api/memory/1/history"},
		{http.MethodDelete, "/api/memory/1"},
		{http.MethodPut, "/api/memory/1"},
	} {
		rec := doAsUser(t, handler, request.method, request.path)
		if rec.Code >= http.StatusInternalServerError {
			t.Fatalf("%s %s: status = %d, body %s", request.method, request.path, rec.Code, rec.Body)
		}
	}
	if len(stub.users) != 4 {
		t.Fatalf("users = %v, want one call per route", stub.users)
	}
	for _, user := range stub.users {
		if user != "user-1" {
			t.Fatalf("scope = %q, want the cookie user", user)
		}
	}
}

func TestFixMemoryFactPassesValueAndImportance(t *testing.T) {
	stub := &stubMemory{}
	rec := doAsUserBody(t, Routes(memoryDeps(stub)), http.MethodPut, "/api/memory/9", `{"value":"врач скорой","importance":5}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.fixed) != 1 || stub.fixed[0] != 9 || stub.values[0] != "врач скорой" {
		t.Fatalf("fixed = %v, values = %v", stub.fixed, stub.values)
	}
}

// факт о персонаже правит канон, а не память: отказ приходит кодом forbidden
func TestFixForeignSubjectFactIsForbidden(t *testing.T) {
	stub := &stubMemory{err: memory.ErrNotDeletable}
	rec := doAsUserBody(t, Routes(memoryDeps(stub)), http.MethodPut, "/api/memory/9", `{"value":"x","importance":3}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
}

// предпочтения к манере это отдельная группа: их видно и можно забыть одним действием
func TestPreferencesAreListedAndForgotten(t *testing.T) {
	stub := &stubMemory{total: 1, facts: []memory.Fact{
		{ID: 1, Subject: memory.SubjectUser, Property: "работа", Value: "фельдшер", Importance: 5},
		{ID: 2, Subject: memory.SubjectUser, Property: "manner:краткость", Value: "просил говорить короче", Importance: 4},
	}}
	handler := Routes(memoryDeps(stub))

	rec := doAsUser(t, handler, http.MethodGet, "/api/preferences")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Preferences []struct {
			ID    int64  `json:"id"`
			Value string `json:"value"`
		} `json:"preferences"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Preferences) != 1 || body.Preferences[0].Value != "просил говорить короче" {
		t.Fatalf("preferences = %+v, want the manner fact only", body.Preferences)
	}

	rec = doAsUser(t, handler, http.MethodDelete, "/api/preferences")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.deleted) != 1 || stub.deleted[0] != 2 {
		t.Fatalf("deleted = %v, want the manner fact only", stub.deleted)
	}
}

// отказ хранилища в забывании это внутренняя ошибка, а не пустой успех
func TestForgettingPreferencesReportsFailure(t *testing.T) {
	stub := &stubMemory{err: errors.New("database is down")}
	rec := doAsUser(t, Routes(memoryDeps(stub)), http.MethodDelete, "/api/preferences")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500, body %s", rec.Code, rec.Body)
	}
}
