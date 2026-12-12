-- name: LoadCharacter :one
select id, name, age, origin, job, biography, habits, interests, speech_quirks, greeting, temperament
from characters
where id = $1;

-- name: UpsertCharacter :exec
insert into characters (id, name, age, origin, job, biography, habits, interests, speech_quirks, greeting,
                        temperament)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
on conflict (id) do update set
    name          = excluded.name,
    age           = excluded.age,
    origin        = excluded.origin,
    job           = excluded.job,
    biography     = excluded.biography,
    habits        = excluded.habits,
    interests     = excluded.interests,
    speech_quirks = excluded.speech_quirks,
    greeting      = excluded.greeting,
    temperament   = excluded.temperament,
    updated_at    = now();

-- name: ListFriends :many
select slug, name, age, kind, role, relation, warmth, met, archived
from character_friends
where character_id = $1
order by archived, warmth desc, slug;

-- name: ListActiveFriends :many
select slug, name, age, kind, role, relation, warmth, met, archived
from character_friends
where character_id = $1 and not archived
order by warmth desc, slug;

-- name: UpsertFriend :exec
insert into character_friends (character_id, slug, name, age, kind, role, relation, warmth, met)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
on conflict (character_id, slug) do update set
    name     = excluded.name,
    age      = excluded.age,
    kind     = excluded.kind,
    role     = excluded.role,
    relation = excluded.relation,
    warmth   = excluded.warmth,
    met      = excluded.met;

-- name: ArchiveFriend :execrows
update character_friends
set archived = true
where character_id = $1 and slug = $2 and not archived;

-- name: ListTopics :many
select slug, label, synonyms
from character_topics
where character_id = $1
order by slug;

-- name: UpsertTopic :exec
insert into character_topics (character_id, slug, label, synonyms)
values ($1, $2, $3, $4)
on conflict (character_id, slug) do update set
    label    = excluded.label,
    synonyms = excluded.synonyms;

-- name: CurrentVersion :one
select coalesce(max(version), 0)::integer as version
from character_versions
where character_id = $1;

-- name: InsertVersion :exec
insert into character_versions (character_id, version, snapshot)
values ($1, $2, $3);

-- name: LoadVersion :one
select snapshot
from character_versions
where character_id = $1 and version = $2;

-- name: SaveSessionProfile :exec
insert into session_profiles (session_id, character_id, version)
values ($1, $2, $3)
on conflict (session_id) do nothing;

-- name: SessionProfileVersion :one
select version
from session_profiles
where session_id = $1;

-- name: ListRules :many
select slug, text, enabled, position
from character_rules
where character_id = $1 and enabled
order by position, slug;

-- name: ListAllRules :many
select slug, text, enabled, position
from character_rules
where character_id = $1
order by position, slug;

-- name: UpsertRule :exec
insert into character_rules (character_id, slug, text, enabled, position)
values ($1, $2, $3, $4, $5)
on conflict (character_id, slug) do update set
    text       = excluded.text,
    enabled    = excluded.enabled,
    position   = excluded.position,
    updated_at = now();

-- name: DeleteRulesNotIn :exec
delete from character_rules
where character_id = $1 and slug <> all (sqlc.arg(slugs)::text[]);
