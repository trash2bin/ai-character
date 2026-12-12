-- +goose Up
-- память переживает диалог: факт остаётся, даже когда переписка удалена,
-- а источник обнуляется, чтобы удаление диалога не уносило память о человеке.

alter table memory_facts
    alter column source_conversation drop not null,
    alter column source_seq drop not null;

alter table memory_facts drop constraint memory_facts_source_conversation_source_seq_fkey;

alter table memory_facts
    add constraint memory_facts_source_conversation_source_seq_fkey
        foreign key (source_conversation, source_seq) references messages (conversation_id, seq) on delete set null;

-- +goose Down
alter table memory_facts drop constraint memory_facts_source_conversation_source_seq_fkey;

alter table memory_facts
    add constraint memory_facts_source_conversation_source_seq_fkey
        foreign key (source_conversation, source_seq) references messages (conversation_id, seq) on delete cascade;

delete from memory_facts where source_conversation is null;

alter table memory_facts
    alter column source_conversation set not null,
    alter column source_seq set not null;
