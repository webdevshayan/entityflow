# EntityFlow — Architecture

## 1. Goals & constraints

- One deployment, one domain: a single Vercel project serves the frontend and the Go API (routes split by `vercel.json`).
- **Zero LLM credentials at rest.** All AI features are BYOK — the user's key lives in the browser for the session and is forwarded per request.
- **TDD as a process invariant**: tests are committed before implementation for every feature (enforced by issue-level contracts in the backlog).
- Small team, fast feedback: monorepo, one CI pipeline, preview deployments per PR.

## 2. System context

```
                    ┌───────────────────────────────┐
                    │           Browser             │
                    │  Next.js app (apps/web)       │
                    │  BYOK key in sessionStorage   │─── X-LLM-API-Key header
                    └──────────────┬────────────────┘
                                   │ HTTPS
                    ┌──────────────▼────────────────┐
                    │           Vercel              │
                    │  vercel.json rewrites:        │
                    │   /api/*  → Go functions      │
                    │   /*      → Next.js app       │
                    └───────┬───────────────┬───────┘
                            │               │ transient call
                ┌───────────▼──────┐   ┌────▼──────────────┐
                │ Go API (apps/api)│   │ LLM provider      │
                │ auth · leads ·   │   │ (user's own key)  │
                │ resolve · chat   │   └───────────────────┘
                └───────────┬──────┘
                            │ pooled connections
                   ┌────────▼─────────┐
                   │ Turso libSQL     │
                   │ DATABASE_URL +   │
                   │ DATABASE_AUTH_   │
                   │ TOKEN            │
                   └──────────────────┘
```

## 3. Containers & responsibilities

| Container | Stack | Responsibility |
| --- | --- | --- |
| `apps/web` | Next.js 14, TypeScript, Tailwind; Vitest + RTL + Playwright | Login, leads dashboard, CSV upload UI, entity resolution view, chat, BYOK settings modal |
| `apps/api` | Go 1.26 (net/http), libsql | Auth (JWT), leads CRUD, CSV ingest, entity resolution orchestration, chat proxy |
| Turso libSQL | managed (Turso) | `DATABASE_URL` + `DATABASE_AUTH_TOKEN`; tenants, leads, batches, suggestions, merges |
| LLM provider | user-chosen (OpenAI, Anthropic, …) | Called server-side, transiently, with the user's own key |

## 4. Request routing

`vercel.json` evaluates rewrites in order:

1. `/api/:path*` → Go serverless functions (backend owns the `/api` namespace).
2. `/:path*` → Next.js app (frontend catch-all).

The Go handlers live in `apps/api` and are exposed to Vercel's function builder; issue #1 owns making this concrete and green. Static assets and Next.js routes never collide with `/api`.

## 5. Data model

```sql
users(id, email UNIQUE, password_hash, created_at)
leads(id, tenant_id → users.id, name, company, email, phone, title, source,
      batch_id → upload_batches.id, created_at, updated_at)
upload_batches(id, tenant_id, filename, row_count, imported, skipped, created_at)
entity_suggestions(id, tenant_id, canonical_name, member_lead_ids JSONB,
                   confidence NUMERIC, provider, status,  -- pending|merged|dismissed
                   created_at)
merged_entities(id, tenant_id, name, source_lead_ids JSONB, merged_at)

-- CRM core (issue: complete CRM). Companies and contacts can carry a
-- provenance link (lead_id) back to the original lead row they were
-- promoted from; deals link to companies/contacts; tasks link to any
-- entity through (entity_type, entity_id), which powers the per-entity
-- activity feed.
companies(id, tenant_id, name, domain, industry, notes, lead_id,
          created_at, updated_at)
contacts(id, tenant_id, name, email, phone, title,
         company_id → companies.id, lead_id, created_at, updated_at)
deals(id, tenant_id, name, company_id → companies.id, contact_id → contacts.id,
      value_cents BIGINT, stage,            -- discovery|qualified|proposal|negotiation|won|lost
      close_date DATE, stage_entered_at TIMESTAMPTZ, created_at, updated_at)
tasks(id, tenant_id, type,               -- call|email|note
      subject, notes, due_date, assigned_to,
      status,                             -- open|done
      entity_type,                        -- lead|company|contact|deal
      entity_id, created_at, updated_at)

-- Agent run log (issue: agentic features). One row per dispatcher run —
-- the deterministic rule engines persist what they saw, decided, and how
-- confident the rule set was, so the /agents panel can audit everything.
agent_runs(id, tenant_id, agent,          -- lead-score|next-best-action|deal-risk|auto-task
           input_summary TEXT, output JSONB, confidence NUMERIC, created_at)
```

Every table is tenant-scoped: queries filter on `tenant_id = jwt.sub`, enforced in a shared repository helper, never ad hoc. The current Go storage layer implements these collections as tenant-scoped in-memory stores (`crm.InMemoryStore`, `agents.InMemoryRunStore`) behind the same `Store` interfaces a SQL implementation would satisfy — schema and scoping rules above are the migration target.

The schema lives in `apps/api/internal/db/migrations/` and is applied idempotently on every API start through the embedded migration runner (`internal/db.Migrate`), so serverless cold starts against Turso always converge to the current schema. Users and leads persist through `auth.SQLUserStore` / `leads.SQLStore`; `upload_batches`, `entity_suggestions`, and `merged_entities` are created by migration 0001 ahead of their stores' SQL conversion.

## 6. Entity resolution pipeline (BYOK)

1. **Blocking** (deterministic, no LLM): normalize name/domain/email, group obvious candidates by shared tokens — cheap recall first.
2. **Pre-scoring** (deterministic): string similarity (Jaro-Winkler / Levenshtein) ranks candidate pairs, so only ambiguous pairs reach the LLM.
3. **LLM adjudication** (BYOK): ambiguous groups are sent to the provider with the user's `X-LLM-API-Key`; the prompt asks for duplicate/non-duplicate verdicts plus a confidence in `[0,1]`. The provider client is an interface — tests inject an `httptest` mock, never a real call.
4. **Human-in-the-loop merge**: suggestions render with confidence badges in the web UI; a merge is user-approved, writes `merged_entities`, and dismisses consumed suggestions.

Failure mapping: provider 5xx/timeout → `502` envelope; missing key → `401 byok_key_required`; malformed body → `422`.

## 7. AuthN / AuthZ

- `POST /api/auth/register` → bcrypt hash (cost ≥ 10), 201; hash never leaves the server.
- `POST /api/auth/login` → 200 + JWT on valid credentials; **401 `invalid_credentials` for both wrong password and unknown email** (no user enumeration).
- JWT: HS256, `sub` = user id, short expiry, verified by middleware on every `/api` route except `/auth/*`.
- Tenant scoping is part of authorization: a valid JWT for tenant A must yield 404 (not 403) on tenant B's resources, so IDs are not enumerable.

## 8. BYOK threat model

- The key enters the backend as `X-LLM-API-Key`, is held in memory only for the duration of the provider call, then dropped.
- **Never** written to the database, logs, metrics, or error bodies; a dedicated redaction wrapper covers the provider client.
- Client-side storage is `sessionStorage` (cleared on tab close), not `localStorage` and not cookies — deliberate trade-off: XSS is the residual risk, mitigated by CSP, no `dangerouslySetInnerHTML` for user data, and no third-party scripts. The key is never sent anywhere except `/api/*` paths that require it.
- `.env.example` documents this and a CI grep-guard (issue #1) fails the build if an `LLM_*` variable ever appears in environment templates.

## 9. Security checklist (OWASP)

Rate limiting on `/api/auth/login` and AI endpoints (429 after threshold); strict input validation and CSV header validation; parameterized SQL only; security headers (CSP, HSTS, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`); JWT expiry enforced; dependency scanning (`govulncheck`, `npm audit`) in CI; secrets exist only as GitHub Actions / Vercel secrets (`VERCEL_TOKEN`, `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID`, `DATABASE_URL`, `DATABASE_AUTH_TOKEN`, `JWT_SECRET`) and the database token rides the environment, never the URL. Issue #13 turns this checklist into regression tests plus `ocr review` triage.

## 10. Testing strategy

Pyramid: fast table-driven Go unit tests and Vitest/RTL component tests at the base; `httptest` integration tests against a test database in the middle; Playwright E2E happy path (login → import CSV → resolve → merge → chat) at the top. The LLM provider is always mocked in CI — no test depends on a real provider or a real key. Coverage gates ride on the existing `go test -race -cover` and Vitest runs.

## 11. Deployment & environments

GitHub Actions on push to `main`: lint + test both apps, then `vercel build/deploy --prod` using `VERCEL_TOKEN`, `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID`. PRs get Vercel preview deployments. Runtime secrets (`DATABASE_URL`, `DATABASE_AUTH_TOKEN`, `JWT_SECRET`) are configured in Vercel environment variables, never committed; the local path is `.env` (gitignored) seeded from `.env.example`.

## 12. Multi-provider BYOK (provider registry)

Until now every LLM call spoke one dialect: OpenAI-compatible chat completions (`internal/llm.HTTPClient`, model hardcoded to `gpt-4o-mini`). The next increment makes the provider a per-request choice — still zero stored credentials, no new environment variables, no change to the error taxonomy.

### 12.1 Request contract (headers on every AI route)

| Header | Purpose | Values |
| --- | --- | --- |
| `X-LLM-API-Key` | the user's key for the chosen provider | required (unchanged) |
| `X-LLM-Provider` | which adapter to use | `openai` (default — backward compatible) · `google` · `openrouter` |
| `X-LLM-Model` | optional model override | e.g. `gemini-1.5-flash`, `anthropic/claude-3.5-sonnet` |
| `X-LLM-Base-URL` | optional, honored by `openai` only | any OpenAI-compatible gateway (Ollama, vLLM, Groq, Together); SSRF-guarded |

Missing key → `401 byok_key_required` (unchanged). Unknown provider id → `400 unsupported_provider`, resolved before any provider call is made.

### 12.2 Registry & adapters

```go
// internal/llm — one interface, three adapters, resolved per request.
type Request struct {
    Messages []Message
    Model    string // empty → adapter default
    BaseURL  string // honored only by the openai adapter
}

type Client interface {
    Complete(ctx context.Context, req Request, apiKey string) (string, error)
}
```

| Adapter | Wire | Auth | Default model |
| --- | --- | --- | --- |
| `openai` | OpenAI chat completions, `POST {base}/chat/completions` | `Authorization: Bearer` | `gpt-4o-mini` |
| `google` | `POST https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent` | `x-goog-api-key` | `gemini-1.5-flash` |
| `openrouter` | OpenAI chat completions, `POST https://openrouter.ai/api/v1/chat/completions` | `Authorization: Bearer` | `openai/gpt-4o-mini` |

Translation rules:

- `google` maps canonical messages to `contents` (`user` → `user`, `assistant` → `model`) plus `systemInstruction` for the system role; replies concatenate `candidates[0].content.parts[*].text`.
- `openrouter` is OpenAI wire with namespaced model ids (`vendor/model`) passed through verbatim.
- Everything above the registry stays provider-agnostic: chat and resolve handlers never see a wire format.

### 12.3 Error taxonomy (unchanged, per adapter)

Transport failure, timeout, provider 5xx and unparsable replies → `ErrProviderUnavailable` → `502 provider_unavailable`; provider 401/403 → `ErrKeyRejected` → `402 byok_key_rejected` with the provider message passed through `Redact`. The existing `mapProviderError` keeps working for every adapter.

### 12.4 Security invariants (now enforced per adapter)

1. Keys stay per-request and in-memory; never persisted, never logged. Redaction wraps every adapter.
2. No new environment variables — provider selection is request-scoped, so the CI grep-guard (`LLM_*` / `OPENAI_*` ban) stays clean.
3. `X-LLM-Base-URL` is SSRF-guarded: honored only for provider `openai`; `https` required except `http://localhost*` / `http://127.0.0.1*`; internal IP ranges rejected with `400`.
4. Adapter tests run against `httptest` fixtures only — deterministic, offline, zero cost.
5. `resolve/provider.go` folds into the registry so key handling lives in exactly one package (removing the duplication flagged in the `internal/llm` package docs).

### 12.5 Web changes

- BYOK settings gains a provider select (OpenAI-compatible | Google Gemini | OpenRouter) plus optional model and custom-endpoint fields.
- Storage migrates `ef.llm.key` → `ef.llm.settings` (`{provider, key, model?, baseUrl?}`) with a legacy-shape read fallback; the key never re-renders into the DOM after save.
- `lib/ai.ts` `aiHeaders()` attaches `X-LLM-Provider` + `X-LLM-API-Key`, and `X-LLM-Model` / `X-LLM-Base-URL` when set.

## 13. Complete CRM, agents, responsive surfaces

### 13.1 CRM core (`apps/api/crm`)

Companies, contacts, deals (with the stage-move API), and tasks/activities share one tenant-scoped store composed in `NewMux` alongside the leads store. Deals carry `value_cents`, `close_date`, and `stage_entered_at` (reset on every `PATCH /api/deals/{id}/stage`, which validates against the canonical stage order and refuses moves out of won/lost with `409 deal_closed`). Tasks file a `call|email|note` against any entity via `(entity_type, entity_id)` — that tuple is the per-entity activity feed (`GET /api/tasks?entity_type=…&entity_id=…`). Global search (`GET /api/search?q=`, `crm.NewSearchHandler`) spans the CRM collections plus the leads store, returning ≤5 lightweight hits per group with direct `href`s. Every route gets a contract test in `crm/crm_test.go` and `main_test.go`, following the repo's every-web-called-route-is-tested pattern.

### 13.2 Deterministic agents (`apps/api/agents`)

The dispatcher (`POST /api/agent/run {agent, entity_type?, entity_id?}`) routes to four rule engines over stored data — no external AI API calls, no keys, no BYOK header contact:

| Agent | Scope | Rules |
| --- | --- | --- |
| `lead-score` | tenant scan | recency of the lead's creation + engagement signals (email/company/notes present); hot/warm/cold tiers from the score |
| `next-best-action` | per entity (lead, company, contact, deal) | open follow-ups, quiet records (no recent activities), missing contact data; priority-ranked actions with rationales |
| `deal-risk` | tenant scan | per-stage idle timers (see 13.3), passed close dates, high-value deals ($50k+) with no activities; low/high risk levels |
| `auto-task` | tenant scan | the automation rules engine — creates follow-up tasks idempotently (skip when the subject already exists) |

Every run persists to the `agent_runs` log (agent, input summary, output JSON, confidence in `[0,1]` derived from how much data the rules had) and is auditable via `GET /api/agent/runs` and `GET /api/agent/runs/{id}`. The clock is injectable (`WithClock`) so tests age records deterministically without sleeping.

### 13.3 Automation rules engine

One rule class today, documented in `agents/automation.go` and evaluated by `auto-task` on every run (and flagged by `deal-risk` as a risk reason):

- **Deal idle in stage N days → auto-create a follow-up task** (due in 3 days, assigned to the `auto-task` sentinel). Stage thresholds shrink as a deal advances: discovery 21d, qualified 14d, proposal 10d, negotiation 7d; won/lost never idle.

Supporting rules in the same engine: bare leads (no email, no activities) get an intro-call task (due in 2 days), and overdue open tasks get a `Chase: …` task (due in 1 day). Idempotence is per-run: a trigger that already produced its task is skipped (`skipped_existing`).

### 13.4 Web surfaces

- `/companies`, `/contacts`, `/deals`, `/tasks`, `/agents`, `/search` workspaces plus detail routes `/companies/{id}`, `/contacts/{id}`, `/leads/{id}` — each detail page carries the per-entity `ActivityFeed` and links back through breadcrumbs.
- The `/agents` panel renders the agent registry as cards (the per-entity agent gets type/record pickers), a suggestion feed of the newest outputs, and the run-log table.
- Deals support `?deal={id}` focus (from search results) with a highlighted, scrolled-to card.

### 13.5 Responsive contract (mobile-first audit)

- No horizontal scroll at 360px; every fixed-width surface is either hidden, transformed, or `w-full`-constrained below its breakpoint.
- Data tables (`ef-table-cards` in `globals.css`) collapse to stacked cards under 640px: the header row hides and each `<td data-label="…">` self-labels via a CSS `::before` reading the attribute; icon/action cells opt out with `ef-cell-icon` / `ef-cell-actions`.
- The sidebar becomes an overlay drawer under `md` (hamburger trigger, backdrop tap / Escape / navigation closes it); the global search lives in the drawer-reachable header on `md+` and every destination stays reachable at 360px.
- Forms stack vertically (`flex-col sm:flex-row` patterns); the kanban board (`.ef-kanban`) scrolls horizontally on mobile with `scroll-snap-type: x mandatory` snapping per stage column.
