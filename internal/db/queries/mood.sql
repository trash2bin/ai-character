-- настроение: чтение состояния, журнал и его пополнение.

-- name: LoadMood :one
select character_id, valence, energy, tension,
       baseline_valence, baseline_energy, baseline_tension, updated_at
from character_mood
where character_id = $1;

-- name: UpsertMoodBaseline :exec
insert into character_mood (character_id, valence, energy, tension,
                            baseline_valence, baseline_energy, baseline_tension)
values ($1, $2, $3, $4, $2, $3, $4)
on conflict (character_id) do update
    set baseline_valence = excluded.baseline_valence,
        baseline_energy  = excluded.baseline_energy,
        baseline_tension = excluded.baseline_tension;

-- name: SaveMoodAxes :exec
update character_mood
set valence = $2, energy = $3, tension = $4, updated_at = $5
where character_id = $1;

-- name: InsertMoodChange :one
insert into mood_changes (character_id, source, reason, source_ref,
                          delta_valence, delta_energy, delta_tension,
                          before_valence, before_energy, before_tension,
                          after_valence, after_energy, after_tension)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
on conflict (character_id, source_ref) where source = 'event' do nothing
returning id;

-- name: LockMood :one
select character_id from character_mood where character_id = $1 for update;

-- name: ListMoodChanges :many
select id, character_id, source, reason, source_ref,
       delta_valence, delta_energy, delta_tension,
       before_valence, before_energy, before_tension,
       after_valence, after_energy, after_tension, created_at
from mood_changes
where character_id = $1
order by created_at desc, id desc
limit $2;

-- name: LastMoodReason :one
select reason
from mood_changes
where character_id = $1 and source <> 'time'
order by created_at desc, id desc
limit 1;
