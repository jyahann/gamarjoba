# GamarJoba roadmap to a closed MVP

This roadmap starts from commit
`1db64f7049bce83f09c0b718e97a1ea0d256978b`. Each stage is intended to be a
reviewable vertical slice. Proposed package and table names are planning aids,
not accepted APIs.

## Priority rationale

The repository can safely store a resume but cannot use its contents. Resume
text extraction is therefore the nearest new product capability. Before adding
it, one small correctness slice should close the known Telegram
claim/acknowledgement gap so a restart cannot silently strand a resume upload.
Onboarding uses one claim/mutation transaction in its normal path, but shares
the incorrect success outcome if a fresh claim already exists.

Redis, pgvector, and LLM providers must not be introduced merely because
configuration or interface scaffolds exist. Each becomes active only when a
slice needs it and its failure semantics are defined.

## Stage 0 — Recoverable Telegram update handling

- **Goal:** Ensure that a fresh `processing` claim, or a failure to persist a
  final ledger state, cannot cause the poller to acknowledge unfinished work.
- **User value:** Resume actions are not silently lost during a quick restart,
  and all claimed flows use consistent durable-terminal semantics when the
  database reports a pre-existing claim or persistence failure.
- **Scope:** Define a handler outcome that distinguishes processed duplicates
  from still-processing work; keep the offset unchanged/retry when work is not
  durably terminal; propagate `MarkFailed` and relevant `MarkProcessed` errors;
  document single-poller semantics.
- **Out of scope:** Multiple bot replicas, webhooks, transactional outbox,
  PostgreSQL–MinIO reconciler, or new product commands.
- **Likely packages:** `internal/telegramupdates`,
  `internal/adapters/postgres`, `internal/onboarding`,
  `internal/resumeupload`, `internal/adapters/telegram`, and their tests.
- **Schema changes:** Prefer none. Add a migration only if code inspection proves
  existing state cannot express the required outcome.
- **Interfaces:** Refine claim/handler outcome semantics without exposing
  Telegram or pgx types to application/domain packages.
- **Risks:** Retry storm, duplicate response, stale-claim timing tests, or
  acknowledging a terminal validation failure incorrectly.
- **Tests:** Poller test for no offset advance on fresh processing; onboarding
  and resume tests for persistence failures; stale reclaim; processed duplicate;
  cancellation/backoff; PostgreSQL integration on disposable infrastructure.
- **Definition of done:** Every nil handler result means the update is
  `processed` (or another explicitly terminal state) or was intentionally
  ignored before claim. A retryable `failed` record and a fresh `processing`
  record return a non-acknowledging outcome/error. An expected non-retryable
  validation rejection is recorded as terminal—prefer existing `processed`
  plus the resume failure record unless a migration is justified. No swallowed
  ledger error can advance offset; unit and adapter integration tests pass.
- **Dependencies:** None. This is the immediate task.

## Stage 1 — Durable deterministic resume text extraction

- **Goal:** Turn an active stored PDF/DOCX into bounded, versioned text through a
  real sequential worker.
- **User value:** The uploaded resume becomes usable by later profile and
  matching stages, and `/resume` can report ingestion progress.
- **Scope:** Create durable ingestion state (`queued`, `processing`,
  `succeeded`, `failed`); idempotency by `resume_id + parser_version`; bounded
  object read; deterministic PDF/DOCX extraction; empty/scanned-document
  outcome; stale claim and retry limits; sequential `cmd/worker`; status in
  `/resume`; deletion/retention for extracted content.
- **Out of scope:** OCR, embeddings, LLM calls, candidate normalization,
  vacancy work, Redis, parallel workers.
- **Likely packages:** proposed `internal/resumeingestion`,
  `internal/documents`, `internal/adapters/postgres`,
  `internal/adapters/minio`, `cmd/worker`, and a small status integration in
  `internal/resumeupload`.
- **Schema changes:** New `resume_ingestions` table owned through
  `resumes.user_id`, with parser version, state, attempts, claim/error
  metadata, bounded extracted text or a private derived-object reference, and
  timestamps. Recommended simplest MVP: bounded text in PostgreSQL with
  explicit scrubbing/cascade; record this privacy choice before migration.
- **Interfaces:** A parser boundary returning text, warnings, and parser
  provenance; a durable ingestion repository/claimer. Do not require
  `app.JobQueue` yet.
- **Risks:** Parser bombs, malformed ZIP/XML, scanned PDFs, memory growth,
  sensitive text in logs/errors, crash after claim, and derived data surviving
  `/delete_resume`.
- **Tests:** PDF/DOCX fixtures, empty/scanned PDF, malformed and oversized
  archives, byte/character limits, cancellation, parser-version idempotency,
  stale claim/retry, restart, deletion, and real PostgreSQL/MinIO integration.
- **Definition of done:** A stored resume is durably queued, retries and worker
  restarts converge idempotently on one durable terminal result per parser
  version, extracted text is bounded and private, `/resume` reports status,
  delete behavior covers derived text, and no content/filename appears in logs.
- **Dependencies:** Stage 0 and one recorded decision about extracted-text
  storage/retention.

## Stage 2 — Normalized candidate profile with correction

- **Goal:** Convert extracted resume facts into a durable, user-owned candidate
  profile that the user can inspect and correct.
- **User value:** Search and matching operate on explicit facts rather than raw
  document text.
- **Scope:** Deterministic fact extraction where possible; optional structured
  model extraction only behind validated output if separately approved;
  profile versions tied to resume/parser provenance; Telegram summary and
  correction/confirmation flow.
- **Out of scope:** Job search, scoring, embeddings, application documents, or
  automatic assumptions about missing facts.
- **Likely packages:** `internal/candidates`, `internal/documents`,
  `internal/onboarding` or a dedicated candidate Telegram router,
  `internal/adapters/postgres`.
- **Schema changes:** Candidate profile/version tables with `user_id`,
  source-resume/ingestion IDs, normalized fields, confidence/provenance,
  confirmation state, and timestamps.
- **Interfaces:** Candidate extractor/normalizer boundary only if more than one
  implementation is justified; correction commands remain transport-neutral.
- **Risks:** Hallucinated skills/experience, lossy normalization, accidental
  storage of unnecessary PII, stale profile after a resume replacement.
- **Tests:** Field normalization, provenance, user corrections, version
  activation, missing/ambiguous facts, resume replacement/deletion cascade,
  schema constraints and repository integration.
- **Definition of done:** A user can see and correct a bounded normalized
  profile, every fact has provenance or user ownership, one version is active,
  and no unvalidated model output becomes a product fact.
- **Dependencies:** Stage 1; an explicit decision on the minimum correction UX
  and, separately, whether an LLM is used here.

## Stage 3 — Extended search preferences onboarding

- **Goal:** Collect the minimum additional constraints needed by the first
  source and deterministic filtering.
- **User value:** Results reflect compensation, work format, seniority, and
  other launch-market needs instead of role/market alone.
- **Scope:** Product-approved fields only; resumable state machine; validation,
  profile display/edit/reset, and migration of existing completed users.
- **Out of scope:** Provider queries, matching, generic dynamic-form framework,
  or speculative fields for every market.
- **Likely packages:** `internal/searchplans`, `internal/onboarding`,
  `internal/adapters/postgres`.
- **Schema changes:** Add accepted preference columns or a normalized table with
  checks and explicit null/unknown semantics; preserve existing profiles.
- **Interfaces:** Existing search-profile repository extended by concrete use
  cases; no provider types in stored preferences.
- **Risks:** Overlong onboarding, locale/currency ambiguity, breaking completed
  users, confusing “required” versus “preference”.
- **Tests:** State transitions from old/new profiles, validation boundaries,
  restart/edit, Unicode/localization, migration up/down/up and repository
  integration.
- **Definition of done:** A current and existing user can complete the minimum
  approved preference flow, inspect/edit it, and reach an unambiguous
  search-ready state.
- **Dependencies:** Product decision on first market/source and required
  fields; Stage 2 can proceed in parallel only if flows do not conflict.

## Stage 4 — Durable search run and plan

- **Goal:** Represent one bounded search request as durable work with explicit
  inputs, status, budget, and cancellation.
- **User value:** The user can start a run and see what is pending, running,
  completed, failed, or canceled.
- **Scope:** Immutable snapshot of candidate/profile/preferences; run state;
  source/query plan; idempotent start; cancellation; Telegram status.
- **Out of scope:** Calling a provider, LLM matching, billing, or a general
  workflow engine.
- **Likely packages:** `internal/searchplans`, proposed `internal/searchruns`,
  `internal/adapters/postgres`, bot routing.
- **Schema changes:** `search_runs` and `search_run_queries` with `user_id`,
  version references, state, limits, claim/retry metadata, and timestamps.
- **Interfaces:** Search-plan builder and durable run repository/claimer.
- **Risks:** Mutable inputs changing mid-run, duplicate starts, unbounded
  queries, cancellation races.
- **Tests:** Snapshot immutability, idempotency, state checks, stale claims,
  cancellation, ownership, migration and repository integration.
- **Definition of done:** One command creates at most one bounded run for an
  idempotency key, captures exact inputs, exposes status, and survives restart.
- **Dependencies:** Stages 2 and 3.

## Stage 5 — First approved job-source adapter

- **Goal:** Fetch paginated raw vacancies from one currently documented and
  permitted source.
- **User value:** A search run obtains real vacancies for the launch market.
- **Scope:** Availability/auth, bounded pagination, rate-limit metadata,
  cursors/checkpoints, timeouts, safe retries, raw response size limits, and
  provenance. Extend the existing `internal/connectors.Source` only when the
  selected API requires it.
- **Out of scope:** Multiple providers, browser automation, normalization,
  matching, application submission, or storing plaintext credentials.
- **Likely packages:** source-specific `internal/adapters/<provider>`,
  `internal/connectors`, search-run worker/application package.
- **Schema changes:** Source connection/reference and per-run page/checkpoint
  metadata; raw payload retention only if justified and bounded.
- **Interfaces:** Existing `connectors.Source`; protected credential reference
  boundary if auth is required.
- **Risks:** Terms/policy changes, quota exhaustion, token leakage, pagination
  loops, stale vacancies, destructive or unauthorized API actions.
- **Tests:** Contract tests with controlled server fixtures, pagination,
  retry-after, cancellation, malformed/oversized responses, credential
  redaction, and an opt-in live smoke test.
- **Definition of done:** A disposable/approved account can complete a bounded
  read-only collection run with durable cursor/rate-limit evidence and no
  provider secrets or raw payloads in logs.
- **Dependencies:** Stage 4; product/legal selection of source and auth model.

## Stage 6 — Canonical vacancy normalization and provenance

- **Goal:** Convert source-specific records into a provider-neutral vacancy
  model without losing source evidence.
- **User value:** Later filtering and matching behave consistently.
- **Scope:** Canonical identifiers, title/company/location/compensation/text,
  publication/expiry, source reference, fetch/version timestamps, validation,
  and deterministic normalization warnings.
- **Out of scope:** Cross-source deduplication, semantic scoring, or generating
  missing facts.
- **Likely packages:** `internal/vacancies`, provider mapper, PostgreSQL adapter.
- **Schema changes:** Canonical vacancy, source record/version, and run-link
  tables with provenance and uniqueness constraints.
- **Interfaces:** Source-specific mapper into domain values; retain
  `connectors.RawVacancy` only at the adapter boundary.
- **Risks:** Provider schema drift, HTML/script content, timezone/currency
  ambiguity, excessive raw retention, source updates.
- **Tests:** Golden fixtures, field validation, sanitization, missing fields,
  versioning, provenance, migration/repository integration.
- **Definition of done:** Every collected record is either rejected with a safe
  reason or stored as a valid canonical vacancy with traceable source/version.
- **Dependencies:** Stage 5.

## Stage 7 — Deterministic vacancy deduplication

- **Goal:** Collapse exact and high-confidence rule-based duplicates before
  model calls.
- **User value:** The user does not see the same vacancy repeatedly and does not
  pay to analyze it multiple times.
- **Scope:** Source external-ID uniqueness; canonical URL normalization;
  explicit fingerprints from stable normalized fields; cluster/member
  provenance; conservative merge rules.
- **Out of scope:** Embedding similarity, LLM judgment, or irreversible deletion
  of source records.
- **Likely packages:** `internal/vacancies`, search-run application logic,
  PostgreSQL adapter.
- **Schema changes:** Unique source identity constraints, fingerprint/cluster
  tables, cluster membership and algorithm version.
- **Interfaces:** Deterministic deduplicator with versioned evidence.
- **Risks:** False merges, URL tracking noise, reposts, changing titles,
  concurrency races.
- **Tests:** Exact/cross-source fixtures, near-but-distinct vacancies,
  concurrent insertion, algorithm-version changes, provenance retention.
- **Definition of done:** Reprocessing is idempotent; duplicates form auditable
  clusters; ambiguous records remain separate; database uniqueness closes
  races.
- **Dependencies:** Stage 6.

## Stage 8 — Deterministic eligibility filtering

- **Goal:** Remove clearly ineligible vacancies using explicit user rules before
  semantic matching.
- **User value:** Faster, cheaper, more relevant candidate set with explainable
  exclusions.
- **Scope:** Accepted rules for location/work mode, salary, seniority,
  language, freshness, and required/excluded terms; unknown-data handling;
  versioned reasons.
- **Out of scope:** Semantic fit, personality/culture scoring, or inferring
  missing provider facts.
- **Likely packages:** `internal/matching` or a dedicated filtering package,
  `internal/searchruns`, `internal/adapters/postgres`.
- **Schema changes:** Per-run eligibility result/reason and rule version; avoid
  duplicating immutable vacancy data.
- **Interfaces:** Deterministic rule evaluator over canonical values and
  preference snapshot.
- **Risks:** Hard filters hiding good vacancies, salary/currency ambiguity,
  confusing unknown with false.
- **Tests:** Decision tables, boundary values, missing facts, rule versions,
  stable explanations, property/fuzz tests for pure evaluators.
- **Definition of done:** Every candidate vacancy has an included/excluded/
  unknown result with deterministic reasons and no LLM call.
- **Dependencies:** Stages 3, 4, 6, and preferably 7.

## Stage 9 — First production-style LLM runtime and adapter

- **Goal:** Execute one structured semantic task with controlled cost and
  validated output.
- **User value:** The system can reason about candidate-vacancy fit beyond exact
  rules.
- **Scope:** One selected provider/model and task; `internal/llm.Provider`
  adapter; timeout, bounded retry classification, budget, usage accounting,
  prompt/model/schema versions, JSON validation, safe logging, and evaluation
  fixtures.
- **Out of scope:** Multi-provider routing, BYOK, local models, cover letters,
  autonomous agents, or raw response archives by default.
- **Likely packages:** provider-specific adapter, `internal/llm`, configuration,
  a task-specific application package.
- **Schema changes:** Invocation metadata, task/model/prompt/schema versions,
  usage/cost, terminal status, and validated result reference; minimize prompt
  retention.
- **Interfaces:** Existing `llm.Provider`, plus policy/budget concerns outside
  domain models.
- **Risks:** Hallucination, prompt injection from vacancy/resume content,
  sensitive-data transfer, nondeterminism, quota/cost spikes, invalid JSON.
- **Tests:** Fake provider contract, invalid/partial output, timeout/retry,
  budget exhaustion, cancellation, redaction, versioned evaluation set, opt-in
  live smoke.
- **Definition of done:** One bounded structured request produces only
  schema-valid persisted output, records usage/version/cost, and fails safely
  without leaking user content.
- **Dependencies:** Product/provider/model decision and enough Stage 2/6 data;
  deterministic Stage 8 should reduce call volume first.

## Stage 10 — Matching, explanations, and ranking

- **Goal:** Score eligible vacancies against the confirmed candidate profile
  and rank them with useful evidence.
- **User value:** The user sees the best opportunities first and understands
  why.
- **Scope:** Versioned match inputs, structured score dimensions,
  missing/contradictory evidence, explanation, ranking policy, idempotency, and
  comparison to deterministic exclusions.
- **Out of scope:** Cover letters, application submission, personalized model
  training, or vector search unless evaluation proves it useful.
- **Likely packages:** `internal/matching`, `internal/candidates`,
  `internal/vacancies`, LLM task package, PostgreSQL adapter.
- **Schema changes:** Match result/version, score dimensions, evidence
  references, rank within run, model/prompt provenance.
- **Interfaces:** Proposed `JobMatcher` composed with `llm.Provider`; ranking
  remains an application policy.
- **Risks:** Uncalibrated scores, bias, fabricated evidence, rank instability,
  expensive recomputation.
- **Tests:** Schema/property tests, contradiction/missing-data fixtures,
  deterministic ranking tie-breaks, evaluation set, cost and retry paths.
- **Definition of done:** A completed run yields reproducible ordered results,
  validated explanations cite input evidence, and evaluation/cost metrics are
  reported.
- **Dependencies:** Stages 2, 8, and 9.

## Stage 11 — Telegram vacancy delivery and feedback

- **Goal:** Deliver ranked vacancies in bounded Telegram batches and capture
  user feedback durably.
- **User value:** Results arrive in the existing UI, with simple shortlist,
  dismiss, and next-page actions.
- **Scope:** Safe message formatting, pagination, durable delivery state,
  callback/command idempotency, ownership, shortlist/dismiss reasons, and
  resume-after-restart behavior.
- **Out of scope:** Application submission, rich web UI, or unlimited message
  fan-out.
- **Likely packages:** `internal/notifications`, bot router, proposed delivery
  application package, PostgreSQL adapter, Telegram adapter.
- **Schema changes:** Delivery batches/items, user decisions, Telegram message
  references only when necessary, state/timestamps.
- **Interfaces:** Transport-neutral delivery actions; an outbox may be justified
  here if lost/duplicate delivery has material impact.
- **Risks:** Telegram rate limits, duplicate messages, stale callbacks, content
  length, malicious provider URLs.
- **Tests:** Pagination, formatting/escaping, duplicate callbacks, retry after
  send ambiguity, ownership, rate-limit simulation, restart recovery.
- **Definition of done:** A user receives a bounded ranked set; repeated
  shortlist/dismiss actions converge idempotently on one durable domain state;
  the batch can resume after process restart.
- **Dependencies:** Stage 10; explicit decision on outbox requirements.

## Stage 12 — Cover-letter drafts

- **Goal:** Generate a validated, editable cover-letter draft for a selected
  vacancy.
- **User value:** The user receives a personalized artifact without writing it
  from scratch.
- **Scope:** Explicit user request/selection, bounded source facts, structured
  draft result, evidence checks, style/language choice, model/prompt version,
  regeneration limits, and Telegram review.
- **Out of scope:** Automatic application, fabricated experience, provider-
  specific submission, or per-vacancy resume rewriting.
- **Likely packages:** `internal/documents`, `internal/applications`,
  LLM task package, bot delivery, PostgreSQL adapter.
- **Schema changes:** User-owned document draft/version, vacancy/candidate
  provenance, status, model/prompt metadata, and retention.
- **Interfaces:** Document generator over `llm.Provider`; no provider-specific
  application types.
- **Risks:** Fabricated claims, prompt injection, PII leakage, excessive cost,
  stale candidate/vacancy facts.
- **Tests:** Unsupported claims, evidence validation, language/style,
  schema-invalid output, budget/retry, versioning, delete/retention behavior.
- **Definition of done:** A selected vacancy yields a bounded editable draft
  grounded only in confirmed facts, with provenance and no external submission.
- **Dependencies:** Stages 2, 10, and 11.

## Stage 13 — Approval and application tracking

- **Goal:** Represent user approval and, only where permitted, one idempotent
  application action.
- **User value:** The user controls consequential actions and sees their state.
- **Scope:** Approve/reject flow; immutable artifact snapshot; capability check;
  one provider's permitted draft/submit/status operation; idempotency key;
  audit-safe state machine.
- **Out of scope:** Universal auto-apply, credential scraping, CAPTCHA bypass,
  unsupported browser automation, or silent retries of ambiguous submissions.
- **Likely packages:** `internal/applications`, source application adapter,
  bot approval router, PostgreSQL adapter.
- **Schema changes:** Application intent, approval, attempt, external reference,
  status, safe failure category, and timestamps.
- **Interfaces:** Proposed `ApplicationProvider` with explicit capability and
  approval requirements.
- **Risks:** Duplicate submissions, revoked consent, policy violation, stale
  vacancy, secret leakage, ambiguous network result.
- **Tests:** Ownership/consent, idempotent retry, capability denial, ambiguous
  response, token revocation, state transitions, opt-in provider sandbox.
- **Definition of done:** No application occurs without recorded consent; an
  approved action is idempotent and auditable; unsupported providers remain
  review-only.
- **Dependencies:** Stages 5, 11, and 12 plus product/legal approval.

## Stage 14 — User-facing statistics

- **Goal:** Summarize search and application outcomes without creating a
  surveillance data lake.
- **User value:** The user understands pipeline progress and results.
- **Scope:** Select a product-approved minimal subset from candidate counters
  and timestamps per run: collected, normalized, deduplicated, filtered,
  matched, delivered, shortlisted, dismissed, drafted, approved, submitted,
  failed.
- **Out of scope:** Complex admin BI, raw prompt/message archives, employer
  analytics, or predictive employment claims.
- **Likely packages:** `internal/analytics`, bot status/reporting, PostgreSQL
  query adapter.
- **Schema changes:** Prefer projections from durable product records; add
  aggregate tables only after query/load evidence.
- **Interfaces:** Read-model/report query, not a cross-domain generic event bus.
- **Risks:** Metric definition drift, double counting, PII/cardinality,
  expensive queries.
- **Tests:** Counter invariants, deduplication, state corrections, ownership,
  timezone boundaries, query integration.
- **Definition of done:** A user can request a concise reproducible report whose
  numbers reconcile with durable run/application state.
- **Dependencies:** Stages 11 and optionally 13.

## Stage 15 — Payment and quota boundaries

- **Goal:** Enforce one chosen commercial experiment without coupling business
  logic to a payment vendor.
- **User value:** Clear limits and predictable behavior before expensive work.
- **Scope:** Product-approved entitlement, quota reservation/settlement,
  idempotency, cost ledger, user-visible remaining budget, and one payment
  adapter only if charging is part of the closed MVP.
- **Out of scope:** Multiple payment providers, complex subscriptions/tax
  platform, unvalidated BYOK marketplace, or charging by an undefined vacancy
  count.
- **Likely packages:** proposed billing/entitlements package, search/LLM budget
  policy, adapter, PostgreSQL repository.
- **Schema changes:** Entitlement, immutable usage/cost entry, reservation and
  provider-event idempotency.
- **Interfaces:** Payment adapter and internal entitlement service; LLM/source
  use cases depend on budget decisions, not provider SDKs.
- **Risks:** Double charge, partial run, refunds, currency/tax, cost-estimate
  error, webhook forgery.
- **Tests:** Idempotent events, reservation rollback/settlement, insufficient
  quota, concurrent runs, reconciliation, provider sandbox if used.
- **Definition of done:** One accepted pricing experiment has reconciled,
  idempotent enforcement and no expensive task starts without budget.
- **Dependencies:** Measured Stage 9–14 cost/value and an explicit product
  pricing decision.

## Stage 16 — Production hardening and deployment

- **Goal:** Make the accepted closed-MVP flows operable and recoverable on the
  selected production topology.
- **User value:** Predictable availability, privacy, deletion, and recovery.
- **Scope:** Reproducible VPS/container deployment; explicit entrypoints and
  migration job; secret management; private bucket policy; TLS where needed;
  backups/restore test; logs/metrics/traces/alerts; reconciliation; retention;
  account/delete-all flow; resource/concurrency limits; CI; security review.
- **Out of scope:** Premature Kubernetes, global multi-region deployment, or
  arbitrary horizontal bot replicas.
- **Likely packages/files:** deployment documentation/manifests, process
  entrypoints, observability and reconciliation packages, CI configuration.
- **Schema changes:** Retention/deletion/reconciliation metadata only where
  required; never rewrite shipped migrations.
- **Interfaces:** Operational health and reconciliation boundaries; avoid
  leaking telemetry SDK types into domain code.
- **Risks:** Secret exposure, data loss, unsafe migration, public objects,
  destructive integration tests, alert gaps, restore failure.
- **Tests:** CI unit/vet/build; migration up/down/up on disposable DB;
  PostgreSQL/MinIO integration; live Telegram smoke; backup restore; graceful
  shutdown; deletion/reconciliation; load/rate-limit tests.
- **Definition of done:** A documented release can deploy each required process
  with no secret in Git, migrate safely, restore data, detect failures, delete
  user data according to policy, and roll back application code.
- **Dependencies:** Only capabilities accepted for the closed MVP; exact
  production requirements must be decided before manifests are built.

## Immediate next task

Take **Stage 0 — Recoverable Telegram update handling** as one bounded task.

Start by reproducing these two cases in tests:

1. the repository returns `AlreadyProcessing` for a fresh claim and the poller
   must not advance its offset;
2. `MarkFailed` or a final `MarkProcessed` call fails and the handler must not
   return a success that acknowledges unfinished state.

Then introduce the smallest transport-neutral outcome/error change needed to
make those tests pass across onboarding and resume routing. Do not add Redis,
webhooks, concurrency, a generic workflow engine, or resume parsing in the same
change. Run unit tests, PostgreSQL integration only against disposable local
infrastructure, `go vet`, builds, and `git diff --check`.

After Stage 0 is complete, Stage 1 — deterministic resume text extraction — is
the immediate product feature.
