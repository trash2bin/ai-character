-- name: InsertFact :one
insert into memory_facts (user_id, subject_kind, subject_ref, property, value, importance, source_conversation, source_seq)
values (sqlc.arg(user_id), sqlc.arg(subject_kind), sqlc.arg(subject_ref), sqlc.arg(property), sqlc.arg(value),
        sqlc.arg(importance), sqlc.arg(source_conversation), sqlc.arg(source_seq))
returning id;

-- name: ActiveFact :one
select id, user_id, subject_kind, subject_ref, property, value, importance, source_conversation, source_seq,
       status, superseded_by, created_at, updated_at
from memory_facts
where user_id = sqlc.arg(user_id)
  and subject_kind = sqlc.arg(subject_kind)
  and coalesce(subject_ref, '') = sqlc.arg(subject_ref)::text
  and property = sqlc.arg(property)
  and status = 'active';

-- name: FactByID :one
select id, user_id, subject_kind, subject_ref, property, value, importance, source_conversation, source_seq,
       status, superseded_by, created_at, updated_at
from memory_facts
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id);

-- name: RetireFact :execrows
update memory_facts
set status = 'superseded', updated_at = now()
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id) and status = 'active';

-- name: LinkSuperseded :exec
update memory_facts
set superseded_by = sqlc.arg(superseded_by), updated_at = now()
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id);

-- name: DeleteFact :execrows
update memory_facts
set status = 'deleted', updated_at = now()
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id) and subject_kind = 'user' and status <> 'deleted';

-- name: InsertFactHistory :exec
insert into memory_fact_history (fact_id, action, actor, snapshot)
values (sqlc.arg(fact_id), sqlc.arg(action), sqlc.arg(actor), sqlc.arg(snapshot));

-- name: ListActiveFacts :many
select id, subject_kind, subject_ref, property, value, importance, created_at
from memory_facts
where user_id = sqlc.arg(user_id) and status = 'active'
order by importance desc, id;

-- name: ListActiveUserFacts :many
select id, subject_kind, subject_ref, property, value, importance, created_at
from memory_facts
where user_id = sqlc.arg(user_id) and status = 'active' and subject_kind = 'user'
  and not (property = 'manner' or property like 'manner:%')
order by importance desc, id;

-- name: ListActiveMannerFacts :many
select id, subject_kind, subject_ref, property, value, importance, created_at
from memory_facts
where user_id = sqlc.arg(user_id) and status = 'active' and subject_kind = 'user'
  and (property = 'manner' or property like 'manner:%')
order by importance desc, id;

-- name: CountActiveFacts :one
select count(*) from memory_facts
where user_id = sqlc.arg(user_id) and status = 'active'
  -- предпочтения к манере считаются отдельно: у них свой блок контекста
  and not (property = 'manner' or property like 'manner:%');

-- name: CountActiveUserFacts :one
select count(*) from memory_facts
where user_id = sqlc.arg(user_id) and status = 'active' and subject_kind = 'user'
  and not (property = 'manner' or property like 'manner:%');


-- name: DeactivateConversationIndex :exec
update memory_index
set active = false, updated_at = now()
where active and kind in ('episode', 'summary') and ref_id like sqlc.arg(prefix)::text || ':%';

-- name: ListFactHistory :many
select h.id, h.fact_id, h.action, h.actor, h.snapshot, h.created_at
from memory_fact_history h
         join memory_facts f on f.id = h.fact_id
where f.user_id = sqlc.arg(user_id) and h.fact_id = sqlc.arg(fact_id)
order by h.id;

-- name: MessageSource :one
select m.role, c.user_id
from messages m
         join conversations c on c.id = m.conversation_id
where m.conversation_id = sqlc.arg(conversation_id) and m.seq = sqlc.arg(seq);

-- name: LastUserMessage :one
select coalesce(max(seq), 0)::bigint from messages
where conversation_id = sqlc.arg(conversation_id) and role = 'user';

-- name: FriendExists :one
select exists (
    select 1 from character_friends
    where character_id = sqlc.arg(character_id) and slug = sqlc.arg(slug) and not archived
) as exists;

-- name: UpsertIndexRecord :exec
insert into memory_index (kind, ref_id, user_id, text, embedding, model, dims)
values (sqlc.arg(kind), sqlc.arg(ref_id), sqlc.arg(user_id), sqlc.arg(text), sqlc.arg(embedding)::vector,
        sqlc.arg(model), sqlc.arg(dims))
on conflict (kind, ref_id, model) where active
    do update set text = excluded.text, embedding = excluded.embedding, dims = excluded.dims, updated_at = now();

-- name: DeactivateIndexRecord :execrows
update memory_index
set active = false, updated_at = now()
where kind = sqlc.arg(kind) and ref_id = sqlc.arg(ref_id) and model = sqlc.arg(model) and active;

-- name: DeactivateIndexByUser :execrows
update memory_index
set active = false, updated_at = now()
where kind = sqlc.arg(kind) and ref_id = sqlc.arg(ref_id) and user_id = sqlc.arg(user_id) and active;

-- name: SearchIndex :many
select kind, ref_id, text, user_id, updated_at,
       (1 - (embedding <=> sqlc.arg(vector)::vector))::float8 as score
from memory_index
where active
  and model = sqlc.arg(model)
  and kind = any(sqlc.arg(kinds)::text[])
  and (sqlc.narg(user_id)::text is null or user_id = sqlc.narg(user_id))
  and 1 - (embedding <=> sqlc.arg(vector)::vector) >= sqlc.arg(min_score)::float8
order by embedding <=> sqlc.arg(vector)::vector
limit sqlc.arg(row_limit)::bigint;

-- name: IndexRecordExists :one
select exists (
    select 1 from memory_index
    where kind = sqlc.arg(kind) and ref_id = sqlc.arg(ref_id) and model = sqlc.arg(model)
      and active and text = sqlc.arg(text)
) as exists;

-- name: ListIndexRefs :many
select ref_id from memory_index where kind = sqlc.arg(kind) and model = sqlc.arg(model) and active;

-- name: ListEpisodeRefs :many
select ref_id from memory_index
where kind = 'episode' and model = sqlc.arg(model) and active
  and ref_id like sqlc.arg(prefix)::text || ':%';

-- name: ConversationMessages :many
select m.seq, m.role, m.parts, c.user_id
from messages m
         join conversations c on c.id = m.conversation_id
where m.conversation_id = sqlc.arg(conversation_id)
order by m.seq;

-- name: CountIndexRecords :one
select count(*) from memory_index where active and (sqlc.narg(model)::text is null or model = sqlc.narg(model));

-- name: ListActiveLoreFacts :many
select f.property, f.value, f.subject_kind, coalesce(cf.name, '')::text as friend_name
from memory_facts f
left join character_friends cf on cf.character_id = sqlc.arg(character_id) and cf.slug = f.subject_ref
where f.user_id = sqlc.arg(user_id) and f.status = 'active' and f.subject_kind in ('character', 'friend')
  and (f.subject_kind = 'character' or (cf.slug is not null and not cf.archived))
order by f.importance desc, f.id;
