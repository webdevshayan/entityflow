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
│   │   ├── resolve/    # LLM entity resolution (BYOK)
│   │   └── chat/       # LLM chat (BYOK)
│   └── web/            # Next.js + TypeScript + Tailwind frontend
│       ├── app/        # login, leads dashboard, resolution view, chat, settings
│       └── components/
├── .github/workflows/  # CI/CD: lint + test gate, then Vercel production deploy
├── vercel.json         # /api/* → backend, /* → frontend
└── ARCHITECTURE.md     # containers, data model, BYOK threat model
```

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

Issues [#1–#13](https://github.com/webdevshayan/entityflow/issues) are the TDD backlog: monorepo + CI/CD, auth, leads CRUD, CSV import, BYOK entity resolution, chat, and security hardening with E2E coverage.
