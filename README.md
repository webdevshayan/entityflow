# EntityFlow

[![CI/CD](https://github.com/webdevshayan/entityflow/actions/workflows/deploy.yml/badge.svg)](https://github.com/webdevshayan/entityflow/actions/workflows/deploy.yml)

> AI-powered CRM with entity resolution at its core. Bring your own key — your LLM credentials never touch our servers.

EntityFlow is a CRM for teams drowning in duplicate accounts and contacts. Import a CSV of leads, and the platform clusters them into deduplicated entities (companies, people) with **confidence-scored merge suggestions** you approve in one click. Every AI capability — entity resolution and chat — is **BYOK (Bring Your Own Key)**: the user pastes their own LLM provider key in the browser, it lives in `sessionStorage`, and it travels per-request on the `X-LLM-API-Key` header. The backend uses it transiently and stores nothing.

## Monorepo layout

```
entityflow/
├── apps/
│   ├── api/            # Go API — serverless functions deployed under /api/*
│   │   ├── auth/       # register, login (JWT), middleware
│   │   ├── leads/      # CRUD + CSV upload + pagination
│   │   ├── crm/        # companies, contacts, deals (stage-move), tasks, global search
│   │   ├── agents/     # deterministic rule-engine agents + run log + automation rules
│   │   ├── resolve/    # LLM entity resolution (BYOK)
│   │   └── chat/       # LLM chat (BYOK)
│   └── web/            # Next.js + TypeScript + Tailwind frontend
│       ├── app/        # login, leads, companies, contacts, deals, tasks, agents,
│       │               # global search, per-entity detail pages, upload, settings
│       └── components/ # dashboards, kanban board, activity feed, agents panel
├── .github/workflows/  # CI/CD: lint + test gate, then Vercel production deploy
├── vercel.json         # /api/* → backend, /* → frontend
└── ARCHITECTURE.md     # containers, data model, BYOK threat model
```

## Features

- **Leads**: import a CSV, page through the dashboard, promote records into the CRM.
- **Companies & contacts**: tenant-scoped entity lists plus detail pages that carry the linked contacts, the open pipeline, and the per-entity activity feed.
- **Deals pipeline**: a kanban board with stage moves (`PATCH /api/deals/{id}/stage`), deal value, close date, and per-stage stall timers that feed the risk agent.
- **Tasks / activities**: call, email, and note records with due dates and assignees; filterable list views (status, type, entity) and a per-entity activity feed.
- **Global search**: one query across leads, companies, contacts, deals, and tasks (`GET /api/search?q=`), results linked straight to each record.
- **Agents**: deterministic server-side rule engines — no external AI calls, no keys:
  - `lead-score` — recency + engagement scoring with hot/warm/cold tiers.
  - `next-best-action` — rule-based follow-up suggestions per entity.
  - `deal-risk` — stalled-stage timers, passed close dates, high-value deals with no activities.
  - `auto-task` — automation rules that create follow-up tasks (idle deal in stage N days → follow-up task; idempotent per run).
  - Every run is persisted (agent, input summary, output JSON, confidence) and auditable at `GET /api/agent/runs`; the `/agents` panel renders cards, triggers, a suggestion feed, and the run log.
- **Responsive UI, mobile-first**: no horizontal scroll at 360px; data tables collapse to stacked cards under 640px (each cell self-labeled via CSS `::before` reading `data-label`); the sidebar becomes a drawer under `md`; forms stack vertically; the kanban board scrolls horizontally with scroll snapping on mobile.

## API surface

| Route | What it does |
| --- | --- |
| `GET /api/health` | liveness probe |
| `POST /api/auth/register` · `POST /api/auth/login` | bcrypt + JWT |
| `GET/POST /api/leads` · `GET/PATCH/DELETE /api/leads/{id}` | leads CRUD |
| `POST /api/leads/upload` | CSV bulk import |
| `POST /api/resolve` | BYOK entity resolution |
| `POST /api/chat` | BYOK chat |
| `GET/POST /api/companies` · `GET/PATCH/DELETE /api/companies/{id}` | companies |
| `GET/POST /api/contacts` · `GET/PATCH/DELETE /api/contacts/{id}` | contacts (filterable by `company_id`) |
| `GET/POST /api/deals` · `GET/PATCH/DELETE /api/deals/{id}` · `PATCH /api/deals/{id}/stage` | deals + stage-move API |
| `GET/POST /api/tasks` · `GET/PATCH/DELETE /api/tasks/{id}` | tasks/activities (filterable by `type`, `status`, `entity_type`, `entity_id`) |
| `GET /api/search?q=` | global search across entities, deals, tasks, leads |
| `POST /api/agent/run` · `GET /api/agent/runs` · `GET /api/agent/runs/{id}` | agent dispatcher + run log |

Every CRM/agent route is tenant-scoped behind `auth.RequireAuth`: a valid JWT for tenant A gets a 404 on tenant B's resources.

## Getting started

Prerequisites: Go 1.22+, Node 20+, Docker (local Postgres).

```bash
cp .env.example .env          # fill DATABASE_URL + JWT_SECRET (never commit .env)
cd apps/api && go test ./... && go run .
cd apps/web && npm ci && npm test && npm run dev
```

`DATABASE_URL` and `JWT_SECRET` are the only server-side secrets. There is no `LLM_API_KEY` and there never will be — see [Security model](#security-model).

CI runs `bash scripts/validate-config.sh` before the quality jobs on every push and pull request: it asserts the `vercel.json` rewrites, the `.env.example` secrets, and the BYOK grep-guard (no `LLM_*` / `OPENAI_*` / `ANTHROPIC_*` variables in any committed env file). `GET /api/health` returns `{"status":"ok"}` and is the liveness probe for uptime checks.

## Testing philosophy (TDD)

Every feature in the backlog is built **red → green → refactor**. Each issue lists the failing tests to write *first*; a PR must show the RED commit (tests only, CI red) before the GREEN commit (implementation, CI green). Skipped, todo'd, or weakened tests are rejected in review.

```bash
cd apps/api && go test -race -cover ./...     # table-driven Go tests
cd apps/web && npm test                       # Vitest + React Testing Library
cd apps/web && npx playwright test            # E2E (issue #13)
```

## Security model

| Concern | Approach |
| --- | --- |
| LLM credentials | **BYOK** — `sessionStorage` in the browser, sent per-request as `X-LLM-API-Key`, never persisted server-side, never logged, redacted from error envelopes |
| Passwords | bcrypt-hashed, never returned by any endpoint |
| Sessions | short-lived JWT (HS256) signed with `JWT_SECRET` |
| Transport | HTTPS only, HSTS, CSP, `X-Frame-Options: DENY` |
| Input | strict validation on every endpoint; parameterized SQL only |
| Rate limiting | 429s on auth and AI endpoints (issue #13) |

## Roadmap

Issues [#1–#13](https://github.com/webdevshayan/entityflow/issues) are the TDD backlog: monorepo + CI/CD, auth, leads CRUD, CSV import, BYOK entity resolution, chat, and security hardening with E2E coverage. On top of that backlog the platform now ships the full CRM core (companies, contacts, deals pipeline, tasks/activities, global search), the deterministic agent suite with its automation rules engine, and a mobile-first responsive pass over every surface.
