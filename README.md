# GamarJoba

GamarJoba — Telegram-first AI-сервис для автоматизации поиска работы: от профиля кандидата и поиска вакансий до matching, подготовки документов и tracking откликов.

## Статус

Реализованы onboarding и безопасное хранение резюме. После завершения профиля Telegram-бот принимает PDF/DOCX до 10 MiB, скачивает файл в bounded temporary storage, проверяет содержимое, вычисляет SHA-256 и сохраняет object в MinIO без создания public/presigned URL. PostgreSQL хранит metadata, lifecycle и active resume; private policy production bucket настраивается отдельно.

Извлечение текста, PDF/DOCX parsing, OCR, embeddings, LLM-вызовы, поиск вакансий, Redis queue и отправка откликов пока не реализованы.

## Архитектурный подход

Проект остаётся modular monolith: один Go-модуль, три process entry points и явные границы домена/application/adapters. Домен не зависит от Telegram API, pgx, HTTP, Redis, MinIO или конкретного AI provider.

- `api` — HTTP server с PostgreSQL-backed `/health/ready`.
- `bot` — последовательный Telegram long poller, onboarding и resume upload.
- `worker` — процессная оболочка для будущей очереди jobs.

Telegram adapter реализован минимальным HTTP-клиентом стандартной библиотеки. PostgreSQL adapter использует `pgx/v5`, object storage — совместимый с S3 MinIO adapter. Domain/application packages не импортируют Telegram, pgx или MinIO SDK types.

Подробнее: [архитектура](docs/ARCHITECTURE.md) и [анализ ApplyPilot](docs/applypilot-reference-analysis.md).

## Поддерживаемые команды

| Команда | Поведение |
|---|---|
| `/start` | создаёт или продолжает onboarding; повторный вызов не стирает данные |
| `/profile` | показывает заполненные поля и текущий шаг |
| `/restart` | очищает роль и рынок, начинает onboarding заново |
| `/resume` | показывает active resume и его безопасную metadata |
| `/delete_resume` | физически удаляет object active resume и отмечает запись deleted |
| `/help` | показывает только работающие команды |

Поддерживаются команды с username suffix, например `/start@gamarjoba_bot`; конкретный username не хардкодится.

Onboarding принимает:

1. Желаемую должность — произвольный Unicode-текст длиной 2–120 символов.
2. Целевой рынок или локацию — такой же текст без преждевременной нормализации.

В группах, supergroups и channels бот молча игнорирует сообщения и не создаёт профиль. Sticker/photo и другие неподдерживаемые private messages получают короткую текстовую подсказку.

После завершения onboarding можно отправить документ:

- PDF: `.pdf`, нормализованный MIME `application/pdf`, обязательная `%PDF-` signature;
- DOCX: `.docx`, ZIP container с `[Content_Types].xml` и `word/document.xml`;
- максимальный фактический размер: `RESUME_MAX_FILE_SIZE_BYTES`, по умолчанию 10 MiB.

Новый валидный файл становится active, старый остаётся stored/inactive. Совпадение Telegram `file_unique_id` или SHA-256 в пределах одного пользователя повторно активирует существующую запись без второго object, только если этот object по-прежнему доступен; иначе выполняется replacement upload. `/delete_resume` удаляет только текущее active resume.

## Локальный запуск

Требуются Go 1.24+, Docker Compose (plugin или standalone binary) и Make.

```bash
test -f .env || cp .env.example .env
# Если .env был создан впервые, укажите TELEGRAM_BOT_TOKEN.
# Существующий .env не перезаписывайте, не выводите и не добавляйте в git.

set -a
. ./.env
set +a

make infra-up
make migrate-up
make run-bot
```

API запускается отдельно:

```bash
make run-api

curl http://localhost:8080/health/live
curl http://localhost:8080/health/ready
```

И `api`, и `bot` fail-fast без `DATABASE_URL`. До начала polling `bot` проверяет Telegram и доступность настроенного MinIO bucket (существование или разрешённое создание), но не аудирует policy уже существующего bucket. Worker не требует Telegram/S3-конфигурацию.

## Environment variables

| Variable | Default / назначение |
|---|---|
| `APP_ENV` | `development` |
| `LOG_LEVEL` | `info`; также `debug`, `warn`, `error` |
| `API_HOST`, `API_PORT` | `0.0.0.0`, `8080` |
| `SHUTDOWN_TIMEOUT` | `10s` |
| `DATABASE_URL` | обязательный PostgreSQL DSN для `api` и `bot` |
| `DATABASE_CONNECT_TIMEOUT` | `10s` |
| `TELEGRAM_BOT_TOKEN` | обязательный секрет только для `bot` |
| `TELEGRAM_POLL_TIMEOUT` | `30s` |
| `TELEGRAM_RETRY_MIN_BACKOFF` | `1s` |
| `TELEGRAM_RETRY_MAX_BACKOFF` | `30s` |
| `TELEGRAM_UPDATE_STALE_AFTER` | `5m` |
| `TELEGRAM_HANDLER_CONCURRENCY` | сейчас должен быть `1` для последовательного offset handling |
| `RESUME_MAX_FILE_SIZE_BYTES` | `10485760` (10 MiB) |
| `S3_ENDPOINT`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_BUCKET` | обязательны для bot |
| `S3_USE_SSL`, `S3_REGION` | transport/region object storage |
| `S3_AUTO_CREATE_BUCKET` | `true` в локальном `.env.example`; в production задаётся явно |
| `REDIS_URL` | зарезервирован для будущего queue adapter |

`.env.example` содержит только локальные development defaults. Production credentials должны приходить из secret manager/environment и не храниться plaintext в product records.

Если локальный порт PostgreSQL занят, измените `POSTGRES_PORT` и тот же порт в `DATABASE_URL`.

## Make targets

| Команда | Назначение |
|---|---|
| `make fmt` | `go fmt ./...` |
| `make lint` | `go vet ./...` |
| `make test` | unit tests без сети, Docker и PostgreSQL |
| `make test-integration` | применить migrations и запустить PostgreSQL + MinIO integration tests |
| `make build` | собрать `api`, `bot`, `worker` в `bin/` |
| `make run-api`, `make run-bot`, `make run-worker` | запуск процессов |
| `make infra-up`, `make infra-down` | локальные PostgreSQL/Redis/MinIO |
| `make migrate-up`, `make migrate-down` | Goose migrations |

## Privacy и delivery

- Update ledger не хранит raw Telegram payload, message text, документы или contact payload.
- PostgreSQL не хранит binary resume; приложение не создаёт public/presigned MinIO URLs. Private policy нового локального test bucket проверяется integration test; production policy существующего bucket должна настраиваться отдельно.
- Логи не содержат filename, Telegram file IDs, checksum, bucket/key или Telegram download URL.
- Desired role и target market сохраняются только в поисковом профиле.
- Логи не содержат bot token, DSN, message text, роль, рынок, имена или username.
- Ненормализуемые envelopes и non-private messages намеренно подтверждаются без PostgreSQL transaction. Для claimed private updates poller продвигает offset после nil-результата handler.
- Повторная доставка записи `processed` подавляется ledger; `failed` и stale `processing` намеренно доступны для повторной обработки.
- Известный gap: fresh `processing` и некоторые ошибки записи terminal ledger state сейчас могут вернуть nil и позволить offset продвинуться. До Stage 0 из `docs/NEXT_STEPS.md` loss-proof processing не заявляется.
- Ответ отправляется после commit и не входит в транзакцию. При аварии после commit, но до ответа пользователь может не получить сообщение. Exactly-once delivery не заявляется.
- Исходящие ответы пока не используют transactional outbox и автоматически не повторяются после неоднозначной сетевой ошибки.

PostgreSQL и MinIO не имеют общей transaction. При ошибке финального DB commit приложение best-effort удаляет orphan object; для production-scale потребуется отдельный reconciler.

## Следующий этап

Сначала нужен небольшой correctness slice для recoverable Telegram update handling, описанный в `docs/NEXT_STEPS.md`: незавершённый `processing` update не должен подтверждаться poller. Следующий продуктовый slice после него — отдельный resume ingestion worker с bounded PDF/DOCX text extraction и explicit lifecycle. LLM/embeddings остаются последующим этапом.
