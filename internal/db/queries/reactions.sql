-- реакции на реплику: ставит человек под ответом персонажа, читаются для показа пилюлей.

-- name: SetMessageReaction :one
insert into message_reactions (conversation_id, seq, user_id, reaction)
select sqlc.arg(conversation_id)::text, sqlc.arg(seq)::bigint, sqlc.arg(user_id)::text, sqlc.arg(reaction)::text
where exists (
    select 1
    from messages
    where conversation_id = sqlc.arg(conversation_id)::text
      and seq = sqlc.arg(seq)::bigint
      and role = 'assistant'
      -- событие жизни пишется в лог от имени персонажа, но репликой не является
      and source = 'user'
)
on conflict (conversation_id, seq, user_id) do update
    set reaction   = excluded.reaction,
        created_at = now()
returning id;

-- name: DeleteMessageReaction :execrows
delete from message_reactions
where conversation_id = sqlc.arg(conversation_id)
  and seq = sqlc.arg(seq)
  and user_id = sqlc.arg(user_id);

-- name: ListMessageReactions :many
select distinct on (seq) seq, reaction
from message_reactions
where conversation_id = sqlc.arg(conversation_id)
  and user_id = sqlc.arg(user_id)
order by seq, id desc;

-- name: ListReactionsForPrompt :many
select r.seq, r.reaction, m.parts
from message_reactions r
         join messages m on m.conversation_id = r.conversation_id and m.seq = r.seq
where r.conversation_id = sqlc.arg(conversation_id)
  and r.user_id = sqlc.arg(user_id)
order by r.seq desc
limit sqlc.arg(row_limit)::bigint;
