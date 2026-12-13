// Маршруты приёмки: включаются флагом ADMIN_MODE, без флага их нет и они отвечают 404.
package httpapi

import "net/http"

// собирает группу приёмки; действия добавляют изменения, которые их приносят.
func (d Deps) adminRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/admin/actions", http.HandlerFunc(adminActions))
	if d.Character != nil {
		mux.Handle("PUT /api/admin/character/greeting", d.updateGreeting())
		mux.Handle("GET /api/admin/character/rules", d.characterRules())
		mux.Handle("PUT /api/admin/character/rules", d.updateRules())
	}
	if d.Conversations != nil {
		mux.Handle("DELETE /api/admin/conversations/{id}", d.resetConversation())
	}
	if d.Mood != nil {
		mux.Handle("PUT /api/admin/mood", d.manualMood())
		mux.Handle("POST /api/admin/mood/reset", d.adminResetMood())
	}
	if d.News != nil {
		mux.Handle("GET /api/admin/news", d.newsStatus())
		mux.Handle("POST /api/admin/news/refresh", d.refreshNews())
	}
	if d.Compaction != nil {
		mux.Handle("GET /api/admin/compaction", d.compactionJournal())
		mux.Handle("POST /api/admin/compaction", d.startCompaction())
		mux.Handle("POST /api/admin/compaction/rollback", d.rollbackSummary())
	}
	if d.Life != nil {
		mux.Handle("GET /api/admin/life", d.lifeCatalog())
		mux.Handle("PUT /api/admin/life/events/{slug}", d.saveLifeEvent())
		mux.Handle("PUT /api/admin/life/arcs/{slug}", d.saveLifeArc())
		mux.Handle("POST /api/admin/life/advance", d.advanceLife())
	}
}

func adminActions(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{
		"actions": []string{
			"PUT /api/admin/character/greeting",
			"GET /api/admin/character/rules",
			"PUT /api/admin/character/rules",
			"DELETE /api/admin/conversations/{id}",
			"GET /api/admin/news",
			"POST /api/admin/news/refresh",
			"GET /api/admin/life",
			"PUT /api/admin/life/events/{slug}",
			"PUT /api/admin/life/arcs/{slug}",
			"POST /api/admin/life/advance",
			"GET /api/admin/compaction",
			"POST /api/admin/compaction",
			"POST /api/admin/compaction/rollback",
			"PUT /api/admin/mood",
			"POST /api/admin/mood/reset",
		},
	})
}
