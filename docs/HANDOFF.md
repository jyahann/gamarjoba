# GamarJoba handoff

```text
Порядок восстановления контекста:
1. Прочитать AGENTS.md.
2. Прочитать docs/HANDOFF.md.
3. Прочитать docs/PROJECT_STATE.md.
4. Прочитать docs/ARCHITECTURE.md.
5. Прочитать docs/DECISIONS.md.
6. Прочитать docs/PRODUCT_CONTEXT.md.
7. Прочитать docs/NEXT_STEPS.md.
8. Проверить git status и последние коммиты.
9. Сверить документацию с кодом.
10. Только после этого предлагать изменения.
```

## What GamarJoba is

GamarJoba is a Telegram-first, server-side, multi-user service intended to
automate the job-search pipeline. The target product covers resume ingestion,
candidate/search profiles, vacancy collection, deterministic reduction,
semantic matching, personalized material, consent-aware applications, and
statistics.

At the current commit, only Telegram onboarding and secure original-resume
storage are user features. The complete AI/vacancy pipeline is a target, not
implemented behavior.

## Source of truth

Resolve contradictions in this order:

1. product code, SQL migrations, and tests;
2. Git history and current branch state;
3. `docs/PROJECT_STATE.md` and `docs/ARCHITECTURE.md`;
4. `docs/DECISIONS.md`;
5. `docs/PRODUCT_CONTEXT.md` and `docs/NEXT_STEPS.md`.

Package comments and interfaces are not proof of a working integration. See
`AGENTS.md` for binding repository rules.

## Snapshot

- Branch: `main`.
- HEAD: `1db64f7049bce83f09c0b718e97a1ea0d256978b`
  (`feat: add secure resume upload and storage`).
- At audit start, `main` was `0` ahead / `0` behind `origin/main`.
- Remote: `https://github.com/takshibayev-r/gamarjoba.git`.
- The worktree was clean before this handoff task.
- The handoff files are intentionally uncommitted; do not assume a commit was
  created after this document.

## What works

- `cmd/api`: process liveness at `/health/live`, PostgreSQL-backed readiness at
  `/health/ready`, and graceful shutdown.
- `cmd/bot`: startup checks, sequential Telegram long polling, normalized DTOs,
  durable update ledger, Telegram user upsert, onboarding, and resume routing.
- Onboarding: `/start`, `/help`, `/profile`, `/restart`; desired role and target
  market with a durable state machine.
- Resume flow: PDF/DOCX upload after onboarding; metadata and size checks;
  bounded Telegram download; SHA-256; basic content validation; MinIO storage
  without application-created public URLs; application-level per-user
  deduplication in the current sequential path; a database-enforced single
  active stored resume; `/resume` and `/delete_resume`. Startup does not audit
  the policy of an arbitrary pre-existing bucket.
- PostgreSQL migrations `00001`–`00003` and pgx repositories.

Important limits:

- `cmd/worker` is a signal-waiting shell and consumes no work.
- Redis is provisioned/configured but unused.
- pgvector is enabled but has no vector data or query.
- Vacancy, queue, and LLM interfaces have no adapters/callers.
- API has no product endpoints.
- Resume text extraction, candidate normalization, vacancy work, LLM calls,
  applications, statistics, and billing do not exist.

## Read next

After this file:

1. `docs/PROJECT_STATE.md` — exact repository/component/data/test snapshot.
2. `docs/ARCHITECTURE.md` — current flows, guarantees, gaps, and target shape.
3. `docs/DECISIONS.md` — accepted, temporary, proposed, and rejected decisions.
4. `docs/PRODUCT_CONTEXT.md` — discussion-only product assumptions and open
   questions.
5. `docs/NEXT_STEPS.md` — staged roadmap and immediate bounded task.
6. `docs/applypilot-reference-analysis.md` — conceptual analysis only; no local
   ApplyPilot checkout is required.

## First action

Do not begin by adding resume parsing, Redis, or an LLM adapter. First take
Stage 0 from `docs/NEXT_STEPS.md`: reproduce and fix the durable Telegram
update acknowledgement gap.

Specifically, prove in tests that:

- a fresh `AlreadyProcessing` claim does not let the poller acknowledge the
  update; and
- a failure to persist `failed` or final `processed` state cannot be returned as
  successful durable handling.

Keep that change isolated. The nearest product feature after it is the Stage 1
sequential, durable PDF/DOCX text-extraction worker.

## Local commands

Prerequisites: Go 1.24+, Make, and either the Docker Compose plugin or the
standalone `docker-compose` binary.

Safe external-service-free checks:

```bash
make fmt
make lint
make test
make build
git diff --check
```

`make lint` currently runs `go vet ./...`; no broader linter is configured.
`make build` writes ignored binaries to `bin/`.

Local infrastructure and migrations:

```bash
test -f .env || cp .env.example .env
# If the file was newly created, supply local secret values.
# Never overwrite, commit, or print an existing .env.
set -a
. ./.env
set +a

make infra-up
make migrate-up DATABASE_URL="$DATABASE_URL"
```

Run processes separately:

```bash
make run-api
make run-bot
make run-worker
```

The worker only waits for shutdown. Compose starts PostgreSQL, Redis, and MinIO,
not the Go processes or migrations. Redis is not needed by the current API/bot
product flows.

Integration tests:

```bash
make test-integration DATABASE_URL="$DATABASE_URL"
```

Use only a disposable local/test database. PostgreSQL integration setup runs:

```sql
TRUNCATE resumes, telegram_updates, job_search_profiles, users CASCADE;
```

Integration adapters may skip when required environment variables are absent;
inspect test output instead of treating exit zero alone as proof.

## Environment variable names

Do not copy values between accounts. In a new clone, create a local `.env` from
`.env.example`. In an existing workspace, do not open, inspect, display, or
overwrite an existing `.env`. Non-echo sourcing into the process environment is
allowed only when an explicitly requested local run needs it.

Common/API:

- `APP_ENV`
- `LOG_LEVEL`
- `SHUTDOWN_TIMEOUT`
- `API_HOST`
- `API_PORT`
- `DATABASE_URL`
- `DATABASE_CONNECT_TIMEOUT`

Bot/Telegram:

- `TELEGRAM_BOT_TOKEN`
- `TELEGRAM_POLL_TIMEOUT`
- `TELEGRAM_RETRY_MIN_BACKOFF`
- `TELEGRAM_RETRY_MAX_BACKOFF`
- `TELEGRAM_UPDATE_STALE_AFTER`
- `TELEGRAM_HANDLER_CONCURRENCY` (must currently be `1`)
- `RESUME_MAX_FILE_SIZE_BYTES`

Object storage:

- `S3_ENDPOINT`
- `S3_ACCESS_KEY`
- `S3_SECRET_KEY`
- `S3_BUCKET`
- `S3_USE_SSL`
- `S3_REGION`
- `S3_AUTO_CREATE_BUCKET`

Provisioned/future:

- `REDIS_URL`

Local Compose:

- `POSTGRES_DB`
- `POSTGRES_USER`
- `POSTGRES_PASSWORD`
- `POSTGRES_PORT`
- `MINIO_ROOT_USER`
- `MINIO_ROOT_PASSWORD`

The API needs PostgreSQL. The bot needs PostgreSQL, MinIO, and a valid Telegram
token. The current worker needs none of Redis/Telegram/MinIO because it has no
job implementation.

## Latest verification evidence

Fresh checks performed or repeated on 2026-07-24 during the handoff:

```text
GOTOOLCHAIN=local go test -count=1 ./...  PASS
GOTOOLCHAIN=local go vet ./...            PASS
GOTOOLCHAIN=local go build ./cmd/...      PASS
Compose config using .env.example         PASS
git diff --check                          PASS
```

External-service checks were run during the preceding feature task on the same
HEAD and are recorded in `docs/PROJECT_STATE.md`. They were not rerun for the
handoff because the integration database cleanup is destructive. There is no
checked-in CI run that independently proves those reported results.

## Intentional uncommitted documentation changes

This handoff task creates or updates only:

- `AGENTS.md`;
- `README.md` (architecture link plus corrected status, privacy, safe local
  setup, delivery, and next-stage wording);
- `docs/PROJECT_STATE.md`;
- `docs/ARCHITECTURE.md` (case-normalizes the previous architecture filename);
- `docs/DECISIONS.md`;
- `docs/PRODUCT_CONTEXT.md`;
- `docs/NEXT_STEPS.md`;
- `docs/HANDOFF.md`.

No product code, dependency, migration, Docker, Compose, Make, or infrastructure
change belongs in this handoff diff. Verify this with `git status` and
`git diff --name-status`.

## Main prohibitions

- Never open, inspect, print, log, summarize, commit, or paste `.env` values.
  Non-echo sourcing is allowed only for an explicitly requested local run.
- Never commit tokens, DSNs, provider credentials, user documents, raw Telegram
  payloads/message text, model prompts containing user data, or local absolute
  paths.
- Never modify, import, or copy source from an optional sibling ApplyPilot
  reference directory.
- Do not present Redis, pgvector, worker, vacancy sources, LLMs, or placeholder
  packages as implemented.
- Do not point integration tests at non-disposable data.
- Do not run multiple bot pollers or claim exactly-once delivery.
- Do not change shipped migrations; add a new one for a schema change.
- Do not commit or push unless the user explicitly asks.
- If a credential is genuinely required for an authorized real smoke test, ask
  for it directly; do not invent a different architecture. Never expose it.

## Decisions not to reopen without new evidence

- Telegram-first, server-side, multi-user product.
- Go modular monolith and current three-entrypoint layout.
- Sequential long polling for the current MVP stage.
- PostgreSQL as primary durable product truth.
- A private-policy requirement for MinIO original-resume objects; the
  application itself creates no public/presigned URLs.
- Durable privacy-minimized Telegram ledger.
- Internal UUID ownership and one active stored resume per user.
- Domain/application independence from Telegram, pgx, MinIO, and concrete
  providers.
- Deterministic collection/normalization/deduplication/filtering before LLM use.
- Provider-neutral vacancy and LLM boundaries.
- ApplyPilot as optional read-only conceptual reference, never copied.
- Public/permitted APIs and user-authorized integrations before default browser
  automation.
- Consumer ChatGPT/Claude subscriptions are not production backend capacity.
- The development assistant/model does not select the runtime product model.

The first vacancy source, launch market, extraction-text storage, Redis versus
PostgreSQL dispatch, runtime models, pricing, BYOK, statistics scope, and
application-approval boundary are open decisions. Do not silently treat them as
settled.

## Starter prompt for a new account

```text
Продолжай разработку GamarJoba в этом репозитории. Истории предыдущего чата у тебя нет, поэтому сначала восстанови контекст строго по инструкции: прочитай AGENTS.md, затем docs/HANDOFF.md, docs/PROJECT_STATE.md, docs/ARCHITECTURE.md, docs/DECISIONS.md, docs/PRODUCT_CONTEXT.md и docs/NEXT_STEPS.md; после этого проверь git status, git log и сверь существенные утверждения с кодом, миграциями и тестами. Не считай scaffolding реализованной функциональностью; не открывай, не инспектируй и не выводи содержимое .env (non-echo sourcing допустим только для явно запрошенного локального запуска); не изменяй ApplyPilot reference; не коммить и не пушь без моего явного запроса. Сначала дай краткий фактический snapshot и план Stage 0 из docs/NEXT_STEPS.md — исправление recoverable Telegram update handling — а затем реализуй этот один минимальный срез с тестами и проверками, сохранив все существующие незакоммиченные изменения.
```
