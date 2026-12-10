// Проверки живости и готовности: healthz говорит, что процесс отвечает, readyz сообщает
// о доступности базы. Детали отказа уходят в лог, в ответ попадает только состояние.
package httpapi

import (
	"net/http"

	"github.com/trash2bin/ai-character/internal/db"
)

func liveness() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, statusBody{Status: "ok"})
	})
}

func readiness(d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ready(r.Context(), d.Ready, d.ReadyTimeout); err != nil {
			d.Log.Warn("readiness check failed", "check", "database", "error", err)
			WriteJSON(w, http.StatusServiceUnavailable, statusBody{Status: "unavailable", Check: "database"})
			return
		}
		WriteJSON(w, http.StatusOK, statusBody{Status: "ok"})
	})
}

type statusBody struct {
	Status string `json:"status"`
	Check  string `json:"check,omitempty"`
}
