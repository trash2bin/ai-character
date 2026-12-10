-- +goose Up
-- схема ядра: диалоги, состояние сессий, история, учёт и планы.
-- расширение ставится здесь же: права на него выясняются на первой миграции, а не на пятой.
create extension if not exists vector;

create table users (
    id         text primary key,
    created_at timestamptz not null default now()
);

create table conversations (
    id              text primary key,
    user_id         text        not null references users (id) on delete cascade,
    created_at_unix bigint      not null,
    updated_at_ms   bigint      not null
);

create index conversations_by_user on conversations (user_id, updated_at_ms desc);

-- состояние лежит снимком, а ключевые поля продублированы колонками: по ним идут выборки и индексы.
-- commit_seq ведёт ядро, апсерт применяет только номер больше сохранённого.
create table sessions (
    id              text primary key,
    conversation_id text   not null references conversations (id) on delete cascade,
    user_id         text   not null references users (id) on delete cascade,
    status          text   not null,
    commit_seq      bigint not null default 0,
    updated_at_unix bigint not null,
    state           jsonb  not null
);

create index sessions_by_conversation on sessions (conversation_id, updated_at_unix desc);
create index sessions_by_user on sessions (user_id, updated_at_unix desc);

create table messages (
    conversation_id text   not null references conversations (id) on delete cascade,
    seq             bigint not null,
    role            text   not null,
    parts           jsonb  not null,
    created_at      timestamptz not null default now(),
    primary key (conversation_id, seq)
);

-- учёт и результаты пишутся без внешних ключей: их сбой не должен ронять сессию
create table session_results (
    session_id text primary key,
    user_id    text        not null,
    at         timestamptz not null,
    result     jsonb       not null
);

create table usage_attempts (
    id                  bigserial primary key,
    at                  timestamptz not null,
    session_id          text        not null,
    turn                integer     not null,
    attempt             integer     not null,
    provider            text        not null,
    model               text        not null,
    provider_request_id text        not null default '',
    usage               jsonb       not null,
    error               text        not null default ''
);

create index usage_attempts_by_session on usage_attempts (session_id, id);

create table tool_usage (
    id          bigserial primary key,
    at          timestamptz not null,
    session_id  text        not null,
    tool_name   text        not null,
    duration_ms bigint      not null,
    succeeded   boolean     not null,
    cost_usd    double precision not null default 0
);

create index tool_usage_by_session on tool_usage (session_id, id);

-- бюджет берётся из конфигурации, таблица остаётся точкой роста под планы пользователей
create table plans (
    user_id    text primary key,
    budget     jsonb       not null,
    updated_at timestamptz not null default now()
);

-- +goose Down
drop table if exists plans;
drop table if exists tool_usage;
drop table if exists usage_attempts;
drop table if exists session_results;
drop table if exists messages;
drop table if exists sessions;
drop table if exists conversations;
drop table if exists users;
