// Тесты раздачи клиента: кеш ассетов, переход внутри приложения и заглушка без сборки.
package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func staticDeps(files fstest.MapFS) Deps {
	d := testDeps(nil)
	d.Static = files
	return d
}

func TestStaticServesIndexAndAssets(t *testing.T) {
	handler := Routes(staticDeps(fstest.MapFS{
		"index.html":          {Data: []byte("<html>app</html>")},
		"assets/index-abc.js": {Data: []byte("console.log(1)")},
	}))

	index := do(t, handler, http.MethodGet, "/", "")
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), "app") {
		t.Fatalf("index: %d %q", index.Code, index.Body.String())
	}
	if got := index.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("index cache: %q", got)
	}

	asset := do(t, handler, http.MethodGet, "/assets/index-abc.js", "")
	if asset.Code != http.StatusOK || asset.Body.String() != "console.log(1)" {
		t.Fatalf("asset: %d %q", asset.Code, asset.Body.String())
	}
	if got := asset.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("asset cache: %q", got)
	}
}

func TestStaticFallsBackToIndexForClientRoutes(t *testing.T) {
	handler := Routes(staticDeps(fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}))

	page := do(t, handler, http.MethodGet, "/some/deep/link", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "app") {
		t.Fatalf("deep link: %d %q", page.Code, page.Body.String())
	}

	missing := do(t, handler, http.MethodGet, "/assets/gone.js", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d", missing.Code)
	}
}

func TestStaticWithoutBuildSaysSo(t *testing.T) {
	handler := Routes(staticDeps(fstest.MapFS{".gitkeep": {Data: nil}}))

	page := do(t, handler, http.MethodGet, "/", "")
	if page.Code != http.StatusServiceUnavailable || !strings.Contains(page.Body.String(), "make web-build") {
		t.Fatalf("unbuilt: %d %q", page.Code, page.Body.String())
	}
}

func TestStaticDoesNotSwallowAPI(t *testing.T) {
	handler := Routes(staticDeps(fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}))

	api := do(t, handler, http.MethodGet, "/api/unknown", "")
	if api.Code != http.StatusNotFound || !strings.Contains(api.Body.String(), `"error"`) {
		t.Fatalf("api 404: %d %q", api.Code, api.Body.String())
	}
}
