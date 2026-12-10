// Тест маршрутов: адреса и методы проверок регистрируются, чужие пути дают 404.
package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutesServeHealthAndReadiness(t *testing.T) {
	t.Parallel()
	handler := routes(testLogger(), newReadiness(nil))

	cases := map[string]int{
		"/healthz":  http.StatusOK,
		"/readyz":   http.StatusOK,
		"/api/none": http.StatusNotFound,
	}
	for path, want := range cases {
		rec := serve(t, handler, path)
		if rec.Code != want {
			t.Fatalf("%s: status = %d, want %d", path, rec.Code, want)
		}
	}
}

func TestRoutesRejectWrongMethod(t *testing.T) {
	t.Parallel()
	handler := routes(testLogger(), newReadiness(nil))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
