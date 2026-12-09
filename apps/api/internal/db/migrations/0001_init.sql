-- EntityFlow initial schema (Turso / libSQL, SQLite dialect).
--
-- Source of truth: ARCHITECTURE.md section 5 ("Data model (initial)").
-- Every table is tenant-scoped: application queries always filter by
-- tenant_id = jwt.sub through the shared store layer, never ad hoc.
-- JSONB columns from the architecture doc map to TEXT holding a JSON
-- array in SQLite; the CHECK below guards the suggestion lifecycle.

CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS leads (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL,
    name       TEXT NOT NULL DEFAULT '',
    company    TEXT NOT NULL DEFAULT '',
    email      TEXT NOT NULL DEFAULT '',
    notes      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_leads_tenant ON leads (tenant_id);

CREATE TABLE IF NOT EXISTS upload_batches (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL,
    filename   TEXT NOT NULL,
    row_count  INTEGER NOT NULL DEFAULT 0,
    imported   INTEGER NOT NULL DEFAULT 0,
    skipped    INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_upload_batches_tenant ON upload_batches (tenant_id);

CREATE TABLE IF NOT EXISTS entity_suggestions (
    id              TEXT PRIMARY KEY,
    tenant_id       TEXT NOT NULL,
    canonical_name  TEXT NOT NULL,
    member_lead_ids TEXT NOT NULL DEFAULT '[]',
    confidence      REAL NOT NULL,
    provider        TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'merged', 'dismissed')),
    created_at      TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_entity_suggestions_tenant ON entity_suggestions (tenant_id);

CREATE TABLE IF NOT EXISTS merged_entities (
    id              TEXT PRIMARY KEY,
    tenant_id       TEXT NOT NULL,
    name            TEXT NOT NULL,
    source_lead_ids TEXT NOT NULL DEFAULT '[]',
    merged_at       TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_merged_entities_tenant ON merged_entities (tenant_id);
