// Тесты маршрутов и цепочки middleware: JSON вместо текстовых 404 и 405, паника даёт 500 с кодом.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type stubPinger struct{ err error }

func (p stubPinger) Ping(context.Context) error { return p.err }

func testLogger() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

func testDeps(pingErr error) Deps {
	log, _ := testLogger()
	return Deps{
		Log:          log,
		Ready:        stubPinger{err: pingErr},
		ReadyTimeout: time.Second,
		BodyLimit:    1024,
	}
}

func do(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, path, reader))
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorPayload {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

func TestUnknownPathReturnsJSONNotFound(t *testing.T) {
	t.Parallel()
	rec := do(t, Routes(testDeps(nil)), http.MethodGet, "/api/none", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	payload := decodeError(t, rec)
	if payload.Code != CodeNotFound {
		t.Fatalf("code = %q, want %q", payload.Code, CodeNotFound)
	}
	if payload.RequestID == "" {
		t.Fatal("error body has no request id")
	}
	if got := rec.Header().Get("X-Request-Id"); got != payload.RequestID {
		t.Fatalf("header request id = %q, body = %q", got, payload.RequestID)
	}
}

// числового профиля манеры больше нет: ручки адаптации не отвечают ничем
func TestAdaptationRoutesAreGone(t *testing.T) {
	t.Parallel()
	handler := Routes(testDeps(nil))
	for _, path := range []string{"/api/adaptation", "/api/adaptation/history", "/api/adaptation/reset"} {
		rec := do(t, handler, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, rec.Code)
		}
	}
}

func TestWrongMethodReturnsJSONWithAllow(t *testing.T) {
	t.Parallel()
	rec := do(t, Routes(testDeps(nil)), http.MethodPost, "/healthz", "")

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
		t.Fatalf("allow = %q, want GET", allow)
	}
	if payload := decodeError(t, rec); payload.Code != CodeMethodNotAllowed {
		t.Fatalf("code = %q", payload.Code)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	t.Parallel()
	healthy := Routes(testDeps(nil))
	for _, path := range []string{"/healthz", "/readyz"} {
		if rec := do(t, healthy, http.MethodGet, path, ""); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", path, rec.Code)
		}
	}

	unavailable := Routes(testDeps(errors.New("connection refused to app@db")))
	if rec := do(t, unavailable, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200 without database", rec.Code)
	}
	rec := do(t, unavailable, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz = %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Fatalf("readiness leaks internal error: %q", rec.Body.String())
	}
}

func TestPanicGivesInternalErrorWithRequestID(t *testing.T) {
	t.Parallel()
	log, buf := testLogger()
	handler := withRequestID(withRequestLog(log, withRecover(log, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("boom with secret text") },
	))))

	rec := do(t, handler, http.MethodGet, "/api/boom", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	payload := decodeError(t, rec)
	if payload.Code != CodeInternal {
		t.Fatalf("code = %q, want %q", payload.Code, CodeInternal)
	}
	if payload.RequestID == "" {
		t.Fatal("error body has no request id")
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("body leaks panic text: %q", rec.Body.String())
	}
	if !strings.Contains(buf.String(), payload.RequestID) {
		t.Fatalf("log has no request id %q: %s", payload.RequestID, buf.String())
	}
}

func TestBodyLimitRejectsOversizedPayload(t *testing.T) {
	t.Parallel()
	log, _ := testLogger()
	mux := http.NewServeMux()
	mux.Handle("POST /api/echo", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := DecodeJSON(r, &payload); err != nil {
			WriteError(w, r, log, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))

	oversized := withRequestID(withBodyLimit(16, mux))
	rec := do(t, oversized, http.MethodPost, "/api/echo", `{"text":"`+strings.Repeat("x", 64)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if payload := decodeError(t, rec); payload.Code != CodeValidation {
		t.Fatalf("code = %q, want %q", payload.Code, CodeValidation)
	}

	withinLimit := withRequestID(withBodyLimit(16, mux))
	if rec := do(t, withinLimit, http.MethodPost, "/api/echo", `{"a":1}`); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 for small body", rec.Code)
	}
}
