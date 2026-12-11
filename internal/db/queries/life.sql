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
select id, arc_id, kind, text, place_slug, news_topic, friend_slugs, mood_impact,
       tell_user, chance_per_hour, min_gap_hours, active
from life_events
where active
order by id;
