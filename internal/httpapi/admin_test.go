// Тесты группы приёмки: без флага маршрутов нет, с флагом они отвечают.
package httpapi

import (
	"net/http"
	"testing"
)

func TestAdminRoutesAreAbsentWithoutFlag(t *testing.T) {
	handler := Routes(testDeps(nil))

	res := do(t, handler, http.MethodGet, "/api/admin/actions", "")
	if res.Code != http.StatusNotFound {
		t.Fatalf("status: %d", res.Code)
	}
}

func TestAdminRoutesAnswerWithFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.Admin = true
	handler := Routes(deps)

	res := do(t, handler, http.MethodGet, "/api/admin/actions", "")
	if res.Code != http.StatusOK || res.Body.String() != "{\"actions\":[]}\n" {
		t.Fatalf("status: %d %q", res.Code, res.Body.String())
	}
}
