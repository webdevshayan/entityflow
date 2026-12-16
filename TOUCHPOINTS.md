# entityflow touchpoint map

Feature -> exact files that must change. Fleet law 8 (Shayan, 2026-12-11):
every project keeps a find-anything-fast file; update it with every merged feature.

Two deployables: `apps/web` (Next.js App Router, TypeScript, vitest) and
`apps/api` (Go net/http, JWT bearer auth, per-tenant scoping). The web client
talks to the API with `Authorization: Bearer <jwt>` from sessionStorage
(`ef_jwt`); list endpoints return `{ data, meta: { page, limit, total } }`.

| Change | Files that must change |
| --- | --- |
| Nav item / shell layout | `apps/web/components/AppShell.tsx` (NAV_ITEMS + icon), page route `apps/web/app/<area>/page.tsx` |
| New CRM entity (page + API) | `apps/web/app/<entity>/page.tsx`, `apps/web/components/<Entity>Dashboard.tsx`, client `apps/web/lib/crm.ts`, API `apps/api/crm/handler.go` + `store.go` (+ `cursor.go` for keyset lists), tests both sides |
| Lead detail / resolution view | `apps/web/components/LeadDetail.tsx`, `apps/web/components/ResolutionView.tsx`, `apps/web/app/leads/[id]/`, `apps/web/lib/resolve.ts`, API `apps/api/resolve/` (handler, pipeline, provider, redact) |
| Lead upload (CSV) | `apps/web/components/CsvUpload.tsx`, `apps/web/app/leads/upload/`, `apps/web/lib/leadsUpload.ts`, API `apps/api/leads/upload/` |
| Auth perimeter (login/register/JWT) | `apps/web/app/login/` + `apps/web/app/register/`, `apps/web/lib/auth.ts`, API `apps/api/auth/` (handler, login, register, middleware, sqlstore); JWT claims shape lives in `middleware.go` |
| RBAC / teams | `apps/api/teams/` (handler, sqlstore, store), role walls in `apps/api/auth/middleware.go`, team-scoped queries in each domain store |
| Deals / stage moves | `apps/web/components/DealsBoard.tsx`, stage-move API in `apps/web/lib/crm.ts`, `apps/api/crm/handler.go` (stage transition rules live server-side) |
| Activities feed (per-entity) | `apps/web/components/ActivityFeed.tsx`, activities rows in `apps/api/crm/store.go` |
| Agents / AI automation | `apps/web/components/AgentsPanel.tsx`, `apps/web/lib/agents.ts`, API `apps/api/agents/` (dispatcher, automation, lead_score, deal_risk, next_best_action, auto_task) |
| BYOK (bring-your-own-key) | `apps/web/components/ByokSettings.tsx`, `apps/web/app/settings/page.tsx`, `apps/web/lib/byok.ts`, key handling in `apps/api/agents/handler.go` |
| Chat drawer | `apps/web/components/ChatDrawer.tsx`, `apps/web/lib/chat.ts`, API `apps/api/chat/chat.go` |
| Search | `apps/web/app/search/`, `apps/web/components/SearchResultsView.tsx`, `apps/web/lib/search.ts`, backend search route wired in `apps/api/main.go` |
| Audit ledger | `apps/api/audit/` (store, sqlstore), append call sites inside each domain store's write path |
| HTTP headers / CORS | `apps/api/headers.go` |
| Icons | `apps/web/components/icons.tsx` (Material Symbols names), pika icon config `apps/web/pikaicons.json` + `apps/web/components/pika/` |
| Theme / global styles | `apps/web/app/globals.css`, `apps/web/app/fonts.ts` + `apps/web/app/fonts/`, `apps/web/app/layout.tsx` |
| API wire contract changes | `apps/api/contract_web_test.go` + `apps/api/rbac_contract_test.go` (cross-side contract pins), matching client fn in `apps/web/lib/` |

| CI Go toolchain pin (govulncheck gate) | `.github/workflows/deploy.yml` (Setup Go step `go-version`; a floating spec resolves from the runner's cached toolchain, so pin the patch: 1.27.5) |
| Lint gate, web (flat config) | `apps/web/eslint.config.mjs` (effective rule set pinned inline, availability-guarded for plugin majors), `eslint.config.mjs` at repo root; the gate runs `bunx eslint .` in `.github/workflows/deploy.yml` and locally via `.tools/check-frontend.sh` |
Gates (both must pass before any PR):

- Frontend: `bash .tools/check-frontend.sh` (eslint + prettier + vitest over apps/web).
- Backend: gofmt, go vet, `go test ./...` in `apps/api` (contract tests included),
  `bash scripts/validate-config.sh` where config changed.
