// Тесты проверок живости и готовности: отказ базы даёт 503 без внутренних деталей.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type stubPinger struct{ err error }

func (p stubPinger) Ping(context.Context) error { return p.err }

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func newReadiness(pingErr error) readiness {
	return readiness{db: stubPinger{err: pingErr}, timeout: time.Second, log: testLogger()}
}

func serve(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestReadinessReportsUnavailableDatabase(t *testing.T) {
	t.Parallel()
	rec := serve(t, newReadiness(errors.New("connection refused to app@db")), "/readyz")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"check":"database"`) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Fatalf("body leaks internal error: %q", rec.Body.String())
	}
}

func TestReadinessReportsAvailableDatabase(t *testing.T) {
	t.Parallel()
	rec := serve(t, newReadiness(nil), "/readyz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// Живой пул на закрытый порт: готовность обязана ответить ошибкой, а не висеть.
func TestReadinessWithUnreachablePool(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(context.Background(), "postgres://app:app@127.0.0.1:1/app?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	handler := readiness{db: pool, timeout: 300 * time.Millisecond, log: testLogger()}
	rec := serve(t, handler, "/readyz")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestLivenessStaysUpWithoutDatabase(t *testing.T) {
	t.Parallel()
	rec := serve(t, liveness(), "/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
