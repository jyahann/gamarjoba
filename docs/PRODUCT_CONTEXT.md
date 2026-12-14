# GamarJoba product context

This document preserves product intent that cannot be reconstructed from Go
code alone. Every section distinguishes repository-confirmed behavior from
discussion-only assumptions.

## Problem

**Product-owner context; not a measured research result.**

Existing AI job-search projects are difficult for ordinary job seekers to use.
A user may need to find a GitHub repository, deploy an environment, configure a
browser or parsers, connect model providers, understand prompts, and supervise
every vacancy manually.

GamarJoba should hide that operational complexity behind a Telegram bot. The
user should express goals and consent, while the server performs bounded,
observable work through permitted integrations.

The repository currently proves only the first part of this direction:
Telegram onboarding and secure resume storage. It does not yet prove demand,
retention, matching quality, or willingness to pay.

## Target users

**Discussion assumptions; unvalidated.**

The initial audience is expected to include:

- job seekers in CIS markets;
- technical and nontechnical users who want assisted or automated search;
- users who cannot or do not want to deploy AI agents themselves;
- users who prefer Telegram over a dedicated web product.

Possible expansion to English-language markets is a hypothesis, not an MVP
commitment. The launch geography and first vacancy source remain open.

## Core value proposition

The target user journey is:

1. Open the Telegram bot.
2. Upload a resume.
3. Provide desired role, market, salary, and other search constraints.
4. Receive relevant vacancies and personalized application material.
5. Review or approve consequential actions.
6. See search and application status and statistics.

The intended value is not merely “an LLM in Telegram.” It is a reliable
pipeline that removes setup work, performs deterministic collection and
filtering cheaply, applies semantic models only where useful, preserves user
control, and reports what happened.

### Current product reality

**Confirmed by repository code at commit
`1db64f7049bce83f09c0b718e97a1ea0d256978b`.**

- Telegram long polling is the only user interface.
- `/start`, `/help`, `/profile`, and `/restart` implement onboarding.
- Onboarding stores desired role and target market only.
- A completed user can upload one active PDF/DOCX resume to MinIO without an
  application-created public/presigned URL, inspect its safe metadata with
  `/resume`, and delete the active object with `/delete_resume`. A local
  integration test verifies a fresh test bucket/object is not anonymously
  readable; production policy is an operator responsibility.
- The system does not extract resume text or find, score, deliver, or apply to
  vacancies.

See `docs/PROJECT_STATE.md` for exact packages, tables, tests, and limitations.

## Target closed MVP

**Product direction; mostly planned.**

A closed MVP should connect these user-visible stages:

1. resume ingestion and deterministic text extraction;
2. a normalized candidate profile with user correction;
3. expanded search preferences;
4. a durable search run/plan;
5. one approved vacancy source;
6. vacancy normalization, provenance, deduplication, and deterministic filters;
7. structured semantic matching and ranking;
8. Telegram delivery with explanations;
9. cover-letter generation for selected vacancies;
10. explicit user approval before any supported application action;
11. minimal run/application statistics.

Only onboarding and original-resume storage are implemented today.

## MVP boundaries

The first MVP does not need to:

- support every job board or geography;
- send applications automatically on every site;
- bypass provider authentication, CAPTCHA, rate limits, or platform policies;
- perfectly rewrite a resume for every platform;
- include a complex web dashboard or administration product;
- scale immediately to thousands of simultaneous users;
- introduce microservices, an event bus, or a workflow engine;
- use an expensive LLM for collection, parsing, exact deduplication, or every
  vacancy;
- support OCR in the first deterministic extraction slice;
- provide fully autonomous irreversible actions without user review.

These boundaries are prioritization guidance, not permission to ignore
security, privacy, deletion, or provider terms.

## Business assumptions

The commercial options and model-tier choices below are **unvalidated
hypotheses from the product-owner handoff, 2026-07-24**. None is implemented in
billing code or backed by checked-in customer research. Deterministic
processing before LLM calls and the prohibition on consumer subscriptions as a
production backend are accepted architecture guardrails, not business
hypotheses.

### Pricing shapes

- charge for one search run;
- recurring subscription;
- tiers based on the number of collected or analyzed vacancies;
- included model budget plus paid overage;
- BYOK for users who supply supported provider credentials;
- user-selectable model or quality/cost mode.

No pricing model has been accepted. “Number of vacancies” also needs a precise
billable definition: fetched, normalized, deduplicated, LLM-analyzed, delivered,
or applied.

### Model cost strategy

Accepted guardrails:

- use deterministic code before any model call;
- cache only when ownership, freshness, privacy, and invalidation are defined;
- measure actual provider usage and keep explicit budgets.

Unvalidated operating hypotheses:

- use cheaper models for high-volume coarse semantic reduction where quality is
  adequate;
- reserve more capable/expensive models for finalists and generation;
- calculate and optimize cost per user, search run, source page, analyzed
  vacancy, and generated artifact.

The product must measure actual token/provider cost before pricing. Consumer
ChatGPT or Claude subscriptions are not a cost model or production backend.

### BYOK and model choice

BYOK and model choice could reduce platform cost or give advanced users more
control, but create credential-vault, support, privacy, compatibility, and
quota-explanation work. They are not MVP requirements unless explicitly
prioritized.

## Constraints

### Job-source capabilities

**Confirmed architectural constraint; provider facts unresolved.**

Every source can differ in authentication, pagination, data fields, rate
limits, update frequency, application support, and permitted automation. The
first provider must be selected only after checking its current official
documentation and terms. There is no source adapter in the repository today.

### HH-specific hypothesis

**Proposed and externally unverified.**

The working hypothesis is that HH limits per-vacancy resume adaptation, so the
cover letter is the primary personalized artifact. Do not encode this as a
domain invariant. Verify current HH API capabilities, terms, resume behavior,
and application flow before implementation.

### Legal and policy risk

The product may process personal data, use third-party accounts/tokens, collect
vacancies, and potentially perform consequential external actions. Before a
provider or automatic application feature ships, define:

- allowed API use and automation under current terms;
- user consent and revocation;
- credential scopes and encrypted storage;
- data retention and deletion;
- rate-limit compliance;
- audit trail without unnecessary personal data;
- jurisdiction-specific privacy and employment-platform obligations.

This document is not legal advice; the questions require product/legal review.

### Human approval

**Proposed product boundary.**

Early versions should require human review before application submission or
another external action that represents the user. The exact approval granularity
is open: per vacancy, per batch, or rule-based delegation with exceptions.

### LLM operations

**Accepted product-owner constraints; no LLM runtime is implemented.**

A production pipeline requires supported APIs or controlled local models,
explicit budgets, timeouts, bounded retries, structured output validation,
usage accounting, and observability. It cannot depend on an interactive
consumer subscription or on the model used to develop the code.

## Open product questions

| Question | Current status | Decision owner / trigger |
|---|---|---|
| Which market launches first? | Unresolved | Product owner before choosing provider and localization scope. |
| Which job source is in the first MVP? | Unresolved | Product + engineering after current API/terms/capability review. |
| Is application submission in the closed MVP? | Unresolved | Product owner after source capability and risk review. |
| Is approval required per vacancy or per batch? | Proposed: human review early | Product owner before application schema/API. |
| What is the boundary between recommendation and automatic action? | Unresolved | Product/legal before any external write action. |
| What search preferences beyond role/market are essential? | Unresolved | User discovery before extending onboarding migration. |
| What correction flow is required for parsed candidate facts? | Unresolved | Product design before candidate-profile slice. |
| Where should extracted resume text live and for how long? | Unresolved | Engineering + privacy before ingestion migration. |
| PostgreSQL claim or Redis dispatch for the first worker? | Proposed: PostgreSQL claim for simplicity | Engineering design before ingestion implementation. |
| Which statistics are minimally valuable? | Unresolved | Product owner before analytics/application schema. |
| Per-run, subscription, or hybrid pricing? | Unvalidated | Product after cost and user-value experiments. |
| Are BYOK and model choice MVP features? | Unvalidated | Product after support/security cost analysis. |
| Which model handles each semantic/generation stage? | Unresolved | Engineering/product after task-specific evaluations and cost measurement. |
| What retention and account-deletion guarantees are promised? | Unresolved | Product/privacy before derived data is stored. |

Agents must not silently answer these questions by baking one option into domain
or migration design.

## Proposed success metrics

These are **candidate metrics**, not current measurements or accepted targets:

- onboarding completion rate;
- valid resume upload and extraction success rate by format;
- time from completed profile to first vacancy set;
- normalized/deduplicated vacancies per run and reduction ratio;
- fraction delivered, shortlisted, dismissed, and approved;
- user-rated relevance or precision among top-ranked vacancies;
- cover-letter acceptance/edit rate;
- provider/API/LLM cost per user, run, analyzed vacancy, and final artifact;
- external application success/failure rate when submission exists;
- retry, stale-job, reconciliation, and deletion completion rates;
- seven-day or run-to-run return rate.

Metrics must avoid storing message text, resume content, prompts, or provider
payloads merely for analytics. Define event purpose, retention, ownership, and
cardinality before instrumentation.
