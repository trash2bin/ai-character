-- +goose Up
-- числовой профиль манеры убран из проекта: предпочтения живут фактами памяти, реакции идут событием.
-- if exists оставляет миграцию безопасной на чистой базе, где этих объектов не было.

drop table if exists adaptation_history;
drop table if exists adaptation_topics;
drop table if exists adaptation_params;
alter table character_topics drop column if exists weight;

-- +goose Down
-- откат ничего не восстанавливает: числового профиля в проекте больше нет,
-- а пустые таблицы вернули бы схему, которой нечего обслуживать.
select 1;
