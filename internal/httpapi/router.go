// Маршруты и цепочка middleware HTTP-слоя.
// Routes собирает обработчик целиком, router отдаёт JSON вместо текстовых 404 и 405.
package httpapi

import (
	"io/fs"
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
	// Character необязателен: без него карточки персонажа нет.
	Character Character
	// Conversations нужен сбросу диалога в приёмке.
	Conversations Conversations
	// Life необязателен: без него админка жизни не рисуется и не отвечает.
	Life LifeAdmin
	// Mood необязателен: без него маршрутов настроения нет.
	Mood Mood
	// News необязателен: без него новости не читаются и не собираются.
	News News
	// Compaction необязателен: без него в приёмке нет журнала сжатий.
	Compaction Compaction
	// Memory необязателен: без него нет панели памяти.
	Memory Memory
	// Reactions необязателен: без него под репликой нет пилюли.
	Reactions Reactions
	// Admin включает инструменты приёмки: без флага их маршрутов нет вовсе.
	Admin bool
	// Static отдаёт собранный клиент; nil оставляет корень необслуженным.
	Static fs.FS
	// InFlight запоминает незавершённые запросы, чтобы остановка показала их в логах.
	InFlight *InFlight
}

func Routes(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", liveness())
	mux.Handle("GET /readyz", readiness(d))
	mux.Handle("GET /api/config", d.clientConfig())

	api := &router{log: d.Log, mux: http.NewServeMux()}
	var apiHandler http.Handler = api
	if d.Identity != nil {
		identity := *d.Identity
		identity.Log = d.Log
		apiHandler = identity.with(api)
	}
	if d.Character != nil {
		api.mux.Handle("GET /api/character", d.characterCard())
	}
	if d.Chat != nil {
		api.mux.Handle("GET /api/conversations/{id}", d.conversationState())
		api.mux.Handle("GET /api/conversations/{id}/messages", d.conversationMessages())
		api.mux.Handle("POST /api/conversations/{id}/messages", d.sendMessage())
		api.mux.Handle("POST /api/conversations/{id}/opening", d.openConversation())
		api.mux.Handle("GET /api/sessions/{id}/events", d.sessionEvents())
		api.mux.Handle("POST /api/sessions/{id}/cancel", d.cancelSession())
	}
	if d.Mood != nil {
		api.mux.Handle("GET /api/mood", d.moodView())
		api.mux.Handle("POST /api/mood/reset", d.resetMood())
	}
	if d.News != nil {
		api.mux.Handle("GET /api/news", d.conversationNews())
	}
	if d.Memory != nil {
		api.mux.Handle("GET /api/memory", d.memoryFacts())
		api.mux.Handle("GET /api/memory/{id}/history", d.memoryFactHistory())
		api.mux.Handle("PUT /api/memory/{id}", d.fixMemoryFact())
		api.mux.Handle("DELETE /api/memory/{id}", d.deleteMemoryFact())
		api.mux.Handle("GET /api/preferences", d.preferences())
		api.mux.Handle("DELETE /api/preferences", d.forgetPreferences())
	}
	d.reactionRoutes(api.mux)
	if d.Admin {
		d.adminRoutes(api.mux)
	}
	if d.Static != nil {
		mux.Handle("/", staticHandler(d.Static))
	}
	mux.Handle("/api/", apiHandler)

	router := &router{log: d.Log, mux: mux}
	root := withBodyLimit(d.BodyLimit, router)
	if d.InFlight != nil {
		root = d.InFlight.with(root)
	}
	return withRequestID(withRequestLog(d.Log, withRecover(d.Log, root)))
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
