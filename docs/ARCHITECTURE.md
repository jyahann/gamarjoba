# GamarJoba architecture

This document describes both the system that exists at commit
`1db64f7049bce83f09c0b718e97a1ea0d256978b` and the intended closed-MVP
architecture. A component marked **planned** is not a working capability.

## Status legend

- **Current** — implemented and wired into an entrypoint.
- **Shell/contract** — a process or interface exists, but no working use case or
  adapter uses it.
- **Planned** — target design only.
- **Proposed** — a design direction that still needs an explicit decision.

## System context

Today, a user interacts with GamarJoba only through a Telegram bot. The API is a
health-only process. PostgreSQL holds product state and MinIO holds original
resume binaries. Redis is provisioned locally but unused. The worker, vacancy
providers, and LLM providers are not operational.

```mermaid
flowchart LR
    User["User"] --> Telegram["Telegram Bot API"]
    Telegram <--> Bot["Bot process<br/>CURRENT"]
    Bot <--> PostgreSQL["PostgreSQL<br/>CURRENT"]
    Bot <--> MinIO["MinIO object storage<br/>CURRENT; private policy required"]

    Operator["Operator / health probe"] --> API["API process<br/>CURRENT: health only"]
    API --> PostgreSQL

    Worker["Worker process<br/>SHELL ONLY"] -. future jobs .-> PostgreSQL
    Redis["Redis<br/>PROVISIONED, UNUSED"] -. proposed queue .-> Worker
    Sources["Job-source APIs<br/>PLANNED"] -.-> Worker
    LLMs["LLM providers<br/>PLANNED"] -.-> Worker
```

The current codebase is a Go modular monolith with three separately runnable
binaries from one module. They share source, release history, and schema rather
than being independent service codebases; the worker is only a shell.

## Architectural boundaries

The intended dependency direction is:

```text
entrypoints and adapters
        ↓
application use cases and ports
        ↓
domain models and repository contracts
```

Application and domain packages use transport-neutral types. Telegram API,
`pgx`, MinIO SDK, raw HTTP, and future provider SDK types stay in adapters.
Repository interfaces are use-case-specific rather than a generic CRUD layer.
Every user-owned entity is keyed by the internal `users.id` UUID; a Telegram ID
is an external identity, not a tenant key.

Current boundaries:

| Boundary | Location | Status |
|---|---|---|
| Normalized bot input/output | `internal/notifications` | Current |
| Transaction-scoped repositories | `internal/onboarding` plus domain repository interfaces | Current |
| Telegram file download | `internal/filesource.Source` | Current |
| Object storage | `internal/objectstorage.Storage` | Current |
| Vacancy source | `internal/connectors.Source` | Contract only |
| Structured LLM generation | `internal/llm.Provider` | Contract only |
| Background queue | `internal/app.JobQueue` | Contract only |

## Current components

### `cmd/api`

- **Responsibility:** process lifecycle and HTTP liveness/readiness.
- **Input:** environment configuration and HTTP requests.
- **Output:** `GET /health/live` and `GET /health/ready`.
- **Dependencies:** `internal/config`, `internal/app/http.go`, and PostgreSQL
  through `internal/adapters/postgres`.
- **Persistence/transaction:** none; readiness performs `pgxpool.Ping`.
- **Error handling:** configuration or initial database failure is fatal;
  readiness returns 503 when the ping fails; SIGINT/SIGTERM triggers bounded
  HTTP shutdown.

Readiness does not check migration version or required tables. There are no
product, authentication, or administration endpoints.

### `cmd/bot`

- **Responsibility:** compose the Telegram adapter, routing, onboarding,
  resume-storage use case, PostgreSQL repositories, and MinIO adapter.
- **Input:** Telegram long-poll updates plus process environment.
- **Output:** Telegram text responses and durable state/object mutations.
- **Dependencies:** Telegram Bot API, PostgreSQL, and MinIO.
- **Persistence/transaction:** use cases control short PostgreSQL transactions;
  external Telegram and MinIO calls occur outside them.
- **Error handling:** startup fails if PostgreSQL, the configured bucket, or
  Telegram `getMe` is unavailable. Consecutive polling API failures use capped
  exponential backoff. Handler failures retry after a bounded wait, but the
  current successful-fetch reset makes that wait the minimum on each repeated
  handler failure. Context cancellation stops polling and downloads.

The process is deliberately sequential:
`TELEGRAM_HANDLER_CONCURRENCY` must equal `1`. Running multiple bot replicas is
not supported by the current offset and claim semantics.

### Telegram adapter

`internal/adapters/telegram` is a small standard-library HTTP client and a
sequential poller.

- `getUpdates` requests only `message` updates, with a batch limit of 100.
- Adapter DTOs are normalized into `internal/notifications.IncomingUpdate`.
- The offset exists only in memory and advances after the handler returns nil.
- A restart starts with offset zero; the durable ledger is expected to suppress
  repeated state mutations.
- `sendMessage` occurs after committed application work. Send failures are
  logged but not placed in an outbox or retried durably.
- File download uses `getFile`, validates the returned path, refuses
  cross-origin redirects, and enforces a `maxBytes+1` stream bound.

### PostgreSQL adapter

`internal/adapters/postgres` owns the `pgx` pool, transaction manager, and
repositories for `users`, `job_search_profiles`, `telegram_updates`, and
`resumes`.

- Goose migrations in `migrations/` define schema state.
- The transaction manager supplies transaction-bound repositories to
  application callbacks.
- The adapter maps no-row/zero-affected outcomes to domain not-found behavior
  where required. Constraint/unique violations are not generally mapped to a
  domain conflict type.
- Product binaries do not run migrations automatically.

Migration `00001_enable_vector.sql` enables pgvector, but no vector column,
index, embedding repository, or query exists.

### Onboarding service

`internal/onboarding` implements deterministic command routing and the
role/market state machine. It consumes normalized input and transaction-scoped
repositories, and returns response actions without sending them.

For an accepted private update, one transaction claims the ledger record,
upserts the user, mutates the profile, marks the update processed, and commits.
Telegram delivery follows the commit.

### Resume upload service

`internal/resumeupload` coordinates metadata validation, bounded download,
temporary-file handling, SHA-256, basic PDF/DOCX validation, per-user
deduplication, MinIO storage, activation, status commands, and deletion.

The application depends on `filesource.Source` and
`objectstorage.Storage`, not on Telegram or MinIO SDK types. It uses more than
one short PostgreSQL transaction because network and object-storage I/O is kept
outside transactions.

### MinIO adapter

`internal/adapters/minio` implements `Ready`, `Put`, `Exists`, and `Delete`.
The application creates no public or presigned URLs. A test proves anonymous
access is denied for a freshly created local test bucket/object. Startup checks
bucket existence or creates it when configured; it does not audit the policy of
an arbitrary pre-existing bucket.

### `cmd/worker`

This is a **shell only**. It loads common configuration, logs that queue work is
not implemented, waits for cancellation, and exits gracefully. It does not
connect to PostgreSQL or Redis and consumes no jobs.

### Redis, vacancy, and LLM components

- Redis runs in local Compose and `REDIS_URL` is parsed, but there is no Redis
  client, adapter, producer, or consumer.
- `internal/connectors.Source` defines a provider-neutral vacancy-source
  contract but has no implementation or caller.
- `internal/llm.Provider` defines structured generation types but has no
  implementation or caller.
- `internal/analytics`, `applications`, `candidates`, `documents`,
  `embeddings`, `matching`, and `vacancies` contain package comments only.

## Current flows

### 1. Telegram update processing

```mermaid
sequenceDiagram
    participant T as Telegram
    participant P as Poller
    participant H as Bot application
    participant DB as PostgreSQL

    P->>T: getUpdates(offset)
    T-->>P: message batch
    P->>H: normalized IncomingUpdate
    H->>DB: begin + claim update_id
    alt already processed
        DB-->>H: AlreadyProcessed
    else newly claimed
        H->>DB: user/use-case mutations
        H->>DB: mark processed + commit
    end
    H-->>P: actions, nil error
    P->>T: sendMessage after commit
    P->>P: offset = update_id + 1
```

The ledger has `processing`, `processed`, and `failed` states. A failed claim is
immediately reclaimable; a processing claim becomes reclaimable after
`TELEGRAM_UPDATE_STALE_AFTER`.

Important current gap: an update found in a fresh `processing` state returns
`AlreadyProcessing` without an error. The poller then advances its offset.
Resume handling has a committed `processing` window during external I/O, so a
quick restart can acknowledge an unfinished upload before stale reclaim.
Normal onboarding claim/mutation is one transaction and does not create that
window, but it would still return the wrong success outcome for a pre-existing
fresh claim. The system must not be described as exactly-once or loss-proof.

Unsupported Telegram envelopes that cannot be normalized are skipped by the
adapter and do not enter the ledger. Non-private normalized messages are
ignored by the application.

### 2. Onboarding

```mermaid
stateDiagram-v2
    [*] --> awaiting_role: /start creates profile
    awaiting_role --> awaiting_market: valid role
    awaiting_market --> completed: valid market
    completed --> awaiting_role: /restart
    awaiting_market --> awaiting_role: /restart
    awaiting_role --> awaiting_role: /restart
```

1. The service claims the update and upserts Telegram identity in one
   PostgreSQL transaction.
2. `/start` creates or resumes a profile.
3. Role and market are trimmed, UTF-8 checked, and limited to 2–120 Unicode code
   points.
4. `/profile` reads current values and state.
5. `/restart` clears role, market, and completion time.
6. The update is marked processed in the same transaction as profile changes.
7. Response actions are sent after commit.

Salary and other search preferences are not collected.

### 3. Resume upload and activation

```mermaid
sequenceDiagram
    participant T as Telegram file API
    participant R as Resume service
    participant DB as PostgreSQL
    participant O as MinIO

    R->>DB: tx: claim, user/profile, find file_unique_id; create pending if absent
    alt file_unique_id candidate exists
        R->>O: object Exists
        alt object exists
            R->>DB: tx: activate existing, mark processed
        else object missing
            R->>DB: tx: create pending, mark downloading
            R->>T: bounded download
            R->>R: SHA-256 + basic PDF/DOCX validation
        end
    else no file_unique_id candidate
        Note over R,DB: pending/downloading committed by first transaction
        R->>T: bounded download
        R->>R: SHA-256 + basic PDF/DOCX validation
    end
    opt download path
        R->>DB: find stored checksum
        opt checksum candidate found
            R->>O: object Exists
        end
        alt usable checksum candidate
            R->>DB: tx: fail pending as duplicate, activate existing, mark processed
        else no usable checksum candidate
            R->>O: stream object without public URL
            R->>DB: tx: mark stored, activate, mark processed
            alt final database failure
                R->>O: best-effort orphan delete
            end
        end
    end
```

The first transaction validates declared metadata, checks completed onboarding,
and may deduplicate by Telegram `file_unique_id`. New uploads create a
`pending` row and immediately move it to `downloading`.

The file is written to a random temporary path with a byte bound while SHA-256
is computed. PDF validation checks `%PDF-`. DOCX validation checks a bounded ZIP
central directory and the presence of `[Content_Types].xml` and
`word/document.xml`; this is not parsing, malware scanning, or OCR.

Deduplication and activation are scoped to internal `user_id`. The object key is:

```text
resumes/{internal_user_uuid}/{resume_uuid}/original.{pdf|docx}
```

A partial unique index guarantees one active `stored` resume per user.
Checksum and Telegram file-unique indexes are non-unique, so concurrent
multi-process uploads can race.

PostgreSQL and MinIO do not share a transaction. Upload cleanup after final DB
failure is best-effort and there is no orphan reconciler. Some expected-failure
paths ignore an error while persisting `failed`, so the durable failure record
is not guaranteed in every branch.

### 4. Resume status and deletion

`/resume` claims the update, loads the active row, checks that the object exists,
and then marks the update processed. It reports an unavailable state when
metadata exists but the object does not.

`/delete_resume` deletes the active object first and marks the row `deleted` in
a later PostgreSQL transaction. A database failure after deletion can leave an
active `stored` row pointing to a missing object. Only the active object is
deleted: older inactive objects remain stored indefinitely, and the deleted
row retains audit metadata.

### 5. Profile and restart

`/profile` is read-only for the profile but still participates in ledger/user
handling. `/restart` resets only onboarding role and market. It does not delete
the user, Telegram ledger, resume objects, or resume metadata.

## Transaction, retry, and delivery guarantees

- PostgreSQL mutations within a use case transaction are atomic.
- No transaction spans Telegram, MinIO, a future vacancy API, or an LLM call.
- Telegram update handling is designed for at-least-once delivery and
  idempotent state mutation, subject to the fresh-processing acknowledgement
  gap above.
- Outgoing Telegram responses are at-most-best-effort after commit; there is no
  transactional outbox.
- PostgreSQL–MinIO state is eventually repairable in principle, but no
  reconciler currently performs that repair.
- Consecutive polling API failures use capped exponential backoff. Handler
  failures retry after a bounded wait, but currently repeat at the minimum
  delay because each successful fetch resets the backoff; there is no maximum
  lifetime/attempt count for the polling loop.
- Context cancellation propagates through database, HTTP, file, and object
  storage calls. Entrypoints handle SIGINT/SIGTERM.
- Expected validation/download failures send a safe user message instead of
  retrying the same Telegram update forever. Persistence of every failure audit
  is not yet reliable.

## Data ownership and privacy

### Current data

- `users` is the ownership root and maps one unique Telegram user ID to an
  internal UUID.
- `job_search_profiles` belongs to a user and currently stores role and market.
- `resumes` belongs to a user and stores Telegram file metadata, original
  filename, checksum, status, and sensitive object coordinates.
- `telegram_updates` stores delivery metadata and safe categories but has no FK
  to `users`.
- Original binaries use MinIO keys separated by internal user UUID. The
  application creates no public/presigned URL; the operator must enforce the
  private bucket policy.

The update ledger intentionally stores neither raw Telegram JSON nor message
text. Binary resume contents do not enter PostgreSQL. Current operational logs
omit message text, filenames, file IDs, checksums, and object keys, but they do
include update ID, Telegram user ID, internal user ID, and resume ID.

### Derived data rules for planned features

Resume text, normalized candidate facts, embeddings, rankings, cover letters,
and application records are user-derived data. A new slice must define:

- owner and access boundary;
- provenance and parser/model version;
- size and retention limits;
- whether raw prompts/responses are required at all;
- cascade behavior when a resume or account is deleted;
- deletion of every original and derived object;
- log redaction and operational metrics that avoid content.

Do not expose public MinIO URLs. Production bucket provisioning must explicitly
enforce private policy and appropriate encryption, backup, and lifecycle rules.

## Target closed-MVP architecture

```mermaid
flowchart LR
    TG["Telegram UI<br/>CURRENT"]
    OB["Onboarding/search profile<br/>CURRENT: role + market only"]
    RI["Resume storage<br/>CURRENT"]
    RP["Resume parsing<br/>PLANNED"]
    CP["Candidate profile<br/>PLANNED"]
    SP["Search plan<br/>PLANNED"]
    JC["Provider collection<br/>PLANNED"]
    VN["Normalization + provenance<br/>PLANNED"]
    DD["Deduplication<br/>PLANNED"]
    DF["Deterministic filtering<br/>PLANNED"]
    LM["LLM matching + explanation<br/>PLANNED"]
    RK["Ranking<br/>PLANNED"]
    CL["Cover letter generation<br/>PLANNED"]
    RV["Human review / permitted application<br/>PLANNED"]
    ST["Statistics<br/>PLANNED"]

    TG --> OB --> RI --> RP --> CP --> SP --> JC --> VN --> DD --> DF --> LM --> RK --> CL --> RV --> ST
```

The deterministic stages must reduce and validate data before LLM use.
Provider-specific pagination, rate limits, raw payload handling, and
normalization stay in adapters. Domain types must not become HH- or
LinkedIn-specific.

## Provider and job-runner abstractions

These are conceptual responsibilities, not requests to add all interfaces now.

### Job source

The existing `internal/connectors.Source` is the current candidate boundary for
source availability, paginated search, details, provenance, credentials by
reference, and rate-limit metadata. A concrete adapter should isolate one
provider's API, auth, cursor, and raw schema. A product use case should persist
normalized vacancies and source provenance outside the adapter.

### LLM provider

The existing `internal/llm.Provider` is a structured-generation boundary. A
future runtime layer still needs model selection, timeouts, retry classification,
budgets, prompt/model versions, JSON-schema validation, usage accounting,
redaction, and provider adapters. GPT, Claude, DeepSeek, local models, and BYOK
are possible product directions, not current support.

### Resume parser

A proposed `ResumeParser` boundary should accept a bounded private document
reference or stream and return deterministic extracted content plus warnings,
parser version, and provenance. OCR is a separate optional capability. It
should not know about Telegram messages or candidate-scoring prompts.

### Job matcher

A proposed `JobMatcher` use case should combine deterministic eligibility
results with structured semantic evidence. It should return validated scores,
reasons, and version metadata. Provider model details should remain behind
`llm.Provider`.

### Application provider

A proposed `ApplicationProvider` must expose only capabilities permitted by the
selected job source: draft, validation, approval requirement, submit, and
status. It must preserve user consent and idempotency and must not assume every
provider supports automatic submission.

### Queue/job runner

`internal/app.JobQueue` already models enqueue/consume and idempotency metadata,
but it has no implementation. Before choosing Redis, define durable job truth,
claim/retry/dead-letter semantics, crash recovery, and the database-to-queue
consistency boundary. For the first sequential ingestion worker, a PostgreSQL
claim table may be simpler than a PostgreSQL-plus-Redis dual write; that choice
is still proposed.

## Scaling path

1. **Local development — current:** Compose provides PostgreSQL, Redis, and
   MinIO; migrations and Go processes run from the host. Redis is idle.
2. **One VPS — planned:** one API, one bot, one sequential worker, managed
   process restarts, TLS/reverse proxy for health/admin needs, private object
   storage, backups, secrets, and migration release step.
3. **One sequential worker — planned:** durable PostgreSQL job/ingestion
   records, bounded extraction, explicit retry and stale-claim recovery.
4. **Several workers — planned:** atomic claims, per-user/source concurrency
   limits, unique idempotency constraints, reconciliation, and observability.
5. **Queue-backed dispatch — proposed:** add a Redis or other adapter only when
   durable database truth and dual-write recovery are defined.
6. **Separate provider adapters — planned:** per-source quotas, credentials,
   pagination, normalization, and capability matrices.
7. **Multi-provider and BYOK — proposed:** policy-driven routing, encrypted
   credential references, budgets, model/source health, and tenant isolation.

## Explicitly deferred or rejected

- Microservices, an event bus, and a workflow engine are deferred until measured
  load or operational evidence requires them.
- Browser-profile automation is not the default vacancy/application strategy;
  documented APIs and user-authorized provider integrations are preferred.
- ApplyPilot is conceptual reference material only; its code and single-user
  browser architecture are not copied.
- A consumer ChatGPT or Claude subscription is not a production LLM backend.
- A Codex/Claude CLI worker is only a temporary closed-MVP option and is not
  implemented.
- Exactly-once delivery across PostgreSQL, Telegram, MinIO, queues, or external
  providers is neither implemented nor claimed.
