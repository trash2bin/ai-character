-- name: QueueReply :one
insert into pending_messages (conversation_id, text)
values ($1, $2)
returning id;

-- name: PendingReplies :many
select id, text from pending_messages
where conversation_id = $1
order by id;

-- name: LockPendingReplies :many
select id, text from pending_messages
where conversation_id = $1
order by id
for update;

-- name: DeleteReplies :exec
delete from pending_messages
where conversation_id = $1 and id = any($2::bigint[]);

-- name: CountPendingReplies :one
select count(*) from pending_messages where conversation_id = $1;

-- name: ConversationsWithPending :many
select distinct conversation_id from pending_messages order by conversation_id;
