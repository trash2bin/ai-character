-- name: UpsertUser :exec
insert into users (id) values ($1) on conflict (id) do nothing;
