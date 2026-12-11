// Тесты учёта запросов в работе: незавершённый запрос виден, завершённый исчезает.
package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInFlightTracksRunningRequests(t *testing.T) {
	tracker := &InFlight{}
	entered := make(chan struct{})
	release := make(chan struct{})
	handler := tracker.with(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	}))

	go handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow", nil))
	<-entered

	open := tracker.Open()
	if len(open) != 1 || open[0].Path != "/slow" || open[0].Method != http.MethodGet {
		t.Fatalf("open requests = %+v", open)
	}

	close(release)
	deadline := time.Now().Add(time.Second)
	for len(tracker.Open()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("finished request is still open: %+v", tracker.Open())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
