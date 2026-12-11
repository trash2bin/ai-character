-- +goose Up
-- жизнь персонажа: арки, авторские события, журнал слотов и наступившие события.
-- здесь же появляется пометка источника у сообщения: первое изменение, которому она нужна.

create table life_arcs (
    id         text primary key,
    title      text        not null,
    summary    text        not null default '',
    active     boolean     not null default true,
    updated_at timestamptz not null default now()
);

create table life_events (
    id              text primary key,
    arc_id          text references life_arcs (id) on delete set null,
    kind            text             not null check (kind in ('work', 'friends', 'city', 'home', 'news')),
    text            text             not null,
    place_slug      text,
    news_topic      text,
    friend_slugs    jsonb            not null default '[]'::jsonb,
    mood_impact     jsonb            not null default '{}'::jsonb,
    tell_user       boolean          not null default false,
    chance_per_hour double precision not null check (chance_per_hour between 0 and 1),
    min_gap_hours   integer          not null default 0 check (min_gap_hours >= 0),
    active          boolean          not null default true,
    updated_at      timestamptz      not null default now()
);

create index life_events_active on life_events (active) where active;

-- журнал решений: одна строка на разыгранный слот, включая пустые
create table life_slots (
    conversation_id text        not null references conversations (id) on delete cascade,
    slot_at         timestamptz not null,
    seed            bigint      not null,
    considered      jsonb       not null default '[]'::jsonb,
    outcome         text        not null check (outcome in ('event', 'none', 'collapsed')),
    event_id        text references life_events (id),
    reason          text        not null default '',
    created_at      timestamptz not null default now(),
    primary key (conversation_id, slot_at)
);

-- наступившие события: повторный догон не создаёт вторую публикацию
create table life_occurrences (
    event_id        text        not null references life_events (id),
    conversation_id text        not null references conversations (id) on delete cascade,
    slot_at         timestamptz not null,
    published       boolean     not null default false,
    created_at      timestamptz not null default now(),
    primary key (event_id, conversation_id, slot_at)
);

alter table messages
    add column source     text not null default 'user',
    add column source_ref text;

create unique index messages_source_ref_key
    on messages (conversation_id, source, source_ref)
    where source_ref is not null;

-- +goose Down
drop index messages_source_ref_key;

alter table messages
    drop column source_ref,
    drop column source;

drop table life_occurrences;
drop table life_slots;
drop table life_events;
drop table life_arcs;
