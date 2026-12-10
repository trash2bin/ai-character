// Маршруты и цепочка middleware HTTP-слоя.
// Routes собирает обработчик целиком, router отдаёт JSON вместо текстовых 404 и 405.
package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/trash2bin/ai-character/internal/db"
)

// описывает то, что транспорт получает от сборки приложения.
type Deps struct {
	Log          *slog.Logger
	Ready        db.Pinger
	ReadyTimeout time.Duration
	BodyLimit    int64
	// Identity необязателен: без него маршруты /api остаются без идентичности.
	Identity *Identity
	// Chat необязателен: без него маршрутов чата нет.
	Chat Chat
}

func Routes(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", liveness())
	mux.Handle("GET /readyz", readiness(d))

	api := &router{log: d.Log, mux: http.NewServeMux()}
	var apiHandler http.Handler = api
	if d.Identity != nil {
		identity := *d.Identity
		identity.Log = d.Log
		apiHandler = identity.with(api)
	}
	if d.Chat != nil {
		api.mux.Handle("GET /api/conversations/{id}", d.conversationState())
		api.mux.Handle("GET /api/conversations/{id}/messages", d.conversationMessages())
		api.mux.Handle("POST /api/conversations/{id}/messages", d.sendMessage())
		api.mux.Handle("GET /api/sessions/{id}/events", d.sessionEvents())
		api.mux.Handle("POST /api/sessions/{id}/cancel", d.cancelSession())
	}
	mux.Handle("/api/", apiHandler)

	router := &router{log: d.Log, mux: mux}
	return withRequestID(withRequestLog(d.Log, withRecover(d.Log, withBodyLimit(d.BodyLimit, router))))
}

type router struct {
	log *slog.Logger
	mux *http.ServeMux
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, pattern := rt.mux.Handler(r); pattern != "" {
		// значения пути расставляет ServeHTTP, Handler отдаёт только совпадение
		rt.mux.ServeHTTP(w, r)
		return
	}
	// ServeMux отвечает на 404 и 405 одинаково: пустой pattern и текстовое тело
	if allowed := rt.allowedMethods(r); len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		WriteError(w, r, rt.log, MethodNotAllowed())
		return
	}
	WriteError(w, r, rt.log, NotFound())
}

// Ошибку метода ServeMux не отделяет от отсутствия маршрута, поэтому путь проверяется
// остальными методами: если хоть один дал pattern, значит метод не тот.
func (rt *router) allowedMethods(r *http.Request) []string {
	var allowed []string
	for _, method := range []string{
		http.MethodGet,
		http.MethodHead,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	} {
		probe := new(http.Request)
		*probe = *r
		probe.Method = method
		if _, pattern := rt.mux.Handler(probe); pattern != "" {
			allowed = append(allowed, method)
		}
	}
	return allowed
}
