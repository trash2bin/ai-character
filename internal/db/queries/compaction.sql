-- name: LastStreamSeq :one
select greatest(
    coalesce((select max(m.seq) from messages m where m.conversation_id = $1), 0),
    coalesce((select max(n.seq) from conversation_notes n where n.conversation_id = $1), 0)
)::bigint as seq;

-- name: InsertNote :one
insert into conversation_notes (conversation_id, seq, kind, text, source_ref)
values ($1, $2, $3, $4, $5)
on conflict (conversation_id, source_ref) where source_ref is not null do nothing
returning seq;

-- name: ListNotes :many
select seq, kind, text, source_ref from conversation_notes
where conversation_id = $1
order by seq;

-- name: InsertSummary :one
insert into conversation_summaries (conversation_id, narrative, open_threads, covers_until_seq, status, model)
values ($1, $2, $3, $4, 'active', $5)
returning id;

-- name: DemoteSummaries :exec
update conversation_summaries set status = 'previous'
where conversation_id = $1 and status = 'active';

-- name: ActiveSummary :one
select id, narrative, open_threads, covers_until_seq, model, created_at
from conversation_summaries
where conversation_id = $1 and status = 'active';

-- name: SummariesBefore :many
select id, narrative, open_threads, covers_until_seq, model, created_at
from conversation_summaries
where conversation_id = $1 and id < $2
order by id desc;

-- name: PromoteSummary :exec
update conversation_summaries set status = 'active' where id = $1;

-- name: MessagesAfter :many
select seq, role, parts, source from messages
where conversation_id = $1 and seq > $2
order by seq;

-- name: InsertCompactionRun :one
insert into compaction_runs (conversation_id, trigger, before_tokens, after_tokens, summary_id, model, cost_usd, error)
values ($1, $2, $3, $4, $5, $6, $7, $8)
returning id;

-- name: CompactionRuns :many
select id, trigger, before_tokens, after_tokens, summary_id, model, cost_usd, error, at
from compaction_runs
where conversation_id = $1
order by id desc
limit $2;

-- name: IdleConversations :many
select c.id, c.updated_at_ms
from conversations c
where c.updated_at_ms < sqlc.arg(before_ms)::bigint
  and (c.updated_at_ms, c.id) > (sqlc.arg(after_ms)::bigint, sqlc.arg(after_id)::text)
  and exists (select 1 from messages m where m.conversation_id = c.id)
  -- служебные диалоги заданий живут под job: и сжимать их нечего: это транскрипт вызова модели
  and c.user_id not like 'job:%'
order by c.updated_at_ms, c.id
limit sqlc.arg(row_limit);

-- name: SessionRunning :one
select coalesce((state ->> 'status') in ('running'), false)::boolean as running
from sessions
where conversation_id = $1
order by updated_at_unix desc, commit_seq desc
limit 1;

-- name: UncoveredCount :one
select count(*)::bigint as count from messages
where conversation_id = $1 and seq > $2 and role <> 'system';

-- name: SessionCost :one
select coalesce((result ->> 'cost_usd')::double precision, 0)::double precision as cost
from session_results
where session_id = $1;
