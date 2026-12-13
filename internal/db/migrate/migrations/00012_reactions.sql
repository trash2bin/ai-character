-- +goose Up
-- реакция на реплику: одна на человека и реплику, снятие удаляет строку.
-- таблица живёт отдельно от числового профиля манеры: пилюля под ответом осталась, регулятор убран.

create table message_reactions (
    id              bigserial   primary key,
    conversation_id text        not null,
    seq             bigint      not null,
    user_id         text        not null references users (id) on delete cascade,
    reaction        text        not null check (reaction in ('love', 'laugh', 'fire', 'confused')),
    created_at      timestamptz not null default now(),
    unique (conversation_id, seq, user_id),
    foreign key (conversation_id, seq) references messages (conversation_id, seq) on delete cascade
);

-- +goose Down
drop table message_reactions;
