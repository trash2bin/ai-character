-- name: ListNewsSources :many
select id, name, level, language, url, active from news_sources order by level, id;

-- name: ListActiveNewsSources :many
select id, name, level, language, url, active from news_sources
where active and not archived
order by level, id;

-- name: UpsertNewsSource :exec
insert into news_sources (id, name, level, language, url, active, city_id)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (id) do update
set name = excluded.name,
    level = excluded.level,
    language = excluded.language,
    url = excluded.url,
    active = excluded.active,
    city_id = excluded.city_id,
    updated_at = now();

-- name: ArchiveNewsSource :execrows
update news_sources set archived = true, active = false, updated_at = now() where id = $1;

-- name: UpsertCity :exec
insert into cities (slug, name, country, timezone, language)
values ($1, $2, $3, $4, $5)
on conflict (slug) do update
set name = excluded.name,
    country = excluded.country,
    timezone = excluded.timezone,
    language = excluded.language,
    updated_at = now();

-- name: RenameCity :exec
update cities
set slug = $2, name = $3, country = $4, timezone = $5, language = $6, updated_at = now()
where slug = $1;

-- name: GetCity :one
select slug, name, country, timezone, language from cities order by slug limit 1;

-- name: UpsertCityPlace :exec
insert into city_places (id, city_id, name, kind, district, district_slug)
values ($1, $2, $3, $4, $5, $6)
on conflict (id) do update
set city_id = excluded.city_id,
    name = excluded.name,
    kind = excluded.kind,
    district = excluded.district,
    district_slug = excluded.district_slug,
    updated_at = now();

-- name: ListCityPlaces :many
select id, name, kind, district, district_slug from city_places
where not archived
  and (sqlc.narg('kind')::text is null or kind = sqlc.narg('kind')::text)
  and (sqlc.narg('district')::text is null or district_slug = sqlc.narg('district')::text)
-- работа и дом важнее кафе: модель видит те адреса, где персонаж проводит день
order by case kind
             when 'work' then 0
             when 'home' then 1
             when 'transport' then 2
             when 'cafe' then 3
             when 'park' then 4
             else 5
         end, name;

-- name: CountCities :one
select count(*) from cities;

-- name: ArchiveCityPlace :execrows
update city_places set archived = true, updated_at = now() where id = $1;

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
insert into news_items (source_id, title, summary, url, canonical_url, language, level, published_at)
values ($1, $2, $3, $4, $5, $6, $7, $8)
on conflict (canonical_url) do nothing;

-- name: ListRecentNews :many
select n.id, n.source_id, coalesce(nullif(s.name, ''), s.id)::text as source_name,
       n.title, n.summary, n.url, n.canonical_url, n.language, n.level, n.published_at
from news_items n
join news_sources s on s.id = n.source_id
where n.published_at > $1
  and ($3::text = '' or n.level = $3::text)
order by n.published_at desc, n.id desc
limit $2;

-- name: GetNewsItem :one
select n.id, n.source_id, coalesce(nullif(s.name, ''), s.id)::text as source_name,
       n.title, n.summary, n.url, n.canonical_url, n.language, n.level, n.published_at
from news_items n
join news_sources s on s.id = n.source_id
where n.id = $1;

-- name: SaveConversationNews :exec
insert into conversation_news (conversation_id, news_id, reason)
values ($1, $2, $3)
on conflict (conversation_id, news_id) do nothing;

-- name: ListConversationNews :many
select n.id, n.source_id, n.title, n.summary, n.url, n.canonical_url, n.language, n.level,
       n.published_at, coalesce(nullif(s.name, ''), s.id) as source_name,
       c.selected_at, c.reason
from conversation_news c
join news_items n on n.id = c.news_id
join news_sources s on s.id = n.source_id
where c.conversation_id = $1
order by n.published_at desc;
