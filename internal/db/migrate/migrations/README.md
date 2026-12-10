# Миграции

Сюда кладутся файлы `NNNNN_имя.sql` в формате goose:

```sql
-- +goose Up
CREATE TABLE example (id uuid PRIMARY KEY);

-- +goose Down
DROP TABLE example;
```

Схема ядра лежит в `00001_kernel_schema.sql`: расширение `vector` ставится той же миграцией.
Функции и `DO`-блоки требуют `-- +goose StatementBegin` / `StatementEnd`, после такой
миграции нужно прогнать `make generate` и убедиться, что sqlc разобрал схему.
