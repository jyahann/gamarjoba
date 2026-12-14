# GamarJoba agent instructions

This file is the primary instruction set for any AI coding agent working in this repository. It is self-contained; do not assume access to earlier chats.

## Source-of-truth order

When information conflicts, use this order:

1. Current product code, SQL migrations, and tests.
2. Git history and the current branch state.
3. `docs/PROJECT_STATE.md` and `docs/ARCHITECTURE.md`.
4. `docs/DECISIONS.md`.
5. `docs/PRODUCT_CONTEXT.md` and `docs/NEXT_STEPS.md`.

Do not describe a package comment, interface, roadmap item, or Compose service as a working capability unless it is wired into an entrypoint and supported by code/tests.

## Product purpose

GamarJoba is a Telegram-first AI service intended to hide the operational complexity of automated job search behind a bot. The target product lets a user upload a resume, provide a desired role, market, compensation, and other preferences, then:

- parse the resume into a candidate profile;
- build search plans;
- collect vacancies from permitted sources;
- normalize, deduplicate, and filter vacancies;
- evaluate candidate-vacancy fit;
- generate or adapt cover letters and other application materials;
- help submit applications only through integrations where that is permitted and technically supported;
- report search and application statistics.

Telegram is the primary user interface. Automation runs on the server and must support multiple users with explicit ownership boundaries.

## Current reality

Implemented and wired today:

- Go modular monolith with `cmd/api`, `cmd/bot`, and `cmd/worker`;
- PostgreSQL connection, migrations, repositories, and API readiness;
- Telegram Bot API long polling;
- durable Telegram update ledger;
- Telegram identity upsert;
- onboarding for desired role and target market;
- `/start`, `/help`, `/profile`, `/restart`;
- PDF/DOCX resume upload to MinIO without application-created public or
  presigned URLs; a private bucket policy is an operational requirement;
- `/resume` and `/delete_resume`;
- bounded download, basic content validation, SHA-256, per-user deduplication, and one active stored resume.

Not implemented:

- resume text extraction, OCR, malware scanning, or canonical candidate profile;
- salary and extended search-preference onboarding;
- Redis queue adapter or a working job consumer;
- vacancy providers, normalization, cross-source deduplication, or search runs;
- embedding/vector data, semantic matching, or ranking;
- any LLM adapter or production LLM invocation;
- cover letters, application submission, statistics, payments, or web administration.

`internal/app/jobqueue.go`, `internal/connectors/source.go`, and `internal/llm/provider.go` are contracts only. Several other `internal/*/doc.go` packages are responsibility placeholders only. `cmd/worker` currently waits for cancellation and performs no jobs.

Read `docs/HANDOFF.md` and `docs/PROJECT_STATE.md` before changing code.

## Current technical stack

Actually used:

- Go 1.24;
- PostgreSQL 17 through `pgx/v5`;
- Goose SQL migrations;
- Telegram Bot API through a small standard-library HTTP adapter;
- sequential long polling;
- S3-compatible object storage through MinIO Go SDK;
- Docker Compose for local PostgreSQL, Redis, and MinIO;
- JSON structured logging with `log/slog`.

Present but not product-integrated:

- Redis is in Compose and config, but no adapter consumes it;
- pgvector is enabled by migration, but there are no vector columns or queries;
- provider-neutral vacancy, queue, and LLM interfaces exist without implementations.

## Architecture rules

- Keep the system a modular monolith until measured operational needs justify a split.
- Separate domain/application concerns from infrastructure adapters.
- Domain and application packages must not expose Telegram API, MinIO SDK, pgx, raw HTTP, or concrete LLM provider types.
- Normalize transport input into DTOs from `internal/notifications`.
- Define concrete, use-case-oriented repository interfaces; do not create a generic CRUD framework.
- Every user-owned record must have explicit internal UUID ownership. Telegram IDs are external identifiers, not tenant keys.
- Keep critical product state durable in PostgreSQL. Queue delivery must never become the only source of truth.
- Treat Telegram delivery as at-least-once and make state mutations idempotent.
- Keep PostgreSQL transactions short and never hold them across Telegram, storage, vacancy-provider, or LLM network calls.
- Support context cancellation, graceful SIGINT/SIGTERM shutdown, bounded retries, and capped exponential backoff.
- Load configuration from environment variables. Validate requirements per process.
- Change schemas only through forward/down Goose migrations; do not auto-mutate production schemas at runtime.
- Build one user-visible vertical slice at a time. Avoid speculative frameworks.
- Add unit tests for critical business logic and integration tests for real adapters.
- Minimize stored user data. Never persist raw Telegram payloads or full message text without a documented need.
- Do not log message text, resume contents, filenames, Telegram file IDs, checksums, storage keys, tokens, credentials, DSNs, prompts containing user data, or raw provider responses.
- Existing logs do include selected identifiers such as update ID, Telegram user ID, internal user ID, and resume ID. Treat reduction of those identifiers as privacy hardening, not as an already-satisfied guarantee.
- Never claim exactly-once behavior across PostgreSQL, Telegram, MinIO, queues, or providers.

## Resume-specific rules

- Original binaries belong to the uploading user and stay private.
- Do not use user filenames, Telegram user IDs, or external identifiers in object keys.
- Enforce size limits using declared metadata, bounded streaming, and actual byte counts.
- Treat PDF/DOCX checks as basic container/signature validation, not parsing or malware detection.
- Keep storage lifecycle state separate from future parsing/ingestion state.
- Replacement keeps older resumes stored and inactive today; any retention or “delete all versions” behavior requires an explicit product decision and migration.
- `/delete_resume` currently removes only the active object and retains database audit metadata. Do not document it as full account-data erasure.

## Vacancy rules

- Use ordinary deterministic code for provider calls, pagination, normalization, provenance, deduplication, and rules-based filtering.
- Do not use an LLM where a documented API, parser, comparison, hash, or deterministic rule is sufficient.
- Use LLMs for semantic analysis, explainable scoring, and text generation only after deterministic reduction.
- Hide each job source behind a source-specific adapter implementing a provider-neutral boundary.
- Do not couple domain vacancy types to HH, LinkedIn, or any other provider.
- Capture rate limits, pagination state, source provenance, and provider capability differences.
- Prefer documented public APIs and user OAuth/token references. Browser automation is not the default architecture.
- Check current terms, API capabilities, and legal constraints before implementing any provider.
- For HH, the working product hypothesis is that cover letters are the primary per-vacancy personalized artifact. This is not yet verified against current HH rules and must be revalidated before implementation.

## LLM rules

- Keep provider selection behind a shared abstraction; business logic must not depend on one vendor.
- The target direction may include GPT, Claude, DeepSeek, local models, hosted APIs, and BYOK without rewriting business use cases.
- The model used to develop this repository must not determine the model used by the product at runtime.
- Codex CLI or Claude Code CLI may be evaluated only as a temporary sequential worker for a closed MVP. No such worker is implemented today.
- Never treat a consumer ChatGPT or Claude subscription as production infrastructure.
- A production LLM pipeline needs explicit cost controls, budgets, timeouts, bounded retries, model/prompt versioning, structured output, schema validation, and observability.
- Validate every LLM result before persistence or use. Preserve provenance without storing unnecessary sensitive prompts or raw responses.

## ApplyPilot reference

A sibling ApplyPilot copy may exist in the workspace under a locally named reference directory. It is read-only.

- Never modify it.
- Never copy its source code verbatim or in large fragments.
- Do not import it or make it a runtime dependency.
- Use `docs/applypilot-reference-analysis.md` for already-extracted concepts.
- Reuse only concepts that fit a server-side, multi-user system.
- Browser sessions, local Chrome profiles, SQLite polling, single-user filesystem state, and permissive agent execution are explicitly not the GamarJoba architecture.
- Because the reference is outside this Git repository and has no checked-in integrity manifest, Git cannot prove that it stayed unchanged.

## Agent workflow

1. Read this file.
2. Read the documents in this order:
   `docs/HANDOFF.md`, `docs/PROJECT_STATE.md`, `docs/ARCHITECTURE.md`,
   `docs/DECISIONS.md`, `docs/PRODUCT_CONTEXT.md`, `docs/NEXT_STEPS.md`.
3. Run `git status --short --branch` and inspect recent commits.
4. Inspect the related code, migration, and tests before proposing a change.
5. State which facts are implemented, proposed, or unresolved.
6. Define the smallest user-visible vertical slice.
7. Make minimal changes and preserve unrelated user work.
8. Add or update tests.
9. Run proportionate checks, including `git diff --check`.
10. Review the diff for secrets, personal data, generated binaries, and unrelated files.
11. Commit or push only when the user explicitly asks.

Prefer the simplest in-scope path. If a credential or token is genuinely required for a requested real integration test, ask for it directly instead of inventing a different architecture. Never print or log the supplied value.

## Project commands

Run these from the repository root:

```bash
make fmt
make lint
make test
make build
make infra-up
make infra-down
make migrate-up DATABASE_URL='...'
make migrate-down DATABASE_URL='...'
make test-integration DATABASE_URL='...'
make run-api
make run-bot
make run-worker
```

Important details:

- `make test` is the default external-service-free unit suite.
- `make test-integration` requires PostgreSQL and MinIO environment variables and runs migrations first.
- The PostgreSQL integration test truncates product tables. Use only a disposable local/test database.
- Integration tests can skip when their environment is absent; verify the output rather than treating a zero exit alone as proof.
- `make infra-down` preserves named volumes because it does not use `-v`.
- Compose starts infrastructure only, not `api`, `bot`, `worker`, or migrations.
- The Dockerfile defaults to `/app/api`; bot/worker need an entrypoint override.
- There is no standard coverage, race, CI, production deploy, or migration-status command beyond the listed targets.

## Git and secret safety

- Canonical remote: `https://github.com/takshibayev-r/gamarjoba.git`.
- Canonical module: `github.com/takshibayev-r/gamarjoba`.
- Never force-push unless the user explicitly requests and understands it.
- Never add `.env`, resume samples, generated binaries, tokens, DSNs, production credentials, or local absolute paths to documentation.
- `.env.example` may contain local development defaults only.
- Do not modify migrations that have already shipped; add a new migration.
- Do not commit automatically during documentation or review tasks.
