// Пользователь в контексте запроса: единственный источник идентичности для обработчиков.
package auth

import "context"

type contextKey struct{}

func WithUser(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, contextKey{}, userID)
}

// отдаёт идентификатор, поставленный middleware идентичности.
func User(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(contextKey{}).(string)
	return userID, ok && userID != ""
}
