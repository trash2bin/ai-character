# Живой собеседник

AI-персонаж с характером, настроением, памятью и жизнью между разговорами. Go монолит с фронтом на Vite, ядро агента подключается как внешний модуль `github.com/trash2bin/agentygo`.

Требования и план работ лежат в `openspec/changes/`, решения по ядру и контенту в `docs/`. Реализация идёт по change'ам в порядке `app-foundation`, `city-profile`, `character-profile`, `conversation-compaction`, `memory-tools`, `character-mood`, `character-life`, `citynews`, `adaptation`.

## Стек

- Go, `net/http` (`ServeMux`), `pgx/v5`, `sqlc`, `goose`, SSE, `log/slog`
- Postgres 19 с `pgvector` в контейнере
- Vite, React, TypeScript, Tailwind

## Запуск

```bash
cp .env.example .env     # заполнить ключи
set -a; . ./.env; set +a # приложение читает только окружение, .env подхватывает шелл
make run                 # API на :8080
make test                # тесты без внешних сервисов
make check               # fmt, vet, тесты, линтер
```

`make help` печатает список целей.

Полный запуск в контейнерах — база, разовый накат миграций и API одной командой:

```bash
cp .env.example .env     # заполнить ключи LLM
make docker-up           # база, миграции, API на :8080
make docker-logs         # логи API
make docker-down         # остановить и убрать контейнеры
```

Секреты в образ не попадают: `.env` подставляет compose, `.dockerignore` его исключает. Внутри сети compose `DATABASE_URL` переопределяется на хост `db`, а наружу база публикуется на `DB_HOST_PORT` (по умолчанию `5439`): если порт занят ручным контейнером, его нужно остановить или задать другой порт. Ядро агента приходит обычной зависимостью из `go.mod` по тегу `v0.1.0`, локальный путь в контекст сборки не нужен.

## База

Postgres 19 с `pgvector` живёт в контейнере, порт `5439` (совпадает с `DATABASE_URL` в `.env.example`).

```bash
docker run -d --name aichar-pg \
  -e POSTGRES_USER=app -e POSTGRES_PASSWORD=app -e POSTGRES_DB=app \
  -p 5439:5432 pgvector/pgvector:pg19
```

Пул `pgx` поднимается на старте и пингует базу, `/readyz` проверяет то же самое в рантайме. Схемы пока нет: каталоги и команды под неё готовы, SQL появится вместе с реализациями store.

```bash
make migrate-status     # состояние миграций
make migrate-up         # накатить (пока нечего: файлов в migrations нет)
make migrate-down       # откатить всё
make generate           # sqlc по migrations и queries (пока нечего генерировать)
```

Миграции кладутся в `internal/db/migrate/migrations` в формате goose и вшиваются в бинарь через `embed.FS`, накат идёт отдельной командой, а не на старте API. Запросы кладутся в `internal/db/queries` с аннотациями sqlc, генерация пишет типы в `internal/db/sqlcdb`.

## Ошибки API

Все отказы приходят одним телом, текст для человека и код для фронта:

```json
{"error":{"code":"busy","message":"диалог занят","request_id":"7bb4579c2b07a120","retryable":true}}
```

Коды: `validation`, `unauthorized`, `not_found`, `method_not_allowed`, `busy`, `internal`. `retryable` стоит только у занятости: остальные повторы смысла не имеют. Внутренние детали (SQL, стек, тексты библиотек) в тело не попадают, они уходят в лог с тем же `request_id`, который возвращается заголовком `X-Request-Id`.

## Требования к окружению

- Go 1.27+
- Node 24+ (для фронта, появится вместе с change'ом `app-foundation`)
- Docker и docker compose (база)

## Состояние

Сейчас в репозитории каркас: конфигурация из окружения с валидацией, логгер с маскированием переписки, пул `pgx` с проверкой доступности на старте, HTTP-слой с middleware и единым форматом ошибок, `GET /healthz` и `GET /readyz`, пустые каталоги миграций и запросов под `goose` и `sqlc`, Makefile и линтер. Схема базы, store-реализации и остальное идут по задачам `openspec/changes/app-foundation/tasks.md`.
