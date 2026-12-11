-- +goose Up
-- новости города и страны: источники, состояние сбора, сами новости и след в диалоге.

create table news_sources (
    id text primary key,
    name text not null default '',
    level text not null check (level in ('city', 'country')),
    kind text not null check (kind in ('rss', 'api', 'manual')),
    language text not null check (length(btrim(language)) > 0),
    url text not null check (length(btrim(url)) > 0),
    active boolean not null default true,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create table news_source_state (
    source_id text primary key references news_sources (id) on delete cascade,
    last_success_at timestamptz,
    last_attempt_at timestamptz,
    etag text not null default '',
    last_modified text not null default '',
    last_error text not null default '',
    updated_at timestamptz not null default now()
);

-- news_items держит только заголовок, краткое описание и ссылку: полный текст не хранится
create table news_items (
    id bigserial primary key,
    source_id text not null references news_sources (id) on delete cascade,
    title text not null check (length(btrim(title)) > 0),
    summary text not null default '',
    url text not null check (length(btrim(url)) > 0),
    canonical_url text not null unique,
    language text not null check (length(btrim(language)) > 0),
    level text not null check (level in ('city', 'country')),
    published_at timestamptz not null,
    places text[] not null default '{}',
    topics text[] not null default '{}',
    created_at timestamptz not null default now()
);

create index news_items_by_published on news_items (published_at desc);
create index news_items_by_level on news_items (level, published_at desc);

-- места нужны для отбора по релевантности; city-profile расширит таблицу районами и городом
create table city_places (
    id text primary key,
    name text not null check (length(btrim(name)) > 0),
    kind text not null default '',
    district text not null default '',
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

-- какие новости попали в контекст диалога: по ним фронт показывает источники
create table conversation_news (
    conversation_id text not null references conversations (id) on delete cascade,
    news_id bigint not null references news_items (id) on delete cascade,
    -- причина отбора: по ней человек и модель видят, почему новость оказалась в контексте
    reason text not null default '',
    selected_at timestamptz not null default now(),
    primary key (conversation_id, news_id)
);

-- +goose Down

drop table if exists conversation_news;
drop table if exists city_places;
drop table if exists news_items;
drop table if exists news_source_state;
drop table if exists news_sources;
