-- +goose Up
-- производный контекст: скрытые заметки, сводки диалога и журнал сжатий.
-- видимый лог остаётся в messages: сжатие меняет только то, что уходит модели.

create table conversation_notes (
    conversation_id text        not null references conversations (id) on delete cascade,
    seq             bigint      not null,
    kind            text        not null check (kind in ('life', 'detail', 'service')),
    text            text        not null,
    source_ref      text,
    created_at      timestamptz not null default now(),
    primary key (conversation_id, seq)
);

create unique index conversation_notes_source_ref_key
    on conversation_notes (conversation_id, source_ref)
    where source_ref is not null;

-- сводка покрывает видимые сообщения до covers_until_seq включительно
create table conversation_summaries (
    id               bigserial primary key,
    conversation_id  text        not null references conversations (id) on delete cascade,
    narrative        text        not null,
    open_threads     jsonb       not null default '[]'::jsonb,
    covers_until_seq bigint      not null,
    status           text        not null check (status in ('active', 'previous')),
    model            text        not null default '',
    created_at       timestamptz not null default now()
);

create unique index conversation_summaries_one_active
    on conversation_summaries (conversation_id)
    where status = 'active';

create table compaction_runs (
    id              bigserial primary key,
    conversation_id text             not null references conversations (id) on delete cascade,
    trigger         text             not null check (trigger in ('hard', 'soft', 'manual')),
    before_tokens   integer          not null default 0,
    after_tokens    integer          not null default 0,
    summary_id      bigint references conversation_summaries (id) on delete set null,
    model           text             not null default '',
    cost_usd        double precision not null default 0,
    error           text             not null default '',
    at              timestamptz      not null default now()
);

create index compaction_runs_by_conversation on compaction_runs (conversation_id, id desc);

-- +goose Down
drop table if exists compaction_runs;
drop table if exists conversation_summaries;
drop table if exists conversation_notes;
