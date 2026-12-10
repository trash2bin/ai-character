// Проверки живости и готовности: healthz говорит, что процесс отвечает, readyz сообщает
// о доступности базы. Детали отказа уходят в лог, в ответ попадает только состояние.
package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/trash2bin/ai-character/internal/db"
)

type readiness struct {
	db      db.Pinger
	timeout time.Duration
	log     *slog.Logger
}

func (h readiness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := db.Ready(r.Context(), h.db, h.timeout); err != nil {
		h.log.Warn("readiness check failed", "check", "database", "error", err)
		writeStatus(w, http.StatusServiceUnavailable, "unavailable", "database")
		return
	}
	writeStatus(w, http.StatusOK, "ok", "")
}

func liveness() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, "ok", "")
	}
}

type statusBody struct {
	Status string `json:"status"`
	Check  string `json:"check,omitempty"`
}

func writeStatus(w http.ResponseWriter, code int, status, check string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(statusBody{Status: status, Check: check})
}
