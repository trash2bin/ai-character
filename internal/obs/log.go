// Логгер на log/slog в JSON с маскированием полей переписки.
// New собирает обработчик, WithRequest и WithSession добавляют идентификаторы, redact меняет текст на длину.
package obs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Поля с содержимым переписки не пишутся в лог: вместо текста уходит его длина
var forbidden = map[string]string{
	"text":    "text_len",
	"content": "content_len",
	"message": "message_len",
	"reply":   "reply_len",
	"prompt":  "prompt_len",
}

func New(level string, w io.Writer) (*slog.Logger, error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(strings.ToUpper(level))); err != nil {
		return nil, fmt.Errorf("log level %q: %w", level, err)
	}
	base := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lvl})
	return slog.New(&redactor{next: base}), nil
}

func WithRequest(ctx context.Context, l *slog.Logger, requestID string) (context.Context, *slog.Logger) {
	l = l.With(slog.String("request_id", requestID))
	return WithRequestID(ctx, requestID), l
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestKey{}, requestID)
}

func WithSession(l *slog.Logger, sessionID string) *slog.Logger {
	return l.With(slog.String("session_id", sessionID))
}

type requestKey struct{}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

type redactor struct {
	next slog.Handler
}

func (r *redactor) Enabled(ctx context.Context, level slog.Level) bool {
	return r.next.Enabled(ctx, level)
}

func (r *redactor) Handle(ctx context.Context, rec slog.Record) error {
	out := slog.NewRecord(rec.Time, rec.Level, rec.Message, rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redact(a))
		return true
	})
	return r.next.Handle(ctx, out)
}

func (r *redactor) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &redactor{next: r.next.WithAttrs(redactAll(attrs))}
}

func (r *redactor) WithGroup(name string) slog.Handler {
	return &redactor{next: r.next.WithGroup(name)}
}

func redact(a slog.Attr) slog.Attr {
	key := strings.ToLower(a.Key)
	if replacement, ok := forbidden[key]; ok {
		return slog.Int(replacement, len(a.Value.String()))
	}
	switch a.Value.Kind() {
	case slog.KindGroup:
		return slog.Group(a.Key, attrsToAny(redactAll(a.Value.Group()))...)
	case slog.KindAny:
		if m, ok := a.Value.Any().(map[string]any); ok {
			group := make([]slog.Attr, 0, len(m))
			for k, v := range m {
				group = append(group, redact(slog.Any(k, v)))
			}
			return slog.Group(a.Key, attrsToAny(group)...)
		}
	}
	return a
}

func redactAll(attrs []slog.Attr) []slog.Attr {
	safe := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		safe = append(safe, redact(a))
	}
	return safe
}

func attrsToAny(attrs []slog.Attr) []any {
	out := make([]any, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, a)
	}
	return out
}
