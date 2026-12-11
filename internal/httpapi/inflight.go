// Учёт запросов в работе: при остановке видно, что именно не успело завершиться.
package httpapi

import (
	"net/http"
	"sync"
	"time"
)

// описывает запрос, который ещё не завершился.
type Request struct {
	Method   string
	Path     string
	Started  time.Time
	Duration time.Duration
}

// хранит незавершённые запросы; нулевое значение готово к работе.
type InFlight struct {
	mu      sync.Mutex
	open    map[int]Request
	counter int
}

func (f *InFlight) begin(r *http.Request) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.open == nil {
		f.open = map[int]Request{}
	}
	f.counter++
	id := f.counter
	f.open[id] = Request{Method: r.Method, Path: r.URL.Path, Started: time.Now()}
	return id
}

func (f *InFlight) end(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.open, id)
}

// отдаёт запросы, которые ещё держат сервер.
func (f *InFlight) Open() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	open := make([]Request, 0, len(f.open))
	for _, request := range f.open {
		request.Duration = time.Since(request.Started)
		open = append(open, request)
	}
	return open
}

func (f *InFlight) with(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := f.begin(r)
		defer f.end(id)
		next.ServeHTTP(w, r)
	})
}
