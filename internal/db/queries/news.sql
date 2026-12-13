-- name: ListNewsSources :many
select id, name, level, kind, language, url, active from news_sources order by level, id;

-- name: ListActiveNewsSources :many
select id, name, level, kind, language, url, active from news_sources where active order by level, id;

-- name: UpsertNewsSource :exec
insert into news_sources (id, name, level, kind, language, url, active)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (id) do update
set name = excluded.name,
    level = excluded.level,
    kind = excluded.kind,
    language = excluded.language,
    url = excluded.url,
    active = excluded.active,
    updated_at = now();

-- name: UpsertCityPlace :exec
insert into city_places (id, name, kind, district)
values ($1, $2, $3, $4)
on conflict (id) do update
set name = excluded.name,
    kind = excluded.kind,
    district = excluded.district,
    updated_at = now();

-- name: ListCityPlaces :many
select id, name, kind, district from city_places order by id;

-- name: LoadNewsSourceState :one
select source_id, last_success_at, last_attempt_at, etag, last_modified, last_error
from news_source_state where source_id = $1;

-- name: SaveNewsSourceState :exec
insert into news_source_state (source_id, last_success_at, last_attempt_at, etag, last_modified, last_error)
values ($1, $2, $3, $4, $5, $6)
on conflict (source_id) do update
set last_success_at = coalesce(excluded.last_success_at, news_source_state.last_success_at),
    last_attempt_at = excluded.last_attempt_at,
    etag = excluded.etag,
    last_modified = excluded.last_modified,
    last_error = excluded.last_error,
    updated_at = now();

-- name: ConversationOwner :one
select user_id from conversations where id = $1;

-- name: LatestNewsAttempt :one
select coalesce(max(last_attempt_at), 'epoch'::timestamptz)::timestamptz as last_attempt_at
from news_source_state;

-- name: LatestNewsSuccess :one
select coalesce(max(last_success_at), 'epoch'::timestamptz)::timestamptz as last_success_at
from news_source_state;

-- name: InsertNewsItem :execrows
insert into news_items (source_id, title, summary, url, canonical_url, language, level, published_at, places, topics)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
on conflict (canonical_url) do nothing;

-- name: ListRecentNews :many
select n.id, n.source_id, coalesce(nullif(s.name, ''), s.id)::text as source_name,
       n.title, n.summary, n.url, n.canonical_url, n.language, n.level, n.published_at, n.places, n.topics
from news_items n
join news_sources s on s.id = n.source_id
where n.published_at > $1
  and ($3::text = '' or n.level = $3::text)
order by n.published_at desc, n.id desc
limit $2;

-- name: SaveConversationNews :exec
insert into conversation_news (conversation_id, news_id, reason)
values ($1, $2, $3)
on conflict (conversation_id, news_id) do nothing;

-- name: ListConversationNews :many
select n.id, n.source_id, n.title, n.summary, n.url, n.canonical_url, n.language, n.level,
       n.published_at, n.places, n.topics, coalesce(nullif(s.name, ''), s.id) as source_name,
       c.selected_at, c.reason
from conversation_news c
join news_items n on n.id = c.news_id
join news_sources s on s.id = n.source_id
where c.conversation_id = $1
order by n.published_at desc;

-- name: CityName :one
select name from city_places where kind = 'city' order by id limit 1;
