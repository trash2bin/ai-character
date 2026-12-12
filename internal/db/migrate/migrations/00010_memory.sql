-- +goose Up
-- память как инструменты модели: факты с историей и общий векторный индекс.
-- размерность вектора фиксирована: HNSW не строится по колонке без размерности.

create extension if not exists vector;

create table memory_facts (
    id                  bigserial primary key,
    user_id             text        not null references users (id) on delete cascade,
    subject_kind        text        not null check (subject_kind in ('user', 'character', 'friend')),
    subject_ref         text,
    property            text        not null,
    value               text        not null,
    importance          smallint    not null default 3 check (importance between 1 and 5),
    source_conversation text        not null,
    source_seq          bigint      not null,
    status              text        not null default 'active' check (status in ('active', 'superseded', 'deleted')),
    superseded_by       bigint      references memory_facts (id),
    created_at          timestamptz not null default now(),
    updated_at          timestamptz not null default now(),
    foreign key (source_conversation, source_seq) references messages (conversation_id, seq) on delete cascade
);

-- один активный факт на свойство: конфликт виден вставкой, а не похожестью текста
create unique index memory_facts_active_key
    on memory_facts (user_id, subject_kind, coalesce(subject_ref, ''), property)
    where status = 'active';

create index memory_facts_by_user on memory_facts (user_id, status, importance desc);

-- журнал изменений факта: что было до правки и кто её сделал
create table memory_fact_history (
    id         bigserial primary key,
    fact_id    bigint      not null references memory_facts (id) on delete cascade,
    action     text        not null check (action in ('created', 'superseded', 'deleted')),
    actor      text        not null check (actor in ('model', 'human')),
    snapshot   jsonb       not null,
    created_at timestamptz not null default now()
);

create index memory_fact_history_by_fact on memory_fact_history (fact_id, id);

create table memory_index (
    id              bigserial primary key,
    kind            text        not null check (kind in ('episode', 'summary', 'fact', 'lore')),
    ref_id          text        not null,
    user_id         text,
    text            text        not null,
    embedding       vector(1536) not null,
    model           text        not null,
    dims            integer     not null,
    active          boolean     not null default true,
    updated_at      timestamptz not null default now()
);

-- повторная индексация того же источника не плодит записи
create unique index memory_index_source_key on memory_index (kind, ref_id, model) where active;

create index memory_index_embedding on memory_index using hnsw (embedding vector_cosine_ops);

-- +goose Down
drop table if exists memory_index;
drop table if exists memory_fact_history;
drop table if exists memory_facts;
