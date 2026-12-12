-- +goose Up
-- журнал попыток генерации подробности: строка на слот закрывает его от повторного прогона.
-- журнал решений life_slots сюда не годится: розыгрыш слота уже записан как none.

create table life_generation (
    conversation_id text        not null references conversations (id) on delete cascade,
    slot_at         timestamptz not null,
    outcome         text        not null check (outcome in ('in_progress', 'generated', 'refused', 'failed')),
    reason          text        not null default '',
    note_seq        bigint,
    created_at      timestamptz not null default now(),
    primary key (conversation_id, slot_at),
    foreign key (conversation_id, note_seq) references conversation_notes (conversation_id, seq)
);

-- +goose Down
drop table if exists life_generation;
