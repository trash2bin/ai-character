// Middleware HTTP: идентификатор запроса, лог запроса, перехват паники и лимит тела.
// Цепочка строится в Routes, порядок задаёт, кто первым видит запрос и ответ.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/obs"
)

// создаёт пользователя при первом обращении.
type UserStore interface {
	EnsureUser(ctx context.Context, userID string) error
}

// связывает подписанную cookie с хранилищем пользователей.
type Identity struct {
	Signer *auth.Signer
	Users  UserStore
	Log    *slog.Logger
}

func (id Identity) with(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, present, err := id.Signer.Read(r)
		if err != nil {
			// подпись не сходится: cookie гасится, чтобы повторный запрос получил новую
			// идентичность, а не упирался в тот же 401 навсегда
			id.Signer.Clear(w)
			w.Header().Set("X-Identity-Reset", "1")
			WriteError(w, r, id.Log, Unauthorized(err))
			return
		}
		if !present {
			userID, err = auth.NewUserID()
			if err != nil {
				WriteError(w, r, id.Log, Internal(err))
				return
			}
			if err := id.Users.EnsureUser(r.Context(), userID); err != nil {
				WriteError(w, r, id.Log, Internal(err))
				return
			}
			id.Signer.Set(w, userID)
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), userID)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap открывает доступ к Flush и SetWriteDeadline через http.ResponseController.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := newRequestID()
		w.Header().Set("X-Request-Id", requestID)
		next.ServeHTTP(w, r.WithContext(obs.WithRequestID(r.Context(), requestID)))
	})
}

func withRequestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		ctx, reqLog := obs.WithRequest(r.Context(), log, obs.RequestID(r.Context()))
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		reqLog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

// Паника обработчика не должна ронять процесс и не должна отдавать клиенту текст паники.
func withRecover(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(recovered)
			}
			log.Error("handler panicked",
				"panic", fmt.Sprint(recovered),
				"stack", string(debug.Stack()),
			)
			writeError(w, r, Internal(nil))
		}()
		next.ServeHTTP(w, r)
	})
}

func withBodyLimit(limit int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "no-id"
	}
	return hex.EncodeToString(b[:])
}
