-- +goose Up
-- правила поведения каноном: их правит приёмка, промпт собирается из строк.
-- истории правок хватает версии канона, поэтому строки можно удалять.

create table character_rules (
    character_id text        not null references characters (id) on delete cascade,
    slug         text        not null,
    text         text        not null,
    enabled      boolean     not null default true,
    position     integer     not null,
    updated_at   timestamptz not null default now(),
    primary key (character_id, slug)
);

create index character_rules_position_idx on character_rules (character_id, position);

-- +goose Down
drop table if exists character_rules;
