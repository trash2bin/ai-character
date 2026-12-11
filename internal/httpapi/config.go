// Публичная конфигурация клиента: какие части интерфейса включены на сервере.
package httpapi

import "net/http"

// клиент не должен показывать вкладку, которой сервер не обслуживает.
func (d Deps) clientConfig() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]bool{"admin": d.Admin})
	}
}
