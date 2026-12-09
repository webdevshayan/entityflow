# Turso migration dry-run — SQLite file → Turso libSQL (issue #65)

Follow-through on PR #58 (Turso-backed persistence, merged as `ec6805f` after
the post-flagship conflict resolution in `f52ba7a`). This document is the
dry-run: what actually changes when a deployment moves from a local SQLite
file to a Turso libSQL database, what was verified locally, and what stays
in-memory by design for now.

## 1. What the persistence layer looks like on main

| Surface | In-memory (`DATABASE_URL` unset) | SQL (Turso/libSQL) |
| --- | --- | --- |
| Users (register/login) | `auth.InMemoryUserStore` | `auth.SQLUserStore` |
| Leads, upload batches | `leads.InMemoryStore` | `leads.SQLStore` |
| Entity suggestions, merges | resolve store | resolve SQL-backed (PR #58) |
| Teams + memberships (this PR) | `teams.InMemoryStore` | `teams.SQLStore` |
| Audit ledger (this PR) | `audit.InMemoryStore` | `audit.SQLStore` |
| CRM companies/contacts/deals/tasks | `crm.InMemoryStore` | *in-memory, documented below* |
| Agent run log | `agents.InMemoryRunStore` | *in-memory, documented below* |

Selection is env-driven at boot (`storesFromEnv` in `apps/api/main.go`):
`DATABASE_URL` set → open via `internal/db.Open`, apply the embedded
migrations idempotently (`internal/db.Migrate`, tracked in
`schema_migrations`), and build the SQL stores; unset → the historical
in-memory fallback so `go run .` keeps working with zero configuration.

## 2. The dry-run steps (SQLite file → Turso)

Everything below was executed locally against the `libsql-client-go` driver
(the same driver Turso uses remotely; `file:` URLs exercise it without
network credentials):

1. **Provision.** `turso db create entityflow-prod --location <nearest>` —
   the resulting `libsql://entityflow-prod-<org>.turso.io` URL is the
   production `DATABASE_URL`. Locally the equivalent is
   `DATABASE_URL=file:./entityflow-dryrun.db` (same schema, same driver,
   same migrations).
2. **Credentials.** `turso db tokens create entityflow-prod` produces the
   `DATABASE_AUTH_TOKEN`. Both values ride the environment only — Vercel
   project env vars in production, never the URL, never the repo (the
   driver itself rejects tokens embedded in URLs; `internal/db` fails the
   boot when a remote URL has no token).
3. **Migrate.** No manual SQL step: the server applies the embedded
   migrations on every boot (also Vercel cold starts). Idempotence is
   asserted by `TestMigrateCreatesSchemaAndIsIdempotent` — the second run
   is a no-op, and one row per embedded migration file is recorded in
   `schema_migrations`.
4. **Schema contents.** `0001_init.sql` (users, leads, upload_batches,
   entity_suggestions, merged_entities) and `0002_teams_rbac_audit.sql`
   (users.role, teams, team_members, audit_log). Migration 0002 is purely
   additive — `ALTER TABLE users ADD COLUMN role ... DEFAULT 'member'` plus
   new tables — so an existing 0001 database migrates in place with no data
   break.
5. **Wire env.** Production: `DATABASE_URL=libsql://…`, `DATABASE_AUTH_TOKEN=…`,
   `JWT_SECRET=<openssl rand -base64 48>`. Local dev without Turso: only
   `DATABASE_URL=file:…` (the auth token is ignored for `file:` URLs).

## 3. What changes vs. what stays

**Changes (behind the same Go interfaces):**

- Storage engine: pure-Go SQLite (`modernc.org/sqlite`) for local `file:`
  URLs vs. the libSQL Hrana wire protocol for `libsql://` — both behind
  `database/sql`, so stores and handlers are identical.
- Timestamps: the SQL stores write UTC with a fixed-width nanosecond
  fraction (`2006-01-02T15:04:05.000000000Z07:00`) so lexicographic order
  equals chronological order — the property the keyset (cursor) walks and
  the audit ledger's `ORDER BY created_at DESC, id DESC` need. Databases
  written by the older trimmed-RFC3339Nano format still parse fine; within
  one second they can mis-order in cursor walks. Production starts from a
  fresh Turso database, so no legacy rows exist there; a pre-existing
  database that needs exact ordering can be reimported (leads → CSV →
  upload) before cutover.
- Failure modes: a remote database that is unreachable or missing its
  token fails the boot fast and credential-safely (no URL, no token, no DSN
  in any error message), instead of silently degrading to ephemeral data.

**Stays:**

- Every HTTP contract: route shapes, JSON envelopes, status codes. The web
  app needs no change beyond the new register/teams surfaces.
- The in-memory CRM and agent run log. They keep their documented
  durability contract ("in-memory until the Postgres store lands") —
  converting them to SQL is the flagged next step and deliberately out of
  this PR: it is a storage refactor of ~1,900 lines with its own review
  cycle, while this PR's scope is auth + issue #64 + the dry-run.
- BYOK rules: LLM keys still never touch disk, logs, or the database.

## 4. Verification performed

- `go test ./...` in `apps/api` — all packages green on this branch,
  including the SQL paths: `TestStoresFromEnvLibSQL` opens a migrated
  database through the libsql driver, writes a user and a lead, rebuilds
  the whole persistence layer (restart simulation), and asserts the data
  survived; `auth`/`leads` SQL store tests run their full CRUD against
  `file:` URLs through the same driver Turso uses remotely.
- The full suite against the Turso driver locally:
  `DATABASE_URL=file:/tmp/entityflow-dryrun.db go test ./...` — green (the
  suite boots the SQL stores through `storesFromEnv`'s selection logic).
- Migration idempotence re-checked with `0002` present: two boots → exactly
  one `schema_migrations` row per file, no re-apply.

## 5. Production cutover checklist

1. Create the Turso database and token; store both as Vercel environment
   variables (`DATABASE_URL`, `DATABASE_AUTH_TOKEN`), plus `JWT_SECRET`.
2. Deploy — the first boot applies `0001` + `0002` automatically.
3. Register the instance owner (first registration becomes the `owner`
   role) and create the workspace teams.
4. Smoke: `GET /api/health`, register → login → `GET /api/auth/me`,
   create a team, invite a member, run one agent, `GET /api/audit`.
