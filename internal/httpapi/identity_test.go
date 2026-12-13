package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/auth"
)

type fakeUsers struct {
	mu      sync.Mutex
	created []string
}

func (f *fakeUsers) EnsureUser(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, userID)
	return nil
}

func (f *fakeUsers) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.created...)
}

func identityFor(t *testing.T, users UserStore) *Identity {
	t.Helper()
	signer, err := auth.NewSigner("ch_uid", []byte("0123456789abcdef0123456789abcdef"), time.Hour)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return &Identity{Signer: signer, Users: users, Log: slog.New(slog.DiscardHandler)}
}

func handlerWithUser(t *testing.T, seen *string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.User(r.Context())
		if !ok {
			t.Error("handler saw no identity")
		}
		*seen = userID
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestIdentityCreatesUserOnFirstVisit(t *testing.T) {
	users := &fakeUsers{}
	identity := identityFor(t, users)
	var seen string
	handler := identity.with(handlerWithUser(t, &seen))

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest("GET", "/api/x", nil))
	if first.Code != http.StatusNoContent {
		t.Fatalf("status = %d", first.Code)
	}
	cookies := first.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want the identity cookie", len(cookies))
	}
	if seen == "" || seen != users.all()[0] {
		t.Fatalf("handler user %q, created %v", seen, users.all())
	}

	request := httptest.NewRequest("GET", "/api/x", nil)
	request.AddCookie(cookies[0])
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, request)
	if second.Code != http.StatusNoContent {
		t.Fatalf("second status = %d", second.Code)
	}
	if seen != users.all()[0] {
		t.Fatalf("second visit changed user to %q", seen)
	}
	if len(users.all()) != 1 {
		t.Fatalf("users created = %v, want one", users.all())
	}
	if len(second.Result().Cookies()) != 0 {
		t.Fatal("cookie was set again for a known user")
	}
}

func TestIdentityRejectsForgedCookie(t *testing.T) {
	users := &fakeUsers{}
	identity := identityFor(t, users)
	var seen string
	handler := identity.with(handlerWithUser(t, &seen))

	request := httptest.NewRequest("GET", "/api/x", nil)
	request.AddCookie(&http.Cookie{Name: "ch_uid", Value: "u-1.AAAA"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want unauthorized", recorder.Code)
	}
	if len(users.all()) != 0 {
		t.Fatalf("user created for a forged cookie: %v", users.all())
	}
	// подделанная cookie не выдаёт новую идентичность, но и не остаётся жить:
	// она гасится, чтобы повторный запрос начал с чистого листа
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge >= 0 || cookies[0].Value != "" {
		t.Fatalf("cookie was not cleared: %+v", cookies)
	}
	if recorder.Header().Get("X-Identity-Reset") != "1" {
		t.Fatal("response does not tell the client to retry with a new identity")
	}
	if seen != "" {
		t.Fatalf("handler ran with user %q", seen)
	}
}
