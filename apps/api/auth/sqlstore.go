package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// SQLUserStore persists users in the configured libSQL database (Turso in
// production, a local SQLite file through the same driver in development).
// It implements UserStore with parameterized SQL only — no value ever
// reaches a statement by string composition. Email uniqueness is enforced
// by the users.email UNIQUE index; the store translates it to ErrEmailTaken
// both eagerly (pre-check) and under a concurrent race (insert violation).
type SQLUserStore struct {
	db     *sql.DB
	logger *log.Logger
}

// NewSQLUserStore returns a store ready to use against a migrated database.
func NewSQLUserStore(database *sql.DB, logger *log.Logger) *SQLUserStore {
	if logger == nil {
		logger = log.Default()
	}

	return &SQLUserStore{db: database, logger: logger}
}

// userColumns lists the users projection once: every read must agree on the
// shape, and role joined the schema in migration 0002 with a NOT NULL
// default, so historical rows scan fine.
const userColumns = "id, email, password_hash, role"

// scanUser scans one user row in the userColumns order.
func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var user User
	err := row.Scan(&user.ID, &user.Email, &user.PasswordHash, &user.Role)

	return user, err
}

// instanceRoleFor assigns the registration-order role: the very first user
// of an instance is its owner, everyone after is a member.
func instanceRoleFor(userCount int) string {
	if userCount == 0 {
		return RoleOwner
	}

	return RoleMember
}

// CreateUser stores a new user and returns it, or ErrEmailTaken /
// ErrUserStoreFull — the same semantics and check order as the in-memory
// store: duplicate email first, then the global user cap, then the insert.
func (s *SQLUserStore) CreateUser(email, passwordHash string) (User, error) {
	var one int
	err := s.db.QueryRow("SELECT 1 FROM users WHERE email = ?", email).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// Email is free; fall through to the cap check.
	case err != nil:
		return User{}, s.wrap("lookup email", err)
	default:
		return User{}, ErrEmailTaken
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return User{}, s.wrap("count users", err)
	}
	if count >= maxUsers {
		return User{}, ErrUserStoreFull
	}

	user := User{ID: ids.New(), Email: email, PasswordHash: passwordHash, Role: instanceRoleFor(count)}
	if _, err := s.db.Exec(
		"INSERT INTO users (id, email, password_hash, role, created_at) VALUES (?, ?, ?, ?, ?)",
		user.ID, user.Email, user.PasswordHash, user.Role, time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		if db.IsUniqueViolation(err) {
			// A concurrent registration raced past the SELECT; the UNIQUE
			// index is the authority.
			return User{}, ErrEmailTaken
		}
		return User{}, s.wrap("insert user", err)
	}

	return user, nil
}

// UserByEmail looks a user up by email. Interface note: UserStore has no
// error return, so a database outage is indistinguishable from an unknown
// email here — login answers 401 invalid_credentials either way. The
// database error is logged; the email value is never logged.
func (s *SQLUserStore) UserByEmail(email string) (User, bool) {
	user, err := scanUser(s.db.QueryRow(
		"SELECT "+userColumns+" FROM users WHERE email = ?", email,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false
	}
	if err != nil {
		s.logger.Printf("auth store: user lookup failed: %v", err)

		return User{}, false
	}

	return user, true
}

// UserByID looks a user up by primary key — the middleware's per-request
// identity load (fresh role, deleted users lose access immediately).
func (s *SQLUserStore) UserByID(id string) (User, bool) {
	user, err := scanUser(s.db.QueryRow(
		"SELECT "+userColumns+" FROM users WHERE id = ?", id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false
	}
	if err != nil {
		s.logger.Printf("auth store: user-by-id lookup failed: %v", err)

		return User{}, false
	}

	return user, true
}

// wrap prefixes storage errors without ever including the email or the
// password hash in the message.
func (s *SQLUserStore) wrap(op string, err error) error {
	return fmt.Errorf("auth store: %s failed: %w", op, err)
}
