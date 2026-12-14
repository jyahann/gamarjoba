# GamarJoba project state

Snapshot date: 2026-07-24 (Asia/Almaty).

This document records the repository state at commit `1db64f7049bce83f09c0b718e97a1ea0d256978b`. Product code and Git history remain authoritative.

## Status vocabulary

- **Implemented and freshly checked** — present in code and exercised during this documentation task.
- **Implemented and previously integration-checked** — present in code; external-service checks were run on the same HEAD during the preceding feature task.
- **Implemented but not externally checked here** — present in code, but this documentation task did not exercise the live dependency.
- **Contract or shell only** — types/process exist without a working adapter or use case.
- **Planned** — roadmap or product direction, not a capability.

## Repository snapshot

| Item | Value |
|---|---|
| Branch | `main` |
| HEAD | `1db64f7049bce83f09c0b718e97a1ea0d256978b` |
| HEAD subject | `feat: add secure resume upload and storage` |
| Remote | `https://github.com/takshibayev-r/gamarjoba.git` |
| Module | `github.com/takshibayev-r/gamarjoba` |
| Go version | `1.24.0` |
| Ahead/behind at audit start | `0 / 0` |
| Tags | none |
| Worktree at audit start | clean |
| Worktree after this handoff | intentionally contains only uncommitted AI/documentation changes; check `git status` |

The repository has a linear six-commit history:

| Commit | Meaning |
|---|---|
| `6214bd1` | Modular-monolith foundation, process shells, local infrastructure, initial ports, pgvector migration, ApplyPilot analysis. |
| `14ac168` | Telegram long polling, user identity, onboarding, PostgreSQL repositories, durable update ledger. |
| `7a88dee`, `7effdea` | Intermediate module/import path changes, later superseded. |
| `74ed3b5` | Canonical GitHub module path established. |
| `1db64f7` | Secure resume upload and MinIO storage slice. |

### Main directories

| Path | Current role |
|---|---|
| `cmd/api` | Health-only HTTP process backed by PostgreSQL readiness. |
| `cmd/bot` | Composition root for Telegram, onboarding, resume upload, PostgreSQL, and MinIO. |
| `cmd/worker` | Process shell; no jobs are consumed. |
| `internal/adapters/postgres` | pgx pool, transactions, and repositories. |
| `internal/adapters/telegram` | Bot API HTTP client, DTO mapping, file download, sequential poller. |
| `internal/adapters/minio` | S3-compatible object storage adapter. |
| `internal/onboarding` | Onboarding application service and messages. |
| `internal/resumeupload` | Resume upload application service and format validation. |
| `internal/users`, `searchplans`, `telegramupdates`, `resumes` | Implemented domain models and repository ports. |
| `internal/notifications`, `filesource`, `objectstorage` | Transport/storage-neutral boundaries. |
| `internal/app` | HTTP lifecycle, logger, and an unused future queue contract. |
| `internal/connectors`, `internal/llm` | Unused provider-neutral contracts. |
| `internal/analytics`, `applications`, `candidates`, `documents`, `embeddings`, `matching`, `vacancies` | Package comments only. |
| `migrations` | Goose migrations `00001` through `00003`. |
| `docs` | Architecture, decisions, product context, state, roadmap, and handoff. |

Empty local directories are not Git state and will not appear in a clone.

## Entrypoints

### `cmd/api`

Status: **implemented and freshly checked**.

- Loads environment config through `internal/config`.
- Requires `DATABASE_URL`.
- Opens and pings a `pgxpool.Pool` through `internal/adapters/postgres/pool.go`.
- Exposes only:
  - `GET /health/live`;
  - `GET /health/ready`.
- Readiness calls `pool.Ping`; it does not check Goose version or required tables.
- Handles SIGINT/SIGTERM and uses bounded HTTP shutdown.

There is no product API, authentication, admin UI, metrics endpoint, or MinIO readiness.

### `cmd/bot`

Status: **implemented and previously integration-checked**.

Startup order:

1. Load and validate bot config.
2. Connect to PostgreSQL.
3. construct MinIO adapter and check/create the configured bucket;
4. call Telegram `getMe`;
5. compose onboarding and resume services;
6. start sequential long polling.

The bot fails before polling when PostgreSQL, MinIO, or Telegram startup checks fail. The MinIO startup check verifies bucket existence/creation, not the bucket policy of an arbitrary pre-existing bucket.

### `cmd/worker`

Status: **contract or shell only**.

The process loads common config, logs that it is waiting for queue implementation, waits for cancellation, and exits gracefully. It does not connect to PostgreSQL or Redis and does not consume work.

## Implemented vertical slice 1: API lifecycle

### Flow

```text
process start
  → config validation
  → PostgreSQL pool + ping
  → HTTP live/ready
  → SIGINT/SIGTERM
  → bounded graceful shutdown
```

### Code and tests

- `cmd/api/main.go`
- `internal/app/http.go`
- `internal/adapters/postgres/pool.go`
- `internal/app/http_test.go`

Unit tests cover live 200 and ready 200/503 using injected readiness functions.

### Limitations

- Readiness proves database connectivity, not migration/schema readiness.
- No API endpoints beyond health.
- The Dockerfile defaults to this process.

## Implemented vertical slice 2: Telegram identity and onboarding

Status: **implemented and freshly unit-checked; previously PostgreSQL/Telegram smoke-checked**.

### Telegram long polling

Relevant code:

- `internal/adapters/telegram/api.go`
- `internal/adapters/telegram/poller.go`
- `cmd/bot/main.go`

Behavior:

- Uses the Telegram Bot API directly through `net/http`; no Telegram SDK types escape the adapter.
- Calls `getUpdates` with `allowed_updates=["message"]`, limit 100, and an in-memory offset.
- Handles updates sequentially; `TELEGRAM_HANDLER_CONCURRENCY` must equal `1`.
- Advances the offset after a handler returns without error.
- Consecutive `getUpdates` failures use capped exponential backoff. Handler
  failures retry the batch after a bounded wait, but a successful fetch resets
  the backoff first, so repeated handler failures currently wait only the
  configured minimum.
- Supports context cancellation.
- Logs send failures but has no outbox or durable response retry.
- Starts offset at zero after restart; the PostgreSQL ledger suppresses already-processed mutations.

Known correctness gap: if a redelivered update is still a fresh `processing`
row, the application returns `AlreadyProcessing` without error and the poller
advances the offset. Resume handling commits `processing` before external file
I/O, so a quick restart can acknowledge an unfinished upload before it becomes
reclaimable. The onboarding service has the same incorrect response for an
already-existing fresh claim, although its normal claim and mutation share one
transaction and do not themselves create that committed crash window.

### Durable Telegram update claim

Relevant code:

- `internal/telegramupdates/update.go`
- `internal/adapters/postgres/telegram_updates.go`
- table `telegram_updates`

States:

```text
new → processing → processed
                 ↘ failed → processing
processing --after stale timeout--> processing (reclaimed)
```

The ledger stores update ID, Telegram user/chat IDs, safe kind, status, attempt count, claim/processing timestamps, and a safe error category. It intentionally does not store raw Telegram payload or message text.

`Claim` uses insert-on-conflict plus `SELECT ... FOR UPDATE`. Failed rows are immediately reclaimable; processing rows are reclaimable after `TELEGRAM_UPDATE_STALE_AFTER`.

### User upsert

Relevant code:

- `internal/users/user.go`
- `internal/adapters/postgres/users.go`
- table `users`

`telegram_user_id` is the unique external identity. The product owns an internal UUID. Upsert updates chat and mutable metadata; missing metadata does not erase previous non-empty values.

### Onboarding routing

Relevant code:

- `internal/onboarding/service.go`
- `internal/onboarding/validation.go`
- `internal/onboarding/messages.go`
- `internal/searchplans/profile.go`
- `internal/adapters/postgres/search_profiles.go`
- `internal/botapp/service.go`

Supported commands:

| Command | Current behavior |
|---|---|
| `/start` | Creates or resumes onboarding without clearing prior progress. |
| `/help` | Lists current onboarding and resume commands. |
| `/profile` | Shows role, market, current state, and next action. |
| `/restart` | Clears role, market, and completion time, then returns to `awaiting_role`. |

Commands with a bot username suffix are normalized without hardcoding the username.

State machine:

```text
no profile --/start--> awaiting_role
awaiting_role --valid text--> awaiting_market
awaiting_market --valid text--> completed
completed --/restart--> awaiting_role
```

Role and market values are trimmed, UTF-8 validated, and limited to 2–120 Unicode code points. No LLM is involved.

Private unsupported attachments receive a hint. Groups, supergroups, and channels are ignored before user/profile persistence.

Known stale copy: `completedProfileText` still tells the user that resume upload will be added next, although resume upload is already implemented. This is product-code debt and was not changed by this documentation-only task.

### Transaction boundary

For onboarding, one PostgreSQL transaction performs:

```text
claim update
  → upsert user
  → create/update profile
  → mark update processed
  → commit
```

Telegram response sending occurs after commit. A crash after commit but before response leaves correct product state without a user response. Send failures are not durably retried.

## Implemented vertical slice 3: secure resume storage

Status: **implemented and freshly unit-checked; previously PostgreSQL/MinIO/Telegram-startup checked**.

### User flow

```text
private Telegram document
  → require completed onboarding
  → validate declared metadata
  → claim update + look up per-user Telegram file_unique_id
  → if an existing object is available: activate it + mark update processed
  → otherwise create pending/downloading row
  → bounded download + SHA-256 + PDF/DOCX validation
  → if an existing per-user checksum object is available: activate it
  → otherwise upload to MinIO
  → mark stored/active + mark update processed
  → send confirmation
```

`/resume` shows safe display metadata for the active resume after checking that its object exists. `/delete_resume` deletes only the active object and then marks its row deleted.

### Metadata validation

Relevant code: `internal/resumeupload/validation.go`.

- Supported extensions: `.pdf`, `.docx`.
- Supported normalized MIME values:
  - `application/pdf`;
  - `application/vnd.openxmlformats-officedocument.wordprocessingml.document`.
- Filename paths are reduced to a basename.
- A conflict between the two recognized MIME types and extension is rejected.
- Missing or another declared MIME can be accepted if extension and downloaded content confirm a supported type.
- Declared size is checked before download.

### Bounded download and temporary storage

Relevant code:

- `internal/filesource/source.go`
- `internal/adapters/telegram/api.go`
- `internal/resumeupload/service.go`

The Telegram adapter obtains the file path with `getFile`, rejects unsafe paths, and copies at most `maxBytes+1`. The application writes through a second bounded writer to an `os.CreateTemp` file, counts actual bytes, computes SHA-256, seeks for validation/upload, and removes the temp file with `defer`.

Default `RESUME_MAX_FILE_SIZE_BYTES` is 10 MiB.

### Content validation

- PDF: first five bytes must be `%PDF-`.
- DOCX: must be a ZIP containing `[Content_Types].xml` and `word/document.xml`.
- DOCX central-directory checks allow at most 1024 entries and 100 MiB total declared expanded bytes.

This is not full PDF/DOCX parsing, XML validation, malware scanning, or proof that a document is safe to render.

### SHA-256 and deduplication

Two application-level layers are scoped by internal `user_id`:

1. Telegram `file_unique_id` can reactivate an existing stored object before download.
2. SHA-256 can reactivate an existing stored object after download and before MinIO upload.

If an existing object is missing, the service attempts replacement upload instead of blindly reporting success.

The checksum and Telegram-unique indexes are not SQL-unique. Current single-process sequential polling reduces the race, but multiple bot replicas or concurrent ingestion paths could create duplicate objects/rows.

### MinIO upload and privacy boundary

Relevant code:

- `internal/objectstorage/storage.go`
- `internal/adapters/minio/storage.go`

The provider-neutral boundary exposes `Ready`, `Put`, `Delete`, and `Exists`. The adapter streams data, returns safe errors, supports context cancellation, and generates no public or presigned URLs.

Object key:

```text
resumes/{internal_user_uuid}/{resume_uuid}/original.{pdf|docx}
```

The application does not use the user filename or Telegram user ID in the key.

A local integration test verifies that a newly created test bucket/object is not anonymously readable. Startup itself does not inspect the policy of an existing bucket.

### Resume states and activation

States:

```text
pending → downloading → stored
                     ↘ failed
stored → deleted
```

`stored` requires checksum, bucket, key, and upload time. Only a stored resume can be active. A partial unique index enforces one active stored resume per user.

Replacement leaves the former resume stored and inactive; it does not delete the old object.

### Consistency and cleanup

PostgreSQL and MinIO have no shared transaction.

- On final DB failure after upload, the service attempts object deletion with a 10-second timeout.
- A crash before compensation can leave an orphan object.
- No reconciler exists.
- If `/resume` sees stored metadata but no object, it reports an unavailable state instead of claiming readiness.
- Expected upload failures attempt to mark the resume/update failed, but `expectedFailure` ignores a persistence error and still returns success to the poller. The durable failed audit state is therefore best-effort in that branch.
- Several storage-inconsistency branches also ignore an error while marking the update processed.
- `/delete_resume` deletes MinIO first. If the subsequent DB commit fails, an active stored row can temporarily point to a missing object. A redelivery may repair it, but there is no explicit compensation.

### Deletion and retention reality

- `/delete_resume` removes only the current active object.
- The row remains with status `deleted` and retains audit metadata, including original filename and storage/checksum fields.
- Older inactive stored resume objects remain indefinitely.
- There is no “delete all resumes”, account deletion use case, retention policy, or derived-data cascade.

## Current data model

### PostgreSQL extension

Migration `00001_enable_vector.sql` enables `vector`. No table currently has a vector column or vector index.

### `users`

Migration: `00002_add_telegram_onboarding.sql`.

| Property | Detail |
|---|---|
| Primary key | internal UUID |
| External key | unique `telegram_user_id BIGINT` |
| User metadata | primary chat ID, username, first/last name, language code |
| Status | only `active` is allowed |
| Time | created, updated, last seen |

Ownership root for profiles and resumes. Deleting a user cascades those tables.

### `job_search_profiles`

| Property | Detail |
|---|---|
| Key/ownership | `user_id` PK/FK to `users`, cascade delete |
| Current facts | nullable desired role and target market |
| State | `awaiting_role`, `awaiting_market`, `completed` |
| Time | completed, created, updated |

Salary, remote preference, seniority, languages, source selection, and a generated search plan are absent.

### `telegram_updates`

| Property | Detail |
|---|---|
| Primary key | global Telegram `update_id` |
| Metadata | nullable Telegram user/chat IDs and safe update kind |
| State | `processing`, `processed`, `failed` |
| Retry | attempt count, claimed time, last safe error |
| Time | processed, created, updated |

There is no FK to `users`, so user deletion does not automatically erase ledger identifiers.

### `resumes`

Migration: `00003_add_resumes.sql`.

Key fields:

- UUID primary key;
- `user_id` FK with cascade delete;
- Telegram file ID and optional unique ID;
- original filename, normalized media type, extension, byte size;
- optional SHA-256 and storage bucket/key;
- status, active flag, failure category;
- upload/create/update/delete timestamps.

Checks enforce allowed states/formats, non-negative size, required stored metadata, required deleted timestamp, and active-only-when-stored. The 10 MiB maximum is an application rule, not a database constraint.

Indexes:

- unique partial index for one active stored resume per user;
- recent-resume index;
- non-unique per-user stored checksum index;
- non-unique per-user stored Telegram unique-ID index.

## Current infrastructure

### Docker Compose

`compose.yaml` starts infrastructure only:

- `pgvector/pgvector:pg17`;
- `redis:7.4-alpine`;
- a pinned MinIO release.

All have named volumes and healthchecks. PostgreSQL’s host port is configurable; Redis and MinIO development ports are fixed. No application process or migration service is defined.

### PostgreSQL

Used by API and bot. Goose is invoked through Make with pinned CLI version `v3.24.1`. Migrations must be run before the bot; startup only pings PostgreSQL and can begin polling against an unmigrated schema.

### Redis

Status: **infrastructure and contract only**.

`REDIS_URL` is loaded and Redis runs in Compose, but there is no Redis client dependency, queue adapter, cache, or caller.

### MinIO

Used by the bot for resume objects. Local auto-create is configurable; code default is false while `.env.example` enables it for development. There is no server-side encryption configuration, lifecycle policy, retention policy, or production bucket provisioning.

### Telegram

Used by the bot for startup verification, long polling, responses, metadata, and file download. The local `.env` is ignored by Git; a new clone must provide its own token.

### Docker image and VPS readiness

The Dockerfile builds all three binaries but defaults to `/app/api`. Bot/worker require entrypoint override. Migrations are not copied into the runtime image.

There is no production Compose file, deployment pipeline, reverse-proxy/TLS setup, service manager, secret-manager integration, backup/restore procedure, or production observability stack. A one-VPS deployment is a target topology, not a ready artifact.

## Tests and verification

### Fresh checks on 2026-07-24

Run against this HEAD during the handoff task:

```text
GOTOOLCHAIN=local go test -count=1 ./...  PASS
GOTOOLCHAIN=local go vet ./...            PASS
GOTOOLCHAIN=local go build ./cmd/...      PASS
Compose config using .env.example         PASS
git diff --check                          PASS
```

The default suite made no real Telegram, PostgreSQL, Redis, or MinIO calls.

### External-service checks reported from the preceding feature task

These were run on the same HEAD (`1db64f7`) on 2026-07-23:

- Goose migration `up → down → up`, ending at version 3;
- PostgreSQL integration test;
- MinIO integration test including private access and repeated delete;
- controlled resume upload/delete using fake Telegram download with real PostgreSQL and MinIO;
- real Telegram `getMe`, polling startup, and graceful SIGINT shutdown;
- MinIO-unavailable bot fail-fast.

The results came from the preceding task execution, not from a checked-in CI record. This documentation task did not rerun destructive integration tests because they execute:

```sql
TRUNCATE resumes, telegram_updates, job_search_profiles, users CASCADE;
```

Run `make test-integration` only with a disposable development/test database and verify that tests did not merely skip because environment variables were absent.

### Test gaps

- No CI workflow or coverage threshold.
- No race-test gate.
- No codified live Telegram smoke test.
- No dedicated tests for `cmd/*`, `internal/botapp`, or worker behavior.
- No multi-process/concurrent deduplication tests.
- No test proving an arbitrary pre-existing bucket has a private policy.
- No full document parser, malware, fuzz, or adversarial file corpus.

## What is absent

The following are not working capabilities:

- resume text extraction, parsing, OCR, or derived-text lifecycle;
- normalized candidate profile;
- salary and extended search preferences;
- durable ingestion/search jobs and a queue adapter;
- vacancy source implementation, OAuth flow, credential encryption, or rate-limit persistence;
- search runs/plans beyond the onboarding profile;
- vacancy normalization, provenance persistence, and cross-source deduplication;
- deterministic eligibility filtering;
- embeddings, vector storage, semantic matching, ranking, and explanations;
- LLM provider adapter, prompt versions, validation, budgets, or evaluation;
- cover-letter or resume generation;
- approval workflow or application submission;
- application tracking and user-facing statistics;
- billing, quotas, BYOK, or model selection;
- web UI/admin panel;
- production metrics/tracing/alerting, backups, retention, or disaster recovery.

## Known risks and technical debt

### Correctness and idempotency

- `AlreadyProcessing` can be acknowledged by the poller before stale reclaim, losing an unfinished update after a quick restart or multiple processes.
- Application-level checksum/file-unique deduplication is not protected by unique SQL constraints.
- Outgoing Telegram responses are not durable and are not retried after ambiguous send failure.
- Some resume failure/inconsistency branches intentionally ignore ledger persistence errors.
- Multiple bot replicas are unsupported; there is no leader election or webhook distribution.

### PostgreSQL–MinIO consistency

- Upload compensation is best-effort and there is no orphan reconciler.
- Delete performs storage before DB and has an inverse inconsistency window.
- Old inactive resume objects have no cleanup path.
- Stored metadata can outlive the physical object.

### Privacy and security

- Database stores mutable Telegram identity metadata and resume filenames/file IDs.
- Operational logs include Telegram user ID and internal IDs, although they omit message text and resume details.
- User deletion does not cascade to `telegram_updates`.
- `/delete_resume` is not full user-data erasure.
- No malware scanning, encrypted credential vault, app-level content encryption, or retention policy.
- Local Compose ports/default credentials are development-only and unsafe as a production topology.
- Provider terms, OAuth scopes, and legal basis for automated applications are unresolved.

### Operations

- Migrations are a separate manual step and startup does not verify schema version.
- Integration tests can destroy data if pointed at the wrong database.
- Worker and Redis are not functional.
- No CI, production deploy artifacts, secrets management, backup, reconciliation, metrics, or alerting.
- A CLI-driven LLM worker would have isolation, cost, timeout, and subscription-limit risks if adopted.

### Product

- Onboarding currently collects only role and market.
- One user-facing completion message is stale.
- First job source, launch market, approval boundary, pricing, and statistics scope are unresolved.
- Current HH/API/terms assumptions must be revalidated when a provider is selected.
