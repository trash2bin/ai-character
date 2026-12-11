-- +goose Up
-- канон персонажа: устойчивые черты, друзья, словарь тем и версии профиля.
-- удаление друга запрещено триггером: прошлые упоминания должны оставаться объяснимыми.

create type friend_kind as enum ('colleague', 'friend', 'neighbour', 'family', 'mentor');

create table characters (
    id            text primary key,
    name          text        not null,
    age           integer     not null check (age > 0),
    origin        text        not null,
    job           text        not null,
    biography     text        not null,
    habits        jsonb       not null default '[]'::jsonb,
    interests     jsonb       not null default '[]'::jsonb,
    speech_quirks jsonb       not null default '[]'::jsonb,
    greeting      text        not null,
    temperament   jsonb       not null,
    updated_at    timestamptz not null default now()
);

create table character_friends (
    character_id text        not null references characters (id) on delete cascade,
    slug         text        not null,
    name         text        not null,
    age          integer     not null default 0,
    kind         friend_kind not null,
    role         text        not null,
    relation     text        not null,
    warmth       double precision not null check (warmth between 0 and 1),
    met          text        not null default '',
    archived     boolean     not null default false,
    primary key (character_id, slug)
);

create table character_topics (
    character_id text  not null references characters (id) on delete cascade,
    slug         text  not null,
    label        text  not null,
    synonyms     jsonb not null default '[]'::jsonb,
    primary key (character_id, slug)
);

create table character_versions (
    character_id text        not null references characters (id) on delete cascade,
    version      integer     not null check (version > 0),
    snapshot     jsonb       not null,
    created_at   timestamptz not null default now(),
    primary key (character_id, version)
);

-- какая версия профиля действовала в сессии: нужно, чтобы объяснить старый ответ.
create table session_profiles (
    session_id   text        primary key,
    character_id text        not null,
    version      integer     not null,
    created_at   timestamptz not null default now()
);

-- +goose StatementBegin
create function character_friends_keep_history() returns trigger
    language plpgsql
as
$$
begin
    raise exception 'friends are archived, not deleted';
end;
$$;
-- +goose StatementEnd

create trigger character_friends_no_delete
    before delete
    on character_friends
    for each row
execute function character_friends_keep_history();

-- +goose Down
drop trigger if exists character_friends_no_delete on character_friends;
drop function if exists character_friends_keep_history();
drop table if exists session_profiles;
drop table if exists character_versions;
drop table if exists character_topics;
drop table if exists character_friends;
drop table if exists characters;
drop type if exists friend_kind;
