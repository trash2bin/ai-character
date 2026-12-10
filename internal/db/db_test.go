// Тесты пула и готовности: недоступная база и утечка пароля в ошибке разбора DSN.
package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/config"
)

type failingPinger struct{ err error }

func (p failingPinger) Ping(context.Context) error { return p.err }

func TestReadyReportsUnavailableDatabase(t *testing.T) {
	t.Parallel()
	err := Ready(context.Background(), failingPinger{err: errors.New("connection refused")}, time.Second)
	if err == nil {
		t.Fatal("want error for unavailable database")
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("want underlying cause, got %v", err)
	}
}

func TestReadyReportsAvailableDatabase(t *testing.T) {
	t.Parallel()
	if err := Ready(context.Background(), failingPinger{}, time.Second); err != nil {
		t.Fatalf("want no error, got %v", err)
	}
}

func TestOpenFailsOnUnreachableDatabase(t *testing.T) {
	t.Parallel()
	cfg := config.DB{
		DSN:            "postgres://app:app@127.0.0.1:1/app?sslmode=disable",
		MaxConns:       2,
		MinConns:       0,
		ConnectTimeout: 300 * time.Millisecond,
	}
	if _, err := Open(context.Background(), cfg); err == nil {
		t.Fatal("want error for unreachable database")
	}
}

func TestOpenHidesPasswordInParseError(t *testing.T) {
	t.Parallel()
	cfg := config.DB{
		DSN:            "postgres://app:s3cr3t-password@bad host/app",
		MaxConns:       1,
		ConnectTimeout: time.Second,
	}
	_, err := Open(context.Background(), cfg)
	if err == nil {
		t.Fatal("want error for malformed dsn")
	}
	if strings.Contains(err.Error(), "s3cr3t-password") {
		t.Fatalf("password leaked into error: %v", err)
	}
}
