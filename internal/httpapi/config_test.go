// Публичная конфигурация: клиент узнаёт, включены ли инструменты приёмки.
package httpapi

import (
	"net/http"
	"testing"
)

func TestConfigTellsClientAboutAdminTools(t *testing.T) {
	deps := testDeps(nil)
	deps.Admin = true
	res := do(t, Routes(deps), http.MethodGet, "/api/config", "")
	if res.Code != http.StatusOK || res.Body.String() != "{\"admin\":true}\n" {
		t.Fatalf("status: %d %q", res.Code, res.Body.String())
	}
}

func TestConfigHidesAdminToolsWithoutFlag(t *testing.T) {
	res := do(t, Routes(testDeps(nil)), http.MethodGet, "/api/config", "")
	if res.Code != http.StatusOK || res.Body.String() != "{\"admin\":false}\n" {
		t.Fatalf("status: %d %q", res.Code, res.Body.String())
	}
}
