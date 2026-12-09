package db

import (
	"errors"
	"strings"

	"modernc.org/sqlite"
)

// SQLite extended result codes the stores care about.
const (
	codeConstraint        = 19   // SQLITE_CONSTRAINT
	codeConstraintPrimKey = 1555 // SQLITE_CONSTRAINT_PRIMARYKEY
	codeConstraintUnique  = 2067 // SQLITE_CONSTRAINT_UNIQUE
)

// IsUniqueViolation reports whether err is a UNIQUE or PRIMARY KEY
// constraint violation. Local SQLite (modernc.org/sqlite) surfaces typed
// errors with extended codes; the remote Hrana path against Turso returns
// error strings, so a conservative text match covers both transports.
// Stores use it to translate the database's authority (the unique index)
// into domain errors such as auth.ErrEmailTaken under a concurrent race.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}

	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case codeConstraint, codeConstraintPrimKey, codeConstraintUnique:
			return true
		}
	}

	return strings.Contains(strings.ToLower(err.Error()), "unique constraint")
}
