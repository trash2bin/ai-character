-- +goose Up
-- отбор новостей больше не разбирает текст: теги места и темы уходят, вид источника тоже:
-- единственный способ доступа к ленте это адрес, и схема не должна обещать большего.

alter table news_items drop column if exists places;
alter table news_items drop column if exists topics;

-- ручной источник удаляется вместе со следом: новостей у него нет, но триггер запрещает delete
alter table news_sources disable trigger news_sources_no_delete;
delete from news_sources where kind <> 'rss';
alter table news_sources enable trigger news_sources_no_delete;

alter table news_sources drop constraint if exists news_sources_kind_check;
alter table news_sources drop column if exists kind;

-- +goose Down
-- откат возвращает форму таблиц: удалённый ручной источник восстанавливает сид.

alter table news_sources add column if not exists kind text not null default 'rss';
alter table news_sources add constraint news_sources_kind_check check (kind in ('rss', 'api', 'manual'));

alter table news_items add column if not exists places text[] not null default '{}';
alter table news_items add column if not exists topics text[] not null default '{}';
