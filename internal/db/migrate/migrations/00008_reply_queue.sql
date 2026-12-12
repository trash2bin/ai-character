-- +goose Up
-- очередь реплик: принятая во время хода реплика ждёт ответа и переживает перезапуск.
-- в messages она попадает только когда ход, который на неё отвечает, действительно стартовал.

create table pending_messages (
    id              bigserial primary key,
    conversation_id text        not null references conversations (id) on delete cascade,
    text            text        not null,
    created_at      timestamptz not null default now()
);

create index pending_messages_by_conversation on pending_messages (conversation_id, id);

-- +goose Down
drop table if exists pending_messages;
