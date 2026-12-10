-- name: CreateConversation :execrows
insert into conversations (id, user_id, created_at_unix, updated_at_ms)
values ($1, $2, $3, $4)
on conflict (id) do nothing;

-- name: LoadConversation :one
select id, user_id, created_at_unix, updated_at_ms
from conversations where id = $1;

-- name: ListConversations :many
select id, user_id, created_at_unix, updated_at_ms
from conversations
where user_id = $1
order by updated_at_ms desc, id;

-- name: LockConversation :one
select id from conversations where id = $1 for update;

-- name: TouchConversation :exec
update conversations set updated_at_ms = $2 where id = $1;
