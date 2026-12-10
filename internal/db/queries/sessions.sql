-- name: CommitState :execrows
insert into sessions (id, conversation_id, user_id, status, commit_seq, updated_at_unix, state)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (id) do update set
    conversation_id = excluded.conversation_id,
    user_id = excluded.user_id,
    status = excluded.status,
    commit_seq = excluded.commit_seq,
    updated_at_unix = excluded.updated_at_unix,
    state = excluded.state
where excluded.commit_seq > sessions.commit_seq;

-- name: LoadState :one
select state from sessions where id = $1;

-- name: LatestState :one
select state from sessions
where conversation_id = $1
order by updated_at_unix desc, commit_seq desc
limit 1;
