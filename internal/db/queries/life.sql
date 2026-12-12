-- name: UpsertLifeArc :exec
insert into life_arcs (id, title, summary, active, updated_at)
values ($1, $2, $3, $4, now())
on conflict (id) do update
    set title      = excluded.title,
        summary    = excluded.summary,
        active     = excluded.active,
        updated_at = now();

-- name: UpsertLifeEvent :exec
insert into life_events (id, arc_id, kind, text, place_slug, news_topic, friend_slugs, mood_impact,
                         tell_user, chance_per_hour, min_gap_hours, active, updated_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now())
on conflict (id) do update
    set arc_id          = excluded.arc_id,
        kind            = excluded.kind,
        text            = excluded.text,
        place_slug      = excluded.place_slug,
        news_topic      = excluded.news_topic,
        friend_slugs    = excluded.friend_slugs,
        mood_impact     = excluded.mood_impact,
        tell_user       = excluded.tell_user,
        chance_per_hour = excluded.chance_per_hour,
        min_gap_hours   = excluded.min_gap_hours,
        active          = excluded.active,
        updated_at      = now();

-- name: ListLifeArcs :many
select id, title, summary, active
from life_arcs
order by id;

-- name: ListActiveLifeEvents :many
select e.id, e.arc_id, e.kind, e.text, e.place_slug, e.news_topic, e.friend_slugs, e.mood_impact,
       e.tell_user, e.chance_per_hour, e.min_gap_hours, e.active
from life_events e
where e.active
  and (e.arc_id is null or exists (select 1 from life_arcs a where a.id = e.arc_id and a.active))
order by e.id;

-- name: LastLifeSlot :one
select slot_at, outcome, event_id, reason
from life_slots
where conversation_id = $1
order by slot_at desc
limit 1;

-- name: InsertLifeSlot :one
insert into life_slots (conversation_id, slot_at, seed, considered, outcome, event_id, reason)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (conversation_id, slot_at) do update
    set slot_at = life_slots.slot_at
returning outcome, event_id, reason, (xmax = 0) as inserted;

-- name: InsertLifeOccurrence :execrows
insert into life_occurrences (event_id, conversation_id, slot_at)
values ($1, $2, $3)
on conflict do nothing;

-- name: LastLifeOccurrences :many
select event_id, max(slot_at)::timestamptz as slot_at
from life_occurrences
where conversation_id = $1
group by event_id;

-- name: ListPendingLifeOccurrences :many
select o.event_id, o.slot_at, e.text, e.place_slug, e.news_topic, e.friend_slugs, e.mood_impact, e.tell_user
from life_occurrences o
join life_events e on e.id = o.event_id
where o.conversation_id = $1 and not o.published and e.tell_user
order by o.slot_at
limit $2;

-- name: MarkLifeOccurrencePublished :exec
update life_occurrences
set published = true
where event_id = $1
  and conversation_id = $2
  and slot_at = $3;

-- name: ListLifeEvents :many
select id, arc_id, kind, text, place_slug, news_topic, friend_slugs, mood_impact,
       tell_user, chance_per_hour, min_gap_hours, active
from life_events
order by id;

-- name: ClaimLifeGeneration :execrows
insert into life_generation (conversation_id, slot_at, outcome, reason)
values ($1, $2, 'in_progress', '')
on conflict (conversation_id, slot_at) do nothing;

-- name: FinishLifeGeneration :execrows
update life_generation
set outcome = $3, reason = $4, note_seq = $5
where conversation_id = $1 and slot_at = $2 and outcome = 'in_progress';

-- name: NoteSeqBySource :one
select seq from conversation_notes where conversation_id = $1 and source_ref = $2;

-- name: ListRecentLifeOccurrences :many
select o.event_id, o.slot_at, e.text, e.place_slug, e.news_topic, e.friend_slugs, e.mood_impact, e.tell_user
from life_occurrences o
         join life_events e on e.id = o.event_id
where o.conversation_id = $1
order by o.slot_at desc
limit $2;
