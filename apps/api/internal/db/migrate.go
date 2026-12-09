package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// migrationNamePattern keeps migration files ordered and self-describing:
// NNNN_snake_case_description.sql, applied in lexical order.
var migrationNamePattern = regexp.MustCompile(`^\d{4}_[a-z0-9_]+\.sql$`)

// schemaMigrationsDDL is idempotent by construction so the runner can
// create it before reading which versions are already applied.
const schemaMigrationsDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
    version    TEXT PRIMARY KEY,
    applied_at TEXT NOT NULL
)`

// Migrate applies every embedded migration that schema_migrations does not
// record yet, in file order. Each migration runs inside one transaction
// together with its version insert, so a failed migration never half-applies
// and a successful one is never applied twice — safe to call on every
// server start, including Vercel cold starts against Turso.
func Migrate(ctx context.Context, database *sql.DB) error {
	if _, err := database.ExecContext(ctx, schemaMigrationsDDL); err != nil {
		return fmt.Errorf("db: ensure schema_migrations: %w", err)
	}

	names, err := migrationNames()
	if err != nil {
		return err
	}

	applied, err := appliedVersions(ctx, database)
	if err != nil {
		return err
	}

	for _, name := range names {
		if applied[migrationVersion(name)] {
			continue
		}
		if err := applyMigration(ctx, database, name); err != nil {
			return err
		}
	}

	return nil
}

// migrationNames returns the embedded migration file names in apply order,
// rejecting files that break the naming convention.
func migrationNames() ([]string, error) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("db: list embedded migrations: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !migrationNamePattern.MatchString(name) {
			return nil, fmt.Errorf("db: migration file %q does not match NNNN_snake_case_name.sql", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)

	return names, nil
}

// appliedVersions reads the recorded migration versions into a set.
func appliedVersions(ctx context.Context, database *sql.DB) (map[string]bool, error) {
	rows, err := database.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("db: read schema_migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	applied := map[string]bool{}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("db: scan schema_migrations: %w", err)
		}
		applied[version] = true
	}

	return applied, rows.Err()
}

// applyMigration executes one migration inside a transaction and records
// its version with a UTC timestamp on success.
func applyMigration(ctx context.Context, database *sql.DB, name string) error {
	content, err := migrationsFS.ReadFile("migrations/" + name)
	if err != nil {
		return fmt.Errorf("db: read migration %q: %w", name, err)
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin migration %q: %w", name, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	for _, statement := range splitStatements(string(content)) {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("db: migration %q statement failed: %w", name, err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		"INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)",
		migrationVersion(name), time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("db: record migration %q: %w", name, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit migration %q: %w", name, err)
	}
	committed = true

	return nil
}

// migrationVersion extracts the NNNN prefix that schema_migrations records.
func migrationVersion(name string) string {
	return name[:4]
}

// splitStatements splits a SQL script into individual statements on
// semicolons that are not inside string literals, quoted identifiers, or
// comments; comments are dropped entirely. This keeps remote libSQL
// connections working: the Hrana wire protocol expects one statement per
// execute, unlike local SQLite drivers which accept multi-statement strings.
//
// Limitation: SQLite trigger bodies (BEGIN ... END) need grammar awareness
// beyond this scanner; migrations in this repository avoid triggers, and
// the splitter is extended before the first trigger-bearing migration.
func splitStatements(script string) []string {
	var statements []string
	var current strings.Builder

	const (
		stateNormal = iota
		stateLineComment
		stateBlockComment
		stateString
		stateQuotedIdent
	)
	state := stateNormal

	flush := func() {
		if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
			statements = append(statements, trimmed)
		}
		current.Reset()
	}

	for i := 0; i < len(script); i++ {
		c := script[i]
		next := byte(0)
		if i+1 < len(script) {
			next = script[i+1]
		}

		switch state {
		case stateNormal:
			switch {
			case c == '-' && next == '-':
				state = stateLineComment
				i++
			case c == '/' && next == '*':
				state = stateBlockComment
				i++
			case c == '\'':
				state = stateString
				current.WriteByte(c)
			case c == '"':
				state = stateQuotedIdent
				current.WriteByte(c)
			case c == ';':
				flush()
			default:
				current.WriteByte(c)
			}
		case stateLineComment:
			// Drop the comment; a newline becomes a plain space so the
			// tokens it separated stay separated.
			if c == '\n' {
				state = stateNormal
				current.WriteByte(' ')
			}
		case stateBlockComment:
			if c == '*' && next == '/' {
				state = stateNormal
				i++
			}
		case stateString:
			current.WriteByte(c)
			if c == '\'' {
				if next == '\'' { // escaped '' stays inside the literal
					current.WriteByte(next)
					i++
				} else {
					state = stateNormal
				}
			}
		case stateQuotedIdent:
			current.WriteByte(c)
			if c == '"' {
				if next == '"' { // escaped "" stays inside the identifier
					current.WriteByte(next)
					i++
				} else {
					state = stateNormal
				}
			}
		}
	}
	flush()

	return statements
}
