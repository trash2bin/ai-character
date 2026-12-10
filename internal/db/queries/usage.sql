-- name: InsertUsageAttempt :exec
insert into usage_attempts (at, session_id, turn, attempt, provider, model, provider_request_id, usage, error)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: InsertToolUsage :exec
insert into tool_usage (at, session_id, tool_name, duration_ms, succeeded, cost_usd)
values ($1, $2, $3, $4, $5, $6);

-- name: LoadUsage :many
select at, session_id, turn, attempt, provider, model, provider_request_id, usage, error
from usage_attempts
where session_id = $1
order by id;
