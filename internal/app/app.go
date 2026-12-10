// Точка сборки приложения: пул, store-реализации и agent.NewService появятся здесь.
// Ссылка на ядро держит зависимость в go.mod, пока сборки нет.
package app

import "github.com/trash2bin/agentygo/agent"

// Сборка сервиса появится вместе с реализациями store; ссылка держит ядро в go.mod,
// иначе `go mod tidy` выкинет зависимость, которая пока не используется.
var _ = agent.Dependencies{}
