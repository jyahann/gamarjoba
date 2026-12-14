# Анализ ApplyPilot как архитектурного референса

Анализ выполнен по локальной копии ApplyPilot 0.3.0. Исходники не копировались и не изменялись. В workspace каталог называется `applypilot - reference`; несмотря на описание задачи, в нём нет метаданных `.git`, поэтому неизменность контролируется снимком файлов, а не `git status`.

## Как устроен ApplyPilot

ApplyPilot — однопользовательский Python CLI. Entry points: console script `applypilot.cli:app` и `python -m applypilot`. Команды `init`, `run`, `apply`, `status`, `dashboard` и `doctor` собирают следующие подсистемы:

| Подсистема | Подтверждённая реализация |
|---|---|
| Конфигурация | `~/.applypilot`: `.env`, `profile.json`, `resume.txt/pdf`, `searches.yaml`, SQLite и каталоги результатов |
| Discovery | JobSpy для нескольких job boards, прямой Workday CXS API и smart-extract для сайтов |
| Enrichment | каскад JSON-LD → CSS selectors → LLM extraction; Playwright используется для страниц |
| Pipeline | `discover → enrich → score → tailor → cover → pdf`, последовательно либо потоками |
| Состояние | единая SQLite-таблица `jobs`; nullable-поля отражают прохождение стадий |
| Matching | LLM выставляет score 1–10 по резюме и описанию; вакансии от порога 7 идут дальше |
| Дедупликация | `url` — primary key; повторная вставка считается дублем |
| LLM | общий клиент выбирает Gemini, OpenAI или OpenAI-compatible local endpoint по env |
| Tailoring | текстовые/PDF-файлы, валидация фактов и LLM judge, ограничение числа попыток |
| Application tracking | `apply_status`, timestamps, attempts, error, worker/agent id, duration и task id в `jobs` |
| Auto-apply | атомарный захват строки через SQLite, отдельные threads, Chrome CDP, Playwright MCP и Claude Code CLI |

Фоновой durable-очереди нет. В streaming mode стадии опрашивают SQLite с интервалом и координируются `threading.Event`; auto-apply workers также выбирают и блокируют строки в SQLite.

## Что переносим концептуально

- Явный pipeline с независимо повторяемыми стадиями и наблюдаемым состоянием.
- Разделение discovery, enrichment/normalization, matching, document generation и application tracking.
- Идемпотентность, ограниченные retries и фиксация причины отказа.
- Source-specific adapters за единым контрактом.
- Provider-neutral LLM boundary и структурированный результат.
- Дешёвые фильтры до дорогого LLM matching.
- Сохранение provenance исходных данных и аудита решения.

В GamarJoba эти идеи должны стать multi-user доменными моделями и background jobs, а не nullable-колонками одной таблицы.

## Что не переносим

- Код ApplyPilot и AGPL-зависимую реализацию.
- Scraping/browser automation как основной источник вакансий.
- URL как единственный ключ дедупликации.
- Локальные Chrome profiles, cookies, пароль из профиля, CAPTCHA solving и browser-driven submission.
- SQLite polling как серверную очередь.
- Единую широкую таблицу `jobs`, filesystem paths как продуктовые ссылки и process-global LLM singleton.
- Запуск LLM/браузерного агента с `bypassPermissions` и динамическим `npx ...@latest`.

## Браузерная авторизация

`apply/chrome.py` клонирует реальный Chrome profile или профиль другого worker, прямо рассчитывая сохранить session cookies. `apply/launcher.py` запускает Chrome через CDP и подключает Playwright MCP; prompt разрешает логин на сайте работодателя с email/password, обрабатывает login walls и использует Gmail MCP. Это локальная browser-session авторизация, непригодная для изолированного multi-user сервера.

В GamarJoba connector получает только ссылку на зашифрованный user credential/token. Адаптер проверяет доступность, вызывает документированный API, учитывает pagination/rate limit и никогда не передаёт секрет в доменную модель или лог. OAuth callback, encryption/rotation/revocation и per-source consent проектируются отдельно. Если API не разрешает отправку отклика, система ограничивается подготовкой материалов и tracking.

## Риски

- Scraping и селекторы хрупки; условия использования источника могут запрещать автоматизацию.
- URL-dedup не объединяет reposts, tracking URLs и одну вакансию из разных источников.
- Single-user paths и SQLite schema не обеспечивают tenant isolation.
- Состояние стадии, ошибки и доменные данные смешаны; сложны replay, audit и эволюция схемы.
- Threads + polling не дают durable delivery и горизонтального масштабирования.
- Резюме, профиль, cookies и сгенерированные документы лежат локально; для сервера нужны шифрование, ACL и retention.
- LLM output частично парсится из текста; нужны schema validation, versioned prompts, budgets и trace metadata.
- Browser agent подвергается prompt injection со страниц и имеет чрезмерные разрешения.

## Подтверждения и предположения

Подтверждены кодом: entry points, шесть стадий, источники, SQLite schema, URL-dedup, thread/polling orchestration, LLM provider detection, retries, filesystem storage, Chrome-profile cloning и application statuses.

Предположения для GamarJoba: Redis станет backend очереди, pgvector — semantic index, MinIO — хранилищем документов, а connector credentials будут ссылками на отдельное защищённое хранилище. Конкретная queue library, OAuth providers, dedup fingerprint, embedding model, схема БД и политика auto-apply пока не выбраны.
