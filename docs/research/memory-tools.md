# Долговременная память как инструменты модели

Обзор того, как существующие агентные обвязки и приложения реализуют долговременную память через **вызовы инструментов моделью**, а не через извлечение на стороне приложения. Цель: сравнить контракты и выбрать свой.

Оси сравнения для каждой системы:

- (a) имена инструментов и схема аргументов;
- (b) где лежит память;
- (c) кто решает писать и что говорит промпт;
- (d) обработка конфликтов и дублей;
- (e) стратегия попадания в контекст: всегда в промпте или по вызову;
- (f) известные режимы отказа, о которых пишут авторы.

Пометка **не подтверждено** означает, что утверждение не удалось проверить по первоисточнику.

## 0. Две принципиальные схемы

1. **Память как файлы/записи, инструменты только читают и правят.** Модель сама решает, что и куда записать. Инструменты дают ей файловые операции (Anthropic memory tool, OpenClaw, OpenAI sandbox memory, MemFS у Letta).
2. **Память как типизированные записи, инструменты дают CRUD и поиск.** Модель вызывает `manage_memory`/`archival_memory_insert`, приложение валидирует и сохраняет в БД/стор (LangMem, Letta archival, NE-Memory на чтение).

Гибрид встречается чаще, чем чистые схемы: часть памяти всегда в контексте (профиль, блок `human`), часть достаётся инструментом.

## 1. Anthropic memory tool

Источник: <https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool> (канонический адрес; `docs.claude.com/.../memory-tool` редиректит сюда).

**(a) Инструмент и аргументы.** Один инструмент, объявляется в запросе как `{"type": "memory_20250818", "name": "memory"}`; `name` обязан быть `memory`, схему приложение не задаёт, она приходит от API (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). Команды и поля:

| command | аргументы |
| --- | --- |
| `view` | `path`, опционально `view_range: [start, end]`, `end = -1` означает до конца файла |
| `create` | `path`, `file_text` |
| `str_replace` | `path`, `old_str`, `new_str` (опционален: без него `old_str` удаляется) |
| `insert` | `path`, `insert_line`, `insert_text`; `0` вставляет в начало |
| `delete` | `path`; каталог удаляется рекурсивно |
| `rename` | `old_path`, `new_path` |

**(b) Хранение.** Полностью клиентское: «The memory tool operates client-side: Claude requests file operations, and your application runs them» (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). `/memories` это префикс, который приложение отображает на своё хранилище (каталог пользователя, ключи в БД). Память живёт в приложении: следующая сессия продолжает с того же места, если приложение отдаёт тот же стор.

**(c) Политика записи.** Решает модель. API сам добавляет в системный промпт инструкцию: «IMPORTANT: ALWAYS VIEW YOUR MEMORY DIRECTORY BEFORE DOING ANYTHING ELSE... ASSUME INTERRUPTION: Your context window might be reset at any moment» (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). Приложение может усилить: «Only write down information relevant to <topic>», «keep its content up-to-date, coherent and organized... Do not create new files unless necessary» (там же).

**(d) Конфликты и дубли.** Механизма нет, кроме семантики самих команд: `str_replace` требует уникального вхождения `old_str` и обязан вернуть ошибку при нескольких совпадениях: «Multiple occurrences of old_str ... Please ensure it is unique»; `rename` не перезаписывает существующий `new_path` (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). Дедупликацию и вытеснение авторы перекладывают на организацию файлов, которую держит модель.

**(e) Попадание в контекст.** Только по вызову. Документация называет это «just-in-time context retrieval»: агент пишет то, что узнал, и читает по необходимости, «rather than loading all relevant information up front» (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). Инструмент предлагается сочетать с context editing и compaction: «compaction keeps the active context small ... and memory preserves the information that must survive summarization» (там же).

**(f) Режимы отказа.** Перечислены прямо в разделе безопасности (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>):

- path traversal: `/memories/../../secrets.env`; требуется валидировать каждый путь, отклонять `../`, URL-encoded `%2e%2e%2f`, проверять канонический путь;
- рост файлов: рекомендуется ограничивать размер файла и число символов в ответе `view`, остальное отдавать через `view_range`;
- устаревание: «Periodically delete memory files that haven't been accessed in a long time»;
- чувствительные данные: «Claude usually refuses to write sensitive information», но гарантию даёт только валидация на стороне приложения;
- большие файлы: при >999999 строк `view` обязан вернуть ошибку, текст длиннее 16000 символов обрезается.

Ошибки возвращаются как обычный `tool_result` с `is_error: true`, то есть модель видит текст и исправляется (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>).

## 2. Letta / MemGPT

**(a) Инструменты.** Канонический набор из архивной ветки сервера V1: <https://github.com/letta-ai/letta/blob/archive/letta/functions/function_sets/base.py>. Текущий сервер переехал в `letta-ai/letta-code`, V1 объявлен вышедшим из эксплуатации (<https://github.com/letta-ai/letta>, README).

Core memory (правка блоков, которые всегда в промпте):

| инструмент | аргументы |
| --- | --- |
| `core_memory_append` | `label`, `content` |
| `core_memory_replace` | `label`, `old_content`, `new_content` (пустая строка удаляет) |
| `memory_replace` | `label`, `old_string`, `new_string` (точное совпадение, обязан быть уникальным) |
| `memory_insert` | `label`, `new_string`, `insert_line` (по умолчанию -1, конец блока) |
| `memory_rethink` | `label`, `new_memory` (полная перезапись блока) |
| `memory_apply_patch` | `label`, `patch` (упрощённый unified diff, поддерживает `*** Add Block:`, `*** Delete Block:`, `*** Update Block:`) |
| `memory_finish_edits` | без аргументов, сигнал «закончил правки» |

Archival и recall:

| инструмент | аргументы |
| --- | --- |
| `archival_memory_insert` | `content`, `tags: []` |
| `archival_memory_search` | `query`, `tags`, `tag_match_mode: "any" \| "all"`, `top_k` (по умолчанию 10), `start_datetime`, `end_datetime` |
| `conversation_search` | `query`, `roles: ["assistant" \| "user" \| "tool"]`, `limit`, `start_date`, `end_date` |

Все перечисленные подписи и описания аргументов взяты из <https://github.com/letta-ai/letta/blob/archive/letta/functions/function_sets/base.py>. Описания инструментов написаны как инструкция модели: у `archival_memory_insert` прямо перечислены best practices («Store self-contained facts or summaries, not conversational fragments», «Add descriptive tags»), у `memory_replace` есть примеры «Bad example - do NOT add (view-only) line numbers to the args» (там же).

**(b) Хранение.** Два слоя: блоки памяти в состоянии агента (в БД) и archival в векторном хранилище. Блок это `label`, `description`, `value`, `limit` в символах; блоки «prepended to the agent's prompt in an XML-like format» с `chars_current` и `chars_limit` в метаданных (<https://docs.letta.com/guides/agents/memory-blocks>). В новой версии память агента это git-репозиторий, спроецированный на машину через MemFS; файлы под `system/` попадают в системный промпт каждый ход, остальное агент читает по дереву файлов (<https://docs.letta.com/agent-sdk/memory>).

**(c) Политика записи.** Решает модель, приложение задаёт только «когда». Системный промпт MemGPT объясняет устройство памяти и прямо говорит, чем править: «You can edit your core memory using the 'core_memory_append' and 'core_memory_replace' functions», «You can search your recall memory using the 'conversation_search' function», «You can write to your archival memory using the 'archival_memory_insert' and 'archival_memory_search' functions», «There is no function to search your core memory because it is always visible in your context window» (<https://github.com/letta-ai/letta/blob/archive/letta/prompts/system_prompts/memgpt_chat.py>). Роль `description` блока подчёркнута отдельно: «The `description` is the main information used by the agent to determine how to read and write to that block» (<https://docs.letta.com/guides/agents/memory-blocks>).

Отдельный механизм давления: MemGPT вставляет системное сообщение «memory pressure», когда промпт приближается к границе окна, чтобы модель успела переписать важное в working context или archival до вытеснения очереди (<https://arxiv.org/abs/2310.08560>, раздел про Queue Manager).

**(d) Конфликты и дубли.** Явной дедупликации нет. Есть инструменты «перепиши блок целиком» (`memory_rethink`, `rethink_memory`) как способ консолидации и точная замена по строке. Ошибки уникальности возвращаются модели как `ValueError` с номерами строк, где встречается `old_string` (<https://github.com/letta-ai/letta/blob/archive/letta/functions/function_sets/base.py>). Фоновая консолидация вынесена в «dreaming»: фоновые сабагенты разбирают разговоры и правят память между активными ходами, конфигурируется `trigger: off | step-count | compaction-event` (<https://docs.letta.com/agent-sdk/memory>).

**(e) Попадание в контекст.** Гибрид по построению: core memory всегда в промпте, archival и recall только по вызову. Формулировка: блоки «always visible - no retrieval needed», archival «held outside your immediate context, so you must explicitly run a retrieval/search operation» (<https://docs.letta.com/guides/agents/memory-blocks>, <https://github.com/letta-ai/letta/blob/archive/letta/prompts/system_prompts/memgpt_chat.py>).

**(f) Режимы отказа.** Из кода и документации:

- модель копирует в аргументы номера строк, которые видит в отображении блока; инструменты специально ловят это регулярками и падают с объяснением («Do not include line numbers when calling memory tools») (<https://github.com/letta-ai/letta/blob/archive/letta/functions/function_sets/base.py>);
- `old_string` не найден или встречается дважды, обе ситуации это ошибка, а не «примерно применили» (там же);
- блок ограничен `limit` символов, переполнение требует переписывания блока, а не добавления (подразумевается полем `limit`, <https://docs.letta.com/guides/agents/memory-blocks>);
- нужен ли `core_memory_append` в текущем `letta-code` по умолчанию, по документации не подтверждено (не подтверждено).

## 3. Claude Code: файловая память без инструментов (для контраста)

Источник: <https://code.claude.com/docs/en/memory>.

- `CLAUDE.md` (и `AGENTS.md` как замена) пишет человек; файл загружается в каждую сессию целиком. Авто-память (`MEMORY.md`) пишет сам Claude, она «shared across worktrees» и загружается «up to the first 200 lines or 25KB of `MEMORY.md`» (<https://code.claude.com/docs/en/memory>).
- Инструмента памяти нет: модель правит файлы обычными файловыми инструментами, а не специализированным API. Рекомендация держать файл меньше 200 строк, потому что «Longer files consume more context and reduce adherence» (там же).
- Импорты и path-scoped rules не экономят контекст: импортированные файлы грузятся вместе с импортирующим (там же).

Вывод для контраста: файловая память без инструментов работает там, где у модели уже есть полноценный доступ к файловой системе, а цена ошибки низкая. Отдельный memory tool нужен, когда файловой системы у модели нет (Anthropic API) или когда записи должны быть типизированы.

## 4. OpenAI Agents SDK / Responses API

**(a) Что есть.** Модельного инструмента памяти в SDK нет. Есть два уровня состояния разговора (<https://openai.github.io/openai-agents-python/sessions/):

- `Session` API: `get_items`, `add_items`, `pop_item`, `clear_session`; реализации `SQLiteSession`, `AsyncSQLiteSession`, `RedisSession`, `SQLAlchemySession`, `MongoDBSession`, `DaprSession`, `OpenAIConversationsSession`, `EncryptedSession`, `AdvancedSQLiteSession`;
- серверное продолжение через `conversation_id`, `previous_response_id`, `auto_previous_response_id`; в одном прогоне их нельзя совмещать с сессией;
- `OpenAIResponsesCompactionSession` поверх другой сессии, с `compaction_mode: "auto" | "previous_response_id" | "input"`.

**(b) Хранение.** История сообщений: SQLite/Redis/SQLAlchemy/Mongo/Dapr у клиента либо Conversations API у OpenAI (там же).

**(c) Политика записи.** Пишет обвязка, не модель: «Before each run: The runner automatically retrieves the conversation history ... Saving new items: The runner automatically saves user input, assistant responses, tool calls, and tool outputs» (<https://openai.github.io/openai-agents-python/sessions/>). Модель ничего не решает.

Отдельно появилась память песочных агентов: capability `Memory()` кладёт файлы в `memories/` в рабочей области песочницы. Схема чтения это прогрессивное раскрытие: в developer prompt инжектится краткая сводка `memory_summary.md`, индекс `MEMORY.md` агент ищет сам через `Shell()`, детали открывает в `rollout_summaries/`, а при включённом `live_update` правит `memories/MEMORY.md` через `Filesystem()` (<https://openai.github.io/openai-agents-python/sandbox/memory/>). Генерация памяти при этом на стороне приложения: две фазы, извлечение из файла разговора и консолидация в `MEMORY.md` и `memory_summary.md` (там же).

**(d) Конфликты.** Не описаны; для песочной памяти прямо сказано, что она может устаревать: «Agents are instructed to treat memories as guidance only and trust the current environment» (<https://openai.github.io/openai-agents-python/sandbox/memory/>).

**(e) Попадание в контекст.** История: всегда целиком либо с лимитом `SessionSettings(limit=N)`; обрезка по элементам может разорвать ход. Память песочницы: сводка всегда, индекс и детали по вызову инструментов (там же).

**(f) Режимы отказа.** Из документации сессий (<https://openai.github.io/openai-agents-python/sessions/>): при отмене прогона во время исполнения инструментов в сессии может не оказаться пары «вызов инструмента + результат», и следующий прогон это увидит; лимит истории может разрезать ход, и Responses API отклонит запрос с function call без reasoning item. Для песочной памяти: свежая песочница стартует с пустой памятью, если не переиспользовать каталог или снапшот (<https://openai.github.io/openai-agents-python/sandbox/memory/>).

## 5. LangGraph / LangMem

**(a) Инструменты.** Две фабрики, обе возвращают обычные tools с JSON Schema (<https://langchain-ai.github.io/langmem/reference/tools/>):

```python
def manage_memory(
    content: str | None = None,   # Content for new/updated memory
    id: str | None = None,        # ID of existing memory to update/delete
    action: Literal["create", "update", "delete"] = "create",
) -> str: ...

def search_memory(
    query: str,
    limit: int = 10,
    offset: int = 0,
    filter: dict | None = None,
) -> tuple[list[dict], list]: ...
```

Фабрики: `create_manage_memory_tool(namespace, *, instructions, schema, actions_permitted, store, name)`, `create_search_memory_tool(namespace, *, instructions, store, response_format, name)` (<https://langchain-ai.github.io/langmem/reference/tools/>).

**(b) Хранение.** LangGraph `BaseStore` с индексом эмбеддингов; в примерах `InMemoryStore(index={"dims": 1536, "embed": ...})`, для продакшена `AsyncPostgresStore` (<https://langchain-ai.github.io/langmem/guides/memory_tools/>). Пространство имён задаёт область: `("memories", "{langgraph_user_id}")`, `("memories", "team_a", "agent_a")` (там же).

**(c) Политика записи.** Решает модель, а фабрика подставляет инструкцию по умолчанию (<https://langchain-ai.github.io/langmem/reference/tools/>):

```text
Proactively call this tool when you:
1. Identify a new USER preference.
2. Receive an explicit USER request to remember something or otherwise alter your behavior.
3. Are working and want to record important context.
4. Identify that an existing MEMORY is incorrect or outdated.
```

Второй режим, фон: `create_memory_manager(...).invoke({"messages": conversation})` извлекает память без участия модели в диалоге (<https://langchain-ai.github.io/langmem/concepts/conceptual_guide/>). Авторы различают «hot path» (модель сознательно сохраняет) и «background» (подсознательное извлечение) (<https://langchain-ai.github.io/langmem/hot_path_quickstart/>).

**(d) Конфликты и дубли.** Частично: `manage_memory` умеет `update` по `id` и `delete`, `actions_permitted` ограничивает набор действий, `schema` (например `UserProfile`) заставляет держать один документ и обновлять его вместо накопления записей (<https://langchain-ai.github.io/langmem/reference/tools/>). Автоматического сопоставления «новая запись против старой» в инструменте нет; в фоновом менеджере это делает LLM-этап обогащения памяти, который «strives to balance memory creation and consolidation» (<https://langchain-ai.github.io/langmem/concepts/conceptual_guide/>).

**(e) Попадание в контекст.** Два варианта в одной документации: либо модель сама зовёт `search_memory` (инструмент), либо приложение подмешивает результаты `store.search(...)` в системный промпт под `<memories>` (<https://langchain-ai.github.io/langmem/guides/memory_tools/>, <https://langchain-ai.github.io/langmem/hot_path_quickstart/>).

**(f) Режимы отказа.** Названы явно: «If the system over-extracts, this could lead to reduced precision ... If it under-extracts, this could lead to low recall»; релевантность не равна косинусу, нужно учитывать важность и «strength» как функцию свежести и частоты использования (<https://langchain-ai.github.io/langmem/concepts/conceptual_guide/>).

## 6. OpenClaw

Проект существует: <https://github.com/openclaw/openclaw>, документация <https://docs.openclaw.ai>. Это self-hosted gateway, который подключает мессенджеры к агентным обвязкам, память у него файловая плюс инструменты поиска.

**(a) Инструменты.** Три инструмента от плагина `memory-core` (<https://docs.openclaw.ai/concepts/memory>):

- `memory_search`: семантический и гибридный поиск по заметкам. Аргумент количества это `maxResults` (целое ≥ 1); также принимаются алиасы `max_results` и `limit`, приоритет `maxResults` > `max_results` > `limit`; в схеме инструмента публикуется `maxResults` (<https://docs.openclaw.ai/concepts/memory-search>);
- `memory_get`: читает конкретный файл памяти или диапазон строк (<https://docs.openclaw.ai/concepts/memory>);
- `intent`: создаёт, перечисляет и отменяет «событийно-обусловленные» намерения (<https://docs.openclaw.ai/concepts/memory>).

Точные имена аргументов `memory_get` в документации не приведены (не подтверждено).

**(b) Хранение.** Markdown в рабочей области агента, по умолчанию `~/.openclaw/workspace`: `USER.md` (стабильные предпочтения и стиль), `MEMORY.md` (долговременные факты и решения), `memory/YYYY-MM-DD.md` (дневные заметки), `DREAMS.md` (сводки фоновой консолидации) (<https://docs.openclaw.ai/concepts/memory>). Индекс для поиска живёт в SQLite или PostgreSQL: на PostgreSQL нужны `unaccent`, `pg_trgm` и `vector`, гибрид это вектор плюс полнотекст (<https://docs.openclaw.ai/concepts/memory-search>).

**(c) Политика записи.** Пишет модель, обычными файловыми инструментами; отдельного `memory_write` нет. Формулировка: «If you want your agent to remember something, just ask it ... It writes the note to the appropriate file» (<https://docs.openclaw.ai/concepts/memory>). Куда писать, задано в инструкции рабочей области: `USER.md` это «current imperative directives without date/status metadata», при смене предпочтения «replace it in place instead of keeping contradictory directives»; `MEMORY.md` это курируемый слой, а не транскрипт (там же).

**(d) Конфликты и дубли.** Явная политика «заменяй на месте, не держи противоречий» в `USER.md`; фоновая консолидация («dreaming») переносит полезное из дневных заметок в `MEMORY.md` (<https://docs.openclaw.ai/concepts/memory>). Для доверия есть отдельный слой: файлы с непроверенным происхождением исключаются из автоматического контекста, в лог идёт `excluding MEMORY.md from automatic memory context: memory provenance is untrusted` (там же).

**(e) Попадание в контекст.** Смешанное: `USER.md` и `MEMORY.md` грузятся на старте сессии, дневные заметки не инжектятся, а индексируются и достаются `memory_search`/`memory_get` (<https://docs.openclaw.ai/concepts/memory>). Есть ещё «Active Memory»: скрытый сабагент делает recall до ответа с бюджетом в одну секунду, набор разрешённых инструментов задаётся `toolsAllow`, по умолчанию `["memory_search", "memory_get"]` (<https://docs.openclaw.ai/concepts/active-memory/memory-tools>).

**(f) Режимы отказа.**

- `MEMORY.md` перерос бюджет бутстрапа: файл на диске цел, но в контекст попадает усечённая копия, это считается сигналом к переносу деталей в `memory/*.md` (<https://docs.openclaw.ai/concepts/memory>);
- холодное хранилище: при истечении секундного бюджета ход идёт без автоматического recall, в лог пишется `project memory recall skipped` (<https://docs.openclaw.ai/concepts/memory>);
- закрытие области хранения: `memory_search` сообщает, что scope закрыт, лечится `openclaw plugins reload memory-core` (там же);
- ограничения PostgreSQL-поиска: запрос не более 4096 UTF-16 единиц и 128 термов, не более 200 хитов, сниппет до 700 символов, иначе ошибка до поиска (<https://docs.openclaw.ai/concepts/memory-search>);
- номера строк из `memory_search` не являются смещениями в истории сессии, читать транскрипт нужно другими инструментами (`sessions_search`, `sessions_history`) (<https://docs.openclaw.ai/concepts/memory>).

## 7. Ролевые и компаньонские приложения (SillyTavern и расширения)

**(a) Платформенная возможность.** SillyTavern умеет отдавать модели инструменты: `registerFunctionTool({name, displayName, description, parameters, action, formatMessage, shouldRegister, stealth})`, `parameters` это JSON Schema, результат обязан быть строкой, лимит рекурсии по умолчанию 5 раундов, `stealth: true` убирает вызов из видимой истории и не запускает повторную генерацию (<https://docs.sillytavern.app/for-contributors/function-calling/>). В списке примеров применения прямо названо «Store and recall important memories or facts, including RAG and database queries» (там же). Ограничения: только Chat Completion API, функцию должен включить пользователь, «There is no guarantee that an LLM will perform any function calls at all», continuations, impersonation и quiet prompts не могут вызывать инструменты (там же).

**(b) NE-Memory, память только на чтение.** Расширение регистрирует два инструмента через `ToolManager.registerFunctionTool()` (<https://github.com/Melody-0321/NE-Memory/blob/main/CODE_WIKI.md>):

| инструмент | аргументы | поведение |
| --- | --- | --- |
| `access` | `ref: string`, `entities?: string[]` | точный доступ по ссылке: `stm_12`, `ltm_3`, `95`/`msg#95` (сырое сообщение), `chain.<имя>`, `characters.<имя>`, `factions.<имя>`, `quests.<имя>` |
| `recall_memory` | `query: string`, `timeOnly?: boolean` | семантический поиск: BM25 top-40, затем LLM-синтез ответа, таймаут 3 с |

Хранение: `vault` в `chatMetadata` и localStorage, то есть память привязана к чату (там же). Политика записи: модель только читает, `access` описан как «统一的数据读取接口 ... 以只读方式», запись идёт консолидацией на стороне расширения (там же). Дедупликация: расширение кэширует `msg_ids` прошлого вызова и помечает пересечения `_already_covered`, добавляя в промпт подсказку `[DEDUP]`, чтобы модель не повторялась (там же). Отказ: при провале LLM-синтеза остаются кандидаты BM25; при смешанном языке включается перевод запроса (там же).

**(c) Memory Loom, память без инструментов.** Полностью приложение: writer-LLM пишет «субъективные» воспоминания по закрытой сцене, sidecar-LLM выбирает ключевые слова, эмбеддинги достают релевантное, всё складывается в метаданные чата; сгенерированное попадает в Pending review, а «supersession» требует отдельного подтверждения пользователем: «Committing the new memory ... does not approve the suppression automatically» (<https://github.com/ExtensionMuncher/MemoryLoom>). Полезно как описание режимов отказа: авторы отдельно держат подавление явным и не удаляют вытесненное, а провал одной стадии не валит остальные.

Вывод по разделу: в ролевых приложениях доминирует извлечение на стороне приложения, а инструменты модель получает в основном на **чтение**. Единственный найденный пример с модель-инициируемой записью в ролевом контексте это `manage_memory` в LangMem, который не ролевой (не подтверждено, что существуют популярные ролевые расширения с модель-инициируемой записью).

## 8. Сводка

| Система | Инструменты | Хранение | Кто пишет | Всегда в контексте | Конфликты |
| --- | --- | --- | --- | --- | --- |
| Anthropic memory tool | `memory` + 6 команд | файлы приложения под `/memories` | модель | нет | только уникальность `old_str` |
| Letta | `core_memory_*`, `memory_*`, `archival_memory_*`, `conversation_search` | блоки в БД + archival вектор | модель, плюс dreaming | core memory да | перезапись блока, dreaming |
| Claude Code | нет | `CLAUDE.md`, `MEMORY.md` | человек и Claude файловыми тулами | да, до 200 строк / 25KB | нет |
| OpenAI SDK | нет (сессии) | SQLite/Redis/SQL/Conversations | обвязка | история да | нет |
| OpenAI sandbox memory | `Shell`, `Filesystem` | `memories/*.md` в песочнице | модель правит, приложение генерирует | `memory_summary.md` | «trust the environment» |
| LangMem | `manage_memory`, `search_memory` | LangGraph `BaseStore` (Postgres) | модель или фоновый менеджер | по выбору | `update` по `id`, `schema` профиля |
| OpenClaw | `memory_search`, `memory_get`, `intent` | Markdown + SQLite/Postgres индекс | модель файловыми тулами | `USER.md`, `MEMORY.md` | «заменяй на месте», dreaming |
| NE-Memory | `access`, `recall_memory` | `chatMetadata`/localStorage | приложение | нет | `[DEDUP]` подсказка |

## Что из этого применимо к нашему случаю

Контекст: одно ядро на Go (`agentygo`), которое не знает о БД; инструменты приходят из приложения через `ToolProvider` и `tools.Register`; аргументы валидируются JSON Schema до хендлера, ошибка валидации возвращается модели как `ToolResult.Error` для самокоррекции; есть Postgres; один персонаж и один диалог на пользователя; данные это факты, эпизоды и настроение.

1. **Контракт Anthropic подходит нам почти буквально, но по частям.** Их модель это «клиентский инструмент, приложение исполняет, ошибка возвращается как tool_result с `is_error`» (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>). У нас это уже есть в ядре: `tools.Register` валидирует схему и возвращает `result.Error` в историю (`../agentygo/tools/tools.go`, `internal/agentengine/loop.go`). Значит memory tool это обычный `Typed[In, Out]` в приложении, пишущий в Postgres. Файловую семантику (`view`/`str_replace`/`insert`) копировать не нужно: она существует ради отсутствия структуры, а у нас структура есть.

2. **Разделение «всегда в контексте» и «по вызову» берём у Letta.** У них core memory это блоки с `label`, `description`, `limit` и `chars_current`, которые всегда в промпте, а archival только по вызову (<https://docs.letta.com/guides/agents/memory-blocks>). Наш аналог: активные факты по важности и свежести в контексте (это уже описано в `openspec/changes/memory-facts`), а эпизоды через поиск. Ключевая деталь, которую стоит перенести: `description` блока это то, по чему модель понимает, что туда писать; значит описания наших инструментов должны содержать правило записи, а не только схему.

3. **Форма инструмента: два-три грубых, а не CRUD на каждый слой.** LangMem даёт `manage_memory(content, id, action)` и `search_memory(query, limit, offset, filter)` (<https://langchain-ai.github.io/langmem/reference/tools/>). Для нас минимум:

   - `memory_fact_search(query, limit)`: ищет активные и вытесненные факты, возвращает `id`, `subject`, `property`, `value`, `source_message_id`, `status`;
   - `memory_fact_write(subject, property, value, source_message_id, confidence, importance, replaces_id?)`: один инструмент на создание и вытеснение, `replaces_id` обязателен при конфликте;
   - `memory_episode_search(query, limit)`: поверх уже запланированного индекса эпизодов.

   Аргументы описываем структурами Go: `SchemaOf` строит схему рефлексией без `$ref` и с запретом чужих полей (<https://github.com/trash2bin/agentygo/blob/main/tools/tools.go>), то есть `additionalProperties: false` получается бесплатно, а это ровно тот случай, когда модель не сможет протащить лишнее поле.

4. **Ссылка на источник как обязательный аргумент, проверяемый приложением.** Наш спек уже требует `source_message_id` и отклоняет факт без ссылки на реплику пользователя (`openspec/changes/memory-facts/specs/memory-facts/spec.md`). Это сильнее, чем у всех рассмотренных: Anthropic и Letta вообще не требуют источника, LangMem тоже. Проверку делаем в хендлере, возвращая ошибку с полем: у ядра уже есть формат ошибки с путём (`/query` в тестах `tools_test.go`), значит сообщение вида `source_message_id: not a user message` модель сможет исправить сама.

5. **Конфликты: вытеснение вместо удаления, и это надо вернуть модели в ответе.** У Letta конфликт решается перезаписью блока, у LangMem `update` по `id`, у Memory Loom вытеснение требует отдельного подтверждения и не удаляет старое (<https://github.com/ExtensionMuncher/MemoryLoom>). Наш спек уже выбирает вытеснение с историей. Добавить стоит только одно: `memory_fact_write` возвращает `{"status":"superseded","superseded_id":...,"active":...}`, чтобы модель в том же ходе не пыталась писать второй, третий вариант факта. Дедупликацию без `replaces_id` делать нельзя: модель должна сначала найти факт поиском, иначе получим накопление почти одинаковых записей, что и описано у LangMem как over-extraction (<https://langchain-ai.github.io/langmem/concepts/conceptual_guide/>).

6. **Бюджет и лимиты берём у ядра, а не у промпта.** У Anthropic ограничение это размер файла и число символов в `view`; у OpenClaw бюджет бутстрапа с усечением; у SillyTavern лимит рекурсии 5 раундов. У нас в `core.ToolDef` есть `CallLimit`, `TimeoutMillis`, `MaxArgumentsBytes` (<https://github.com/trash2bin/agentygo/blob/main/core/types.go>). Практично: `CallLimit` на write-инструмент (например 3 за ход), `MaxArgumentsBytes` на текст факта, чтобы одна реплика не залила килобайты.

7. **Давление памяти как отдельный сигнал, а не как ошибка.** MemGPT вставляет предупреждение при приближении к границе окна (<https://arxiv.org/abs/2310.08560>). Наш аналог дешевле: в контекст идёт счётчик «активных фактов N из лимита M», и когда N близко к M, в системное сообщение добавляется строка с просьбой объединить или понизить важность. Это снимает главный режим отказа файловых схем: рост без конца.

8. **Чего не брать.** Файловую семантику с путями и защитой от `../` (<https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool>): у нас нет файловой системы, а весь класс атак исчезает вместе с ней. Не брать и «модель правит настроение»: настроение должно оставаться детерминированным состоянием приложения, иначе персонаж начнёт объявлять себе эмоции; из рассмотренных систем настроение никто модели не отдаёт (не подтверждено, что кто-то отдаёт, но и примера обратного не найдено).

9. **Открытый вопрос к спеку.** Сейчас `memory-facts` фиксирует извлечение отдельным вызовом модели после хода. Модель-инициируемая запись (`memory_fact_write` в ходе) и пост-ходовое извлечение это два разных механизма с разными гарантиями: первый даёт объяснимость в диалоге (модель сказала «запомнил»), второй даёт полноту и не зависит от того, догадалась ли модель вызвать инструмент. У LangMem оба режима сосуществуют и явно названы «hot path» и «background» (<https://langchain-ai.github.io/langmem/hot_path_quickstart/>), у OpenAI в песочнице тоже: модель читает и правит, а генерация идёт после прогона (<https://openai.github.io/openai-agents-python/sandbox/memory/>). Решение о том, нужны ли оба у нас, в спеке не зафиксировано, поэтому его надо принять явно, а не унаследовать по умолчанию.
