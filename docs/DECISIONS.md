# GamarJoba decision log

This log separates decisions already governing the repository from proposals
that still require validation. Repository evidence is authoritative. Where the
only evidence is the product-owner handoff directive dated 2026-07-24, the
entry says so explicitly.

Status meanings:

- **Accepted** — governs current work.
- **Temporary** — deliberately valid for a limited stage.
- **Proposed** — discussed direction; do not implement as settled policy.
- **Rejected** — do not adopt without new evidence and an explicit decision.

## D-001 — Telegram is the primary product interface

- **Status:** Accepted.
- **Context:** The product is intended to remove repository, browser, parser,
  model, and prompt setup from the user journey.
- **Decision:** Build a Telegram-first, server-side, multi-user service.
  Telegram is the primary UI; it is not the domain model or persistence layer.
- **Consequences:** Bot inputs are normalized into transport-neutral DTOs.
  Ownership uses internal UUIDs. Any later web UI is supplementary.
- **Alternatives considered:** CLI-first, local desktop agent, web-first UI.
- **Evidence:** `cmd/bot/main.go`, `internal/adapters/telegram`,
  `internal/notifications`, commit `14ac168`; product-owner handoff directive,
  2026-07-24.

## D-002 — Go modular monolith with three entrypoints

- **Status:** Accepted.
- **Context:** The closed MVP needs clear boundaries and simple operations, not
  independently scaled services.
- **Decision:** Use one Go module with domain/application/adapters separation
  and `cmd/api`, `cmd/bot`, and `cmd/worker` entrypoints.
- **Consequences:** Packages share one release and schema. Service extraction
  requires measured operational justification. The worker may remain a shell
  until a durable job use case exists.
- **Alternatives considered:** Node/Python backend, early microservices,
  event-bus or workflow-engine architecture.
- **Evidence:** `go.mod`, `cmd/*`, `internal/*`, commit `6214bd1`.

## D-003 — Long polling for the current MVP stage

- **Status:** Temporary.
- **Context:** Telegram requires either `getUpdates` or a webhook. The current
  local/VPS direction does not require a public inbound bot endpoint.
- **Decision:** Use sequential long polling now, with concurrency fixed at one,
  capped exponential backoff for consecutive polling failures, a bounded retry
  wait for handler failures, context cancellation, and a durable update ledger.
- **Consequences:** Deployment is simple, but multiple bot replicas are
  unsupported and the offset is process-local. Repeated handler failures
  currently wait only the minimum because a successful fetch resets backoff;
  this is implementation debt, not a stronger retry guarantee. Webhooks can be
  reconsidered when horizontal availability or ingress requirements justify
  them.
- **Alternatives considered:** Telegram webhook, parallel update handlers.
- **Evidence:** `internal/adapters/telegram/poller.go`,
  `internal/config/config.go`, `cmd/bot/main.go`, commit `14ac168`.

## D-004 — PostgreSQL is the primary durable store

- **Status:** Accepted.
- **Context:** User identity, onboarding, update claims, resume metadata, and
  future job state require transactional multi-user persistence.
- **Decision:** Keep critical product truth in PostgreSQL and evolve schema
  only through Goose migrations.
- **Consequences:** External queues and object storage cannot be the only
  source of truth. Migrations are a separate release step. Tests must use a
  disposable database when destructive cleanup is involved.
- **Alternatives considered:** SQLite polling tables, in-memory state,
  filesystem metadata, queue-only state.
- **Evidence:** `migrations/00001_enable_vector.sql` through
  `00003_add_resumes.sql`, `internal/adapters/postgres`, `Makefile`.

## D-005 — Original resumes live in private MinIO objects

- **Status:** Accepted.
- **Context:** Binary resumes should not be stored in PostgreSQL or exposed by
  public URLs.
- **Decision:** Store PDF/DOCX originals through the provider-neutral
  `objectstorage.Storage` boundary in an S3-compatible private bucket. Use
  internal user/resume UUIDs in object keys.
- **Consequences:** PostgreSQL holds lifecycle and object coordinates.
  PostgreSQL and MinIO require compensation/reconciliation because they do not
  share a transaction. Production bucket policy, encryption, retention, and
  backup still need explicit operations work.
- **Alternatives considered:** PostgreSQL bytea, local filesystem, public or
  presigned object URLs as the normal access path.
- **Evidence:** `internal/objectstorage/storage.go`,
  `internal/adapters/minio/storage.go`, `internal/resumeupload/service.go`,
  migration `00003`, commit `1db64f7`.

## D-006 — Redis is not yet the accepted queue implementation

- **Status:** Proposed.
- **Context:** Compose and configuration include Redis, and
  `internal/app.JobQueue` anticipates a queue adapter. No client or caller
  exists.
- **Decision:** Do not describe Redis as an active product dependency or add it
  merely because it is provisioned. Select it only after durable job truth,
  enqueue consistency, retry, stale claim, and dead-letter behavior are
  designed.
- **Consequences:** The first sequential background slice may use PostgreSQL
  claiming to avoid a database-to-Redis dual-write gap. A later Redis adapter
  remains compatible with the port if evidence supports it.
- **Alternatives considered:** PostgreSQL `FOR UPDATE SKIP LOCKED`, Redis,
  managed queue, in-process channel.
- **Evidence:** `compose.yaml`, `internal/config/config.go`,
  `internal/app/jobqueue.go`; absence of a Redis dependency in `go.mod` and of
  a queue caller.

## D-007 — Telegram updates use a durable claim ledger

- **Status:** Accepted.
- **Context:** Telegram may redeliver updates and the poller offset is not
  durable.
- **Decision:** Claim every supported private update by global `update_id` in
  PostgreSQL before mutating product state, then persist `processed` or
  `failed`.
- **Consequences:** Mutations can be idempotent across redelivery. Claim and
  poller acknowledgement behavior must be fixed before multiple pollers or
  stronger loss-prevention claims; a fresh `processing` result currently lets
  the poller advance.
- **Alternatives considered:** in-memory deduplication, offset persistence
  alone, no ledger.
- **Evidence:** table `telegram_updates` in migration `00002`,
  `internal/telegramupdates`, `internal/adapters/postgres/telegram_updates.go`,
  `internal/onboarding/service.go`.

## D-008 — The update ledger is privacy-minimized

- **Status:** Accepted.
- **Context:** Raw Telegram payloads and message text can contain unnecessary
  personal data.
- **Decision:** Store only update/user/chat identifiers, a safe kind, claim
  timestamps, state, attempt count, and a safe error category. Do not persist
  raw payload or full message text without a newly documented need.
- **Consequences:** Debugging must rely on safe operational metadata. Product
  fields such as role and market are stored only in their intended tables.
  Existing numeric identifiers in logs remain privacy debt.
- **Alternatives considered:** full JSON event archive, full text audit log.
- **Evidence:** migration `00002`, `internal/telegramupdates/update.go`,
  `internal/adapters/postgres/telegram_updates.go`.

## D-009 — One active stored resume per user

- **Status:** Accepted.
- **Context:** Downstream processing needs an unambiguous current resume while
  preserving replacement history.
- **Decision:** Permit only one active `stored` resume per internal user.
  Re-uploading a per-user file/checksum may reactivate an existing object.
- **Consequences:** A partial unique index protects active selection. Older
  inactive objects remain stored today; retention and delete-all semantics are
  unresolved.
- **Alternatives considered:** overwrite one row/object, multiple active
  versions, global cross-user deduplication.
- **Evidence:** partial unique index in migration `00003`,
  `internal/resumes/resume.go`, `internal/resumeupload/service.go`, commit
  `1db64f7`.

## D-010 — Develop in small vertical slices

- **Status:** Accepted.
- **Context:** Building queues, provider frameworks, and LLM infrastructure
  before a user flow would hide risk and delay validation.
- **Decision:** Add the smallest end-to-end, user-observable capability with
  its schema, ports, adapter behavior, tests, and lifecycle.
- **Consequences:** Scaffolds are not counted as features. Infrastructure is
  introduced when a slice consumes it.
- **Alternatives considered:** complete platform foundation first, broad
  speculative abstractions, early microservices.
- **Evidence:** commits `14ac168` and `1db64f7` are onboarding and resume
  vertical slices; repository-level `AGENTS.md`.

## D-011 — LLM use stays provider-neutral

- **Status:** Accepted.
- **Context:** Runtime cost, availability, privacy, and model quality may
  require different hosted or local models.
- **Decision:** Keep structured generation behind a shared boundary and keep
  business logic independent of one provider. Validate structured results
  before persistence/use.
- **Consequences:** GPT, Claude, DeepSeek, local models, API access, and BYOK can
  be evaluated without rewriting matching use cases. No provider is currently
  supported merely because the interface exists.
- **Alternatives considered:** direct OpenAI/Anthropic types in business
  packages, global singleton client, unvalidated free-form responses.
- **Evidence:** `internal/llm/provider.go` is a contract only;
  product-owner handoff directive, 2026-07-24.

## D-012 — A CLI-based LLM worker is only a closed-MVP exception

- **Status:** Temporary.
- **Context:** Codex CLI or Claude Code CLI could accelerate a private,
  sequential experiment, but they have isolation, session, pricing, timeout,
  and operational-control limitations.
- **Decision:** A CLI worker is permitted only as a temporary, explicitly
  selected option for a closed MVP. It is not the current `cmd/worker`, not
  production infrastructure, and must not bypass permission or secret
  boundaries.
- **Consequences:** Any experiment needs bounded jobs, cancellation, validated
  output, audit-safe logs, and a replacement path to a supported API.
- **Alternatives considered:** provider API from the first experiment; treating
  CLI subscription access as permanent backend capacity.
- **Evidence:** Product-owner handoff directive, 2026-07-24; `cmd/worker/main.go`
  confirms no CLI or LLM execution is implemented.

## D-013 — Copy ApplyPilot architecture or source

- **Status:** Rejected.
- **Context:** A local ApplyPilot checkout was studied as a concept reference.
  Its local, browser-driven, single-user assumptions do not fit a server-side
  multi-user product, and its code has separate licensing obligations.
- **Decision:** Reject copying its source, package layout, or architecture
  wholesale. Never modify a sibling reference checkout.
- **Consequences:** GamarJoba must implement its own provider-neutral,
  user-scoped architecture. Conceptual lessons must be re-evaluated against
  GamarJoba requirements.
- **Alternatives considered:** fork/import ApplyPilot; copy selected source
  modules verbatim.
- **Evidence:** `docs/applypilot-reference-analysis.md`, initial commit
  `6214bd1`, repository-level `AGENTS.md`.

## D-014 — ApplyPilot is optional read-only reference material

- **Status:** Accepted.
- **Context:** The sibling checkout is outside this Git repository, may have a
  different local name, and is not present in a fresh clone.
- **Decision:** Use `docs/applypilot-reference-analysis.md` as the checked-in
  summary. A local reference checkout is read-only and is never a build/runtime
  dependency.
- **Consequences:** A new account can continue without the sibling directory.
  Git cannot prove that an external checkout stayed unchanged because no
  integrity manifest is checked in.
- **Alternatives considered:** submodule, vendored dependency, undocumented
  reliance on a local path.
- **Evidence:** `docs/applypilot-reference-analysis.md`; no ApplyPilot path in
  `go.mod`, imports, Compose, or Git tree.

## D-015 — Prefer permitted provider APIs over browser automation

- **Status:** Accepted.
- **Context:** Job sources differ in authentication, rate limits, terms, and
  application capabilities. Browser profiles, cookies, passwords, and CAPTCHA
  create security and policy risk.
- **Decision:** Use documented public APIs or user-authorized provider
  integrations where available. Keep each source behind a provider-neutral
  adapter. Browser automation is not the default architecture.
- **Consequences:** Some sources or application actions may remain unsupported.
  Current documentation/terms must be checked when selecting a provider.
- **Alternatives considered:** mandatory browser automation, stored browser
  profiles, password/CAPTCHA automation.
- **Evidence:** `internal/connectors/source.go`,
  `docs/applypilot-reference-analysis.md`; product-owner handoff directive,
  2026-07-24.

## D-016 — Deterministic collection and reduction precede LLM work

- **Status:** Accepted.
- **Context:** API pagination, schema normalization, provenance, exact/rule
  deduplication, and eligibility checks are cheaper and more reliable in normal
  code.
- **Decision:** Perform provider calls, pagination, normalization,
  deduplication, and deterministic filtering before semantic matching or text
  generation.
- **Consequences:** LLM volume and cost are bounded, and deterministic behavior
  remains testable. Semantic matching supplements rather than replaces
  ordinary parsing.
- **Alternatives considered:** send raw source pages directly to a model; use an
  LLM for IDs, dates, pagination, or exact duplicates.
- **Evidence:** `internal/connectors/source.go` separates raw source pages;
  product-owner handoff directive, 2026-07-24. The vacancy pipeline itself is
  not implemented.

## D-017 — Cover letters are the working HH personalization hypothesis

- **Status:** Proposed.
- **Context:** The product discussion suggests that HH platform behavior limits
  per-vacancy replacement/adaptation of the resume, making a cover letter the
  more practical personalized artifact.
- **Decision:** Treat cover-letter generation as the leading HH-specific
  personalization hypothesis, not as a confirmed platform fact or implemented
  capability.
- **Consequences:** Before implementation, verify current HH API
  documentation, terms, resume/application capabilities, and required human
  approval. Keep domain models provider-neutral.
- **Alternatives considered:** generate a separate resume for every HH vacancy;
  no personalized artifact.
- **Evidence:** Product-owner handoff directive, 2026-07-24. There is no HH
  adapter or current external verification in the repository.

## D-018 — Development tooling does not select the runtime model

- **Status:** Accepted.
- **Context:** A model used to write code is unrelated to the cost, quality,
  privacy, and SLA requirements of production vacancy processing.
- **Decision:** Choose runtime models through product evaluation and
  provider-neutral policy, independently from the model or account used to
  develop GamarJoba.
- **Consequences:** No Codex-, Claude-, GPT-, or DeepSeek-specific behavior may
  leak into domain use cases. Evaluation and cost evidence drive runtime
  selection.
- **Alternatives considered:** use the development assistant's model by
  default.
- **Evidence:** Product-owner handoff directive, 2026-07-24;
  provider-neutral `internal/llm/provider.go`.

## D-019 — Use consumer AI subscriptions as production backends

- **Status:** Rejected.
- **Context:** Consumer ChatGPT/Claude subscriptions do not provide the
  controllable API quotas, isolation, accounting, retry contracts, or service
  guarantees needed for a multi-user backend.
- **Decision:** Do not make production processing depend on a consumer
  subscription. Use supported APIs or controlled local infrastructure with
  explicit budgets and credentials.
- **Consequences:** Product pricing must include actual inference cost and
  limits. A temporary CLI experiment does not change this decision.
- **Alternatives considered:** unlimited production work through an interactive
  subscription.
- **Evidence:** Product-owner handoff directive, 2026-07-24; no current LLM
  adapter.

## D-020 — No atomicity or exactly-once claim across external systems

- **Status:** Accepted.
- **Context:** PostgreSQL, Telegram, MinIO, future queues, job providers, and
  LLM APIs do not share a transaction.
- **Decision:** Use short local transactions, idempotency keys, safe retry
  classification, and explicit reconciliation/compensation. Never claim
  exactly-once cross-system behavior.
- **Consequences:** Outbox/reconciler work is introduced when consequences
  justify it. User-visible state must distinguish pending, failed, and
  unavailable outcomes.
- **Alternatives considered:** long database transactions around network I/O;
  assuming an API retry cannot duplicate effects.
- **Evidence:** `internal/resumeupload/service.go`,
  `internal/adapters/telegram/poller.go`, `docs/PROJECT_STATE.md`.
