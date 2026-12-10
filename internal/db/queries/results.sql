-- name: UpsertSessionResult :exec
insert into session_results (session_id, user_id, at, result)
values ($1, $2, $3, $4)
on conflict (session_id) do update set
    user_id = excluded.user_id,
    at = excluded.at,
    result = excluded.result;
