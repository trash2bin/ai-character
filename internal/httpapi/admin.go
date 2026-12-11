// Маршруты приёмки: включаются флагом ADMIN_MODE, без флага их нет и они отвечают 404.
package httpapi

import "net/http"

// собирает группу приёмки; действия добавляют изменения, которые их приносят.
func adminRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/admin/actions", http.HandlerFunc(adminActions))
}

func adminActions(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"actions": []string{}})
}
