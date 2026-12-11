-- +goose Up
-- настроение персонажа: три оси с базовой линией и журнал изменений.
-- журнал append-only: запись без причины и источника отклоняется ограничениями схемы.

create table character_mood (
    character_id     text primary key references characters (id) on delete cascade,
    valence          double precision not null check (valence between 0 and 1),
    energy           double precision not null check (energy between 0 and 1),
    tension          double precision not null check (tension between 0 and 1),
    baseline_valence double precision not null check (baseline_valence between 0 and 1),
    baseline_energy  double precision not null check (baseline_energy between 0 and 1),
    baseline_tension double precision not null check (baseline_tension between 0 and 1),
    updated_at       timestamptz      not null default now()
);

create table mood_changes (
    id             bigserial primary key,
    character_id   text             not null references characters (id) on delete cascade,
    source         text             not null check (source in ('tool', 'event', 'time', 'reset', 'admin')),
    reason         text             not null check (length(btrim(reason)) > 0),
    source_ref     text,
    delta_valence  double precision not null,
    delta_energy   double precision not null,
    delta_tension  double precision not null,
    before_valence double precision not null,
    before_energy  double precision not null,
    before_tension double precision not null,
    after_valence  double precision not null,
    after_energy   double precision not null,
    after_tension  double precision not null,
    created_at     timestamptz      not null default now(),
    -- влияние события обязано ссылаться на событие, иначе повтор не отличить от нового
    constraint mood_changes_event_has_ref check (source <> 'event' or source_ref is not null)
);

-- одно событие меняет настроение ровно один раз
create unique index mood_changes_event_once on mood_changes (character_id, source_ref) where source = 'event';

create index mood_changes_by_character on mood_changes (character_id, created_at desc);

-- +goose Down
drop index if exists mood_changes_by_character;
drop index if exists mood_changes_event_once;
drop table if exists mood_changes;
drop table if exists character_mood;
