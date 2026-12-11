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

Секреты в образ не попадают: `.env` подставляет compose, `.dockerignore` его исключает. Внутри сети compose `DATABASE_URL` переопределяется на хост `db`, а наружу база публикуется на `DB_HOST_PORT` (по умолчанию `5439`): если порт занят ручным контейнером, его нужно остановить или задать другой порт. Ядро агента приходит обычной зависимостью из `go.mod` по тегу `v0.1.3`, локальный путь в контекст сборки не нужен.

## База

Postgres 19 с `pgvector` живёт в контейнере, порт `5439` (совпадает с `DATABASE_URL` в `.env.example`).

```bash
docker run -d --name aichar-pg \
  -e POSTGRES_USER=app -e POSTGRES_PASSWORD=app -e POSTGRES_DB=app \
  -p 5439:5432 pgvector/pgvector:pg19
```

Пул `pgx` поднимается на старте и пингует базу, `/readyz` проверяет то же самое в рантайме. Схема описана одной миграцией `00001_kernel_schema.sql`: `users`, `conversations`, `sessions` (снимок состояния плюс зеркальные колонки), `messages`, `session_results`, `usage_attempts`, `tool_usage`, `plans` и расширение `vector`.

```bash
make migrate-status     # applied 1 00001_kernel_schema.sql
make migrate-up         # накатить миграции
make migrate-down       # откатить всё
make generate           # sqlc по migrations и queries
```

Миграции кладутся в `internal/db/migrate/migrations` в формате goose и вшиваются в бинарь через `embed.FS`, накат идёт отдельной командой, а не на старте API. Запросы кладутся в `internal/db/queries` с аннотациями sqlc, генерация пишет типы в `internal/db/sqlcdb`.

## API

Идентичность держится на подписанной cookie: первый запрос без неё создаёт пользователя и ставит `ch_uid` (HMAC-SHA256, `HttpOnly`, срок годности из `AUTH_COOKIE_TTL`). Подделанная подпись даёт `401` и пользователя не создаёт.

| Запрос | Что делает |
| --- | --- |
| `POST /api/conversations/{id}/messages` | принимает реплику `{"text":"..."}`, отвечает `201 {conversation_id, session_id}` |
| `GET /api/sessions/{id}/events` | поток событий SSE с `Last-Event-ID` для догона |
| `POST /api/sessions/{id}/cancel` | останавливает ход, `204` |
| `GET /api/conversations/{id}` | последняя сессия, её статус и признак занятости |
| `GET /api/conversations/{id}/messages?cursor=&limit=` | страница истории `{seq, role, text}` по 30 реплик с курсором на предыдущую |
| `GET /healthz`, `GET /readyz` | процесс жив / база доступна |

Номер реплики `seq` постоянен: клиент склеивает страницы истории и живой поток по нему, а не по количеству элементов, иначе вызовы инструментов, у которых нет текста, сдвигали бы стык страниц.

Поток отдаёт `id: <номер>`, `event: <вид>` и событие ядра в `data`. Номер растёт от единицы внутри сессии: клиент переподключается с `Last-Event-ID`, получает пропущенное и продолжение. Если номер выпал из буфера (500 событий, 10 минут после завершения хода), приходит `event: reset` с итоговым текстом из истории и без `id` — экран надо пересобрать. Закрытие потока ход не отменяет.

## Ошибки API

Все отказы приходят одним телом, текст для человека и код для фронта:

```json
{"error":{"code":"busy","message":"диалог занят фоновой работой","request_id":"7bb4579c2b07a120","retryable":true}}
```

Коды: `validation`, `unauthorized`, `not_found`, `method_not_allowed`, `busy`, `internal`. `retryable` стоит только у занятости: остальные повторы смысла не имеют. Внутренние детали (SQL, стек, тексты библиотек) в тело не попадают, они уходят в лог с тем же `request_id`, который возвращается заголовком `X-Request-Id`.

## Требования к окружению

- Go 1.27+
- Node 24+ (для фронта, задача 7.x)
- Docker и docker compose (база)

## Состояние

Готов бэкенд изменения `app-foundation` (задачи 1–6 и 8.1): конфигурация с валидацией, логгер без текстов переписки, пул `pgx`, миграции и `sqlc`, store-реализации ядра на Postgres, свой адаптер Chat Completions, сборка сервиса агента, тулы на сессию, вложенные прогоны с урезанным бюджетом, HTTP-слой с подписанной cookie и единым форматом ошибок, транспорт чата с потоком, догоном, отменой и занятостью.

Дальше по порядку: фронт (7.x), сквозные проверки (9.x) и сдача (10.x). Персонажа, памяти, настроения и новостей в этом изменении нет: их приносят следующие.
