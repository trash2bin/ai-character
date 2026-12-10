// Тесты формата ошибок: коды, статусы, признак повтора и отсутствие утечек во внутренней ошибке.
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trash2bin/ai-character/internal/obs"
)

func serveError(t *testing.T, log *slog.Logger, err error) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	req = req.WithContext(obs.WithRequestID(req.Context(), "req-1"))
	WriteError(rec, req, log, err)
	return rec
}

func TestWriteErrorMapsCodes(t *testing.T) {
	t.Parallel()
	log, _ := testLogger()

	cases := []struct {
		name      string
		err       error
		status    int
		code      Code
		retryable bool
	}{
		{"validation", Validation("текст слишком длинный"), http.StatusBadRequest, CodeValidation, false},
		{"unauthorized", Unauthorized(nil), http.StatusUnauthorized, CodeUnauthorized, false},
		{"not found", NotFound(), http.StatusNotFound, CodeNotFound, false},
		{"method", MethodNotAllowed(), http.StatusMethodNotAllowed, CodeMethodNotAllowed, false},
		{"busy", Busy("диалог занят"), http.StatusConflict, CodeBusy, true},
		{"internal", Internal(errors.New("sql: connection reset")), http.StatusInternalServerError, CodeInternal, false},
	}
	for _, tc := range cases {
		rec := serveError(t, log, tc.err)
		if rec.Code != tc.status {
			t.Fatalf("%s: status = %d, want %d", tc.name, rec.Code, tc.status)
		}
		payload := decodeError(t, rec)
		if payload.Code != tc.code {
			t.Fatalf("%s: code = %q, want %q", tc.name, payload.Code, tc.code)
		}
		if payload.Retryable != tc.retryable {
			t.Fatalf("%s: retryable = %t, want %t", tc.name, payload.Retryable, tc.retryable)
		}
		if payload.RequestID != "req-1" {
			t.Fatalf("%s: request id = %q", tc.name, payload.RequestID)
		}
	}
}

func TestWriteErrorHidesCauseButLogsIt(t *testing.T) {
	t.Parallel()
	log, buf := testLogger()
	rec := serveError(t, log, Internal(errors.New("sql: no rows in table users")))

	if strings.Contains(rec.Body.String(), "no rows") {
		t.Fatalf("body leaks cause: %q", rec.Body.String())
	}
	if !strings.Contains(buf.String(), "no rows in table users") {
		t.Fatalf("log has no cause: %s", buf.String())
	}
}

func TestWriteErrorTreatsForeignErrorAsInternal(t *testing.T) {
	t.Parallel()
	log, _ := testLogger()
	rec := serveError(t, log, errors.New("pgx: broken pipe"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "broken pipe") {
		t.Fatalf("body leaks cause: %q", rec.Body.String())
	}
}

func TestDecodeJSONRejectsGarbageAndTrailingObject(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"garbage":  `{`,
		"trailing": `{"a":1}{"b":2}`,
	}
	for name, body := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(body))
		var dst map[string]any
		err := DecodeJSON(req, &dst)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Code != CodeValidation {
			t.Fatalf("%s: error = %v, want validation", name, err)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{"a":1}`))
	var dst map[string]any
	if err := DecodeJSON(req, &dst); err != nil {
		t.Fatalf("valid json: %v", err)
	}
}
