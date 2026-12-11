// Проверка остановки: открытый поток не держит сервер, а зависший обработчик упирается в таймаут.
package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/config"
)

func serve(t *testing.T, handler http.Handler, base context.Context) (*http.Server, string) {
	t.Helper()
	srv := newServer(config.HTTP{Addr: "127.0.0.1:0"}, base, handler)
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv, "http://" + listener.Addr().String()
}

// запрос висит в фоне: обработчик может не ответить вовсе
func openInBackground(t *testing.T, url string) <-chan struct{} {
	t.Helper()
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		response, err := http.Get(url)
		if err != nil {
			return
		}
		defer func() { _ = response.Body.Close() }()
		_, _ = io.Copy(io.Discard, response.Body)
	}()
	return opened
}

func TestShutdownCancelsOpenStream(t *testing.T) {
	base, stop := context.WithCancel(context.Background())
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	srv, url := serve(t, handler, base)

	opened := openInBackground(t, url)
	time.Sleep(100 * time.Millisecond)

	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("shutdown waited for the stream: %v", err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream did not end")
	}
}

func TestShutdownGivesUpOnHungHandler(t *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-blocked
	})
	srv, url := serve(t, handler, context.Background())

	_ = openInBackground(t, url)
	time.Sleep(100 * time.Millisecond)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
}
