-- +goose Up
-- профиль города отдельной записью: места и источники ссылаются на него, а не хранят копию названия.
-- страну, таймзону и язык до первого сида оставляем пустыми: сид их перезапишет, а пустой
-- профиль приложение видит как незагруженный.

create table cities (
    slug       text primary key check (length(btrim(slug)) > 0),
    name       text        not null check (length(btrim(name)) > 0),
    country    text        not null default '',
    timezone   text        not null default '',
    language   text        not null default '',
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

-- город переезжает из строки места: kind = 'city' больше не способ отличить город от кафе
insert into cities (slug, name)
select id, name from city_places where kind = 'city';

-- история могла ссылаться на город как на место: такая ссылка перестаёт быть местом
update life_events set place_slug = null
where place_slug in (select id from city_places where kind = 'city');

delete from city_places where kind = 'city';

-- если места есть, а города нет, город восстановить нечем: пусть накат скажет об этом прямо
-- +goose StatementBegin
do $$
begin
    if exists (select 1 from city_places) and not exists (select 1 from cities) then
        raise exception 'city_places has rows but cities is empty: restore the city profile before migrating';
    end if;
end $$;
-- +goose StatementEnd

alter table city_places add column city_id text;
update city_places set city_id = (select slug from cities order by slug limit 1);
alter table city_places alter column city_id set not null;
alter table city_places add constraint city_places_city_fk
    foreign key (city_id) references cities (slug) on update cascade on delete restrict;

alter table city_places add column archived boolean not null default false;
-- район адресуется слагом, а человеку показывается название: старое поле хранило слаг
alter table city_places add column district_slug text not null default '';
update city_places set district_slug = district;
create index city_places_by_city on city_places (city_id);

-- история жизни ссылается на место по идентификатору: ссылка переживает переименование места
alter table life_events add constraint life_events_place_fk
    foreign key (place_slug) references city_places (id) on delete restrict;
create index life_events_by_place on life_events (place_slug);

alter table news_sources add column city_id text references cities (slug) on update cascade on delete restrict;
alter table news_sources add column archived boolean not null default false;
update news_sources set city_id = (select slug from cities order by slug limit 1) where level = 'city';
create index news_sources_by_city on news_sources (city_id);

-- источник не удаляется физически: на него ссылаются собранные новости и след в диалогах
-- +goose StatementBegin
create function news_sources_keep_history() returns trigger
    language plpgsql
as
$$
begin
    raise exception 'news sources are archived, not deleted';
end;
$$;
-- +goose StatementEnd

create trigger news_sources_no_delete
    before delete
    on news_sources
    for each row
execute function news_sources_keep_history();

-- +goose Down
drop trigger if exists news_sources_no_delete on news_sources;
drop function if exists news_sources_keep_history();
drop index if exists news_sources_by_city;
alter table news_sources drop column if exists archived;
alter table news_sources drop column if exists city_id;
drop index if exists life_events_by_place;
alter table life_events drop constraint if exists life_events_place_fk;
drop index if exists city_places_by_city;
alter table city_places drop column if exists district_slug;
alter table city_places drop column if exists archived;
alter table city_places drop constraint if exists city_places_city_fk;
alter table city_places drop column if exists city_id;

-- город возвращается строкой места: откат обязан вернуть схему, с которой накат начинался
insert into city_places (id, name, kind)
select slug, name, 'city' from cities
on conflict (id) do nothing;

drop table cities;
