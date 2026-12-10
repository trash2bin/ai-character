# Живой собеседник

AI-персонаж с характером, настроением, памятью и жизнью между разговорами. Go монолит с фронтом на Vite, ядро агента подключается как внешний модуль `github.com/trash2bin/agentygo`.

Требования и план работ лежат в `openspec/changes/`, решения по ядру и контенту в `docs/`. Реализация идёт по change'ам в порядке `app-foundation`, `city-profile`, `character-profile`, `conversation-compaction`, `memory-tools`, `character-mood`, `character-life`, `citynews`, `adaptation`.

## Стек

- Go, `net/http` (`ServeMux`), `pgx/v5`, `sqlc`, `goose`, SSE, `log/slog`
- Postgres 19 с `pgvector` в контейнере
- Vite, React, TypeScript, Tailwind

## Запуск

```bash
cp .env.example .env    # заполнить ключи
make run                # API на :8080
make test               # тесты
make check              # fmt, vet, тесты, линтер
```

`make help` печатает список целей.

## Требования к окружению

- Go 1.27+
- Node 24+ (для фронта, появится вместе с change'ом `app-foundation`)
- Docker и docker compose (база)

## Состояние

Сейчас в репозитории каркас: конфигурация из окружения с валидацией, логгер с маскированием переписки, `GET /healthz`, Makefile и линтер. Дальше по задачам `openspec/changes/app-foundation/tasks.md`.
