# Миграции

Сюда кладутся файлы `NNNNN_имя.sql` в формате goose:

```sql
-- +goose Up
CREATE TABLE example (id uuid PRIMARY KEY);

-- +goose Down
DROP TABLE example;
```

Пока файлов нет: схема появится вместе с реализациями store в задачах 3.1-3.3.
Функции и `DO`-блоки требуют `-- +goose StatementBegin` / `StatementEnd`, после такой
миграции нужно прогнать `make generate` и убедиться, что sqlc разобрал схему.
