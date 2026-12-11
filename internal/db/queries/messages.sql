-- name: LastMessageSeq :one
select coalesce(max(seq), 0)::bigint as seq from messages where conversation_id = $1;

-- name: InsertMessage :exec
insert into messages (conversation_id, seq, role, parts)
values ($1, $2, $3, $4);

-- name: LoadHistory :many
select role, parts from messages where conversation_id = $1 order by seq;

-- name: LoadMessagesPage :many
select seq, role, parts from messages
where conversation_id = $1 and ($2::bigint = 0 or seq < $2)
order by seq desc
limit $3;

-- name: FirstMessage :one
select seq, role, parts from messages
where conversation_id = $1 and role in ('user', 'assistant')
order by seq
limit 1;
