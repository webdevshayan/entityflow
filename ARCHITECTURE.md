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
                   │ Postgres         │
                   │ DATABASE_URL     │
                   └──────────────────┘
```

## 3. Containers & responsibilities

| Container | Stack | Responsibility |
| --- | --- | --- |
| `apps/web` | Next.js 14, TypeScript, Tailwind; Vitest + RTL + Playwright | Login, leads dashboard, CSV upload UI, entity resolution view, chat, BYOK settings modal |
| `apps/api` | Go 1.22 (chi), `pgx` | Auth (JWT), leads CRUD, CSV ingest, entity resolution orchestration, chat proxy |
| Postgres | managed (e.g. Neon) | `DATABASE_URL`; tenants, leads, batches, suggestions, merges |
| LLM provider | user-chosen (OpenAI, Anthropic, …) | Called server-side, transiently, with the user's own key |

## 4. Request routing

`vercel.json` evaluates rewrites in order:

1. `/api/:path*` → Go serverless functions (backend owns the `/api` namespace).
2. `/:path*` → Next.js app (frontend catch-all).

The Go handlers live in `apps/api` and are exposed to Vercel's function builder; issue #1 owns making this concrete and green. Static assets and Next.js routes never collide with `/api`.

## 5. Data model (initial)

```sql
users(id, email UNIQUE, password_hash, created_at)
leads(id, tenant_id → users.id, name, company, email, phone, title, source,
      batch_id → upload_batches.id, created_at, updated_at)
upload_batches(id, tenant_id, filename, row_count, imported, skipped, created_at)
entity_suggestions(id, tenant_id, canonical_name, member_lead_ids JSONB,
                   confidence NUMERIC, provider, status,  -- pending|merged|dismissed
                   created_at)
merged_entities(id, tenant_id, name, source_lead_ids JSONB, merged_at)
```

Every table is tenant-scoped: queries filter on `tenant_id = jwt.sub`, enforced in a shared repository helper, never ad hoc.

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

Rate limiting on `/api/auth/login` and AI endpoints (429 after threshold); strict input validation and CSV header validation; parameterized SQL only; security headers (CSP, HSTS, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`); JWT expiry enforced; dependency scanning (`govulncheck`, `npm audit`) in CI; secrets exist only as GitHub Actions / Vercel secrets (`VERCEL_TOKEN`, `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID`, `DATABASE_URL`, `JWT_SECRET`). Issue #13 turns this checklist into regression tests plus `ocr review` triage.

## 10. Testing strategy

Pyramid: fast table-driven Go unit tests and Vitest/RTL component tests at the base; `httptest` integration tests against a test database in the middle; Playwright E2E happy path (login → import CSV → resolve → merge → chat) at the top. The LLM provider is always mocked in CI — no test depends on a real provider or a real key. Coverage gates ride on the existing `go test -race -cover` and Vitest runs.

## 11. Deployment & environments

GitHub Actions on push to `main`: lint + test both apps, then `vercel build/deploy --prod` using `VERCEL_TOKEN`, `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID`. PRs get Vercel preview deployments. Runtime secrets (`DATABASE_URL`, `JWT_SECRET`) are configured in Vercel environment variables, never committed; the local path is `.env` (gitignored) seeded from `.env.example`.
