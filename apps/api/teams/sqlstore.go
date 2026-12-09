package teams

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// SQLStore persists teams and memberships in the configured libSQL database
// (Turso in production, a local SQLite file through the same driver in
// development). Parameterized SQL only — no value ever reaches a statement
// by string composition. Member emails are joined from users so the display
// payload stays consistent with the identity source.
type SQLStore struct {
	db     *sql.DB
	logger *log.Logger
}

// NewSQLStore returns a store ready to use against a migrated database.
func NewSQLStore(database *sql.DB, logger *log.Logger) *SQLStore {
	if logger == nil {
		logger = log.Default()
	}

	return &SQLStore{db: database, logger: logger}
}

// CreateTeam inserts the team and its owner membership in one transaction:
// a team without its owner row is never observable.
func (s *SQLStore) CreateTeam(team Team) (Team, error) {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM teams WHERE created_by = ?", team.CreatedBy).Scan(&count); err != nil {
		return Team{}, s.wrap("count owned teams", err)
	}
	if count >= maxTeamsPerOwner {
		return Team{}, errors.New("team limit reached")
	}

	team.ID = ids.New()
	team.CreatedAt = time.Now().UTC()

	tx, err := s.db.Begin()
	if err != nil {
		return Team{}, s.wrap("begin create team", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.Exec(
		"INSERT INTO teams (id, name, created_by, created_at) VALUES (?, ?, ?, ?)",
		team.ID, team.Name, team.CreatedBy, teamTimeString(team.CreatedAt),
	); err != nil {
		return Team{}, s.wrap("insert team", err)
	}
	if _, err := tx.Exec(
		"INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)",
		team.ID, team.CreatedBy, auth.RoleOwner, teamTimeString(team.CreatedAt),
	); err != nil {
		return Team{}, s.wrap("insert owner membership", err)
	}
	if err := tx.Commit(); err != nil {
		return Team{}, s.wrap("commit create team", err)
	}
	committed = true

	return team, nil
}

// DeleteTeam removes the team and its memberships in one transaction.
func (s *SQLStore) DeleteTeam(teamID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return s.wrap("begin delete team", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	res, err := tx.Exec("DELETE FROM teams WHERE id = ?", teamID)
	if err != nil {
		return s.wrap("delete team", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec("DELETE FROM team_members WHERE team_id = ?", teamID); err != nil {
		return s.wrap("delete memberships", err)
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("commit delete team", err)
	}
	committed = true

	return nil
}

// TeamByID returns one team; unknown ids are the same miss everywhere.
func (s *SQLStore) TeamByID(teamID string) (Team, bool) {
	var team Team
	var createdAt string
	err := s.db.QueryRow(
		"SELECT id, name, created_by, created_at FROM teams WHERE id = ?", teamID,
	).Scan(&team.ID, &team.Name, &team.CreatedBy, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, false
	}
	if err != nil {
		s.logger.Printf("teams store: team lookup failed: %v", err)

		return Team{}, false
	}
	team.CreatedAt = parseTimeOr(createdAt)

	return team, true
}

// TeamsForUser lists the teams the user belongs to, with their role in each.
func (s *SQLStore) TeamsForUser(userID string) ([]Membership, error) {
	rows, err := s.db.Query(
		"SELECT tm.team_id, t.name, tm.role, tm.created_at FROM team_members tm "+
			"JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = ? ORDER BY tm.created_at",
		userID,
	)
	if err != nil {
		return nil, s.wrap("list memberships", err)
	}
	defer func() { _ = rows.Close() }()

	out := []Membership{}
	for rows.Next() {
		var m Membership
		var createdAt string
		if err := rows.Scan(&m.TeamID, &m.TeamName, &m.Role, &createdAt); err != nil {
			return nil, s.wrap("scan membership", err)
		}
		m.CreatedAt = parseTimeOr(createdAt)
		out = append(out, m)
	}

	return out, rows.Err()
}

// Members lists the team's members with their display emails.
func (s *SQLStore) Members(teamID string) ([]Member, error) {
	rows, err := s.db.Query(
		"SELECT tm.team_id, tm.user_id, u.email, tm.role, tm.created_at "+
			"FROM team_members tm JOIN users u ON u.id = tm.user_id "+
			"WHERE tm.team_id = ? ORDER BY tm.created_at, tm.user_id",
		teamID,
	)
	if err != nil {
		return nil, s.wrap("list members", err)
	}
	defer func() { _ = rows.Close() }()

	out := []Member{}
	for rows.Next() {
		var m Member
		var createdAt string
		if err := rows.Scan(&m.TeamID, &m.UserID, &m.Email, &m.Role, &createdAt); err != nil {
			return nil, s.wrap("scan member", err)
		}
		m.CreatedAt = parseTimeOr(createdAt)
		out = append(out, m)
	}

	return out, rows.Err()
}

// MemberRole returns the user's role inside the team.
func (s *SQLStore) MemberRole(teamID, userID string) (string, bool) {
	var role string
	err := s.db.QueryRow(
		"SELECT role FROM team_members WHERE team_id = ? AND user_id = ?", teamID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		s.logger.Printf("teams store: member role lookup failed: %v", err)

		return "", false
	}

	return role, true
}

// AddMember inserts one membership; an existing membership is an error.
func (s *SQLStore) AddMember(teamID, userID, role string) error {
	res, err := s.db.Exec(
		"INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)",
		teamID, userID, role, nowUTCString(),
	)
	if err != nil {
		if db.IsUniqueViolation(err) {
			return ErrMemberExists
		}

		return s.wrap("insert member", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}

	return nil
}

// UpdateMemberRole changes one membership's role. The owner row is
// immutable: the WHERE clause excludes it, so an attempt touches nothing and
// the store reports ErrLastOwner — the authority behind the handler wall.
func (s *SQLStore) UpdateMemberRole(teamID, userID, role string) error {
	res, err := s.db.Exec(
		"UPDATE team_members SET role = ? WHERE team_id = ? AND user_id = ? AND role != ?",
		role, teamID, userID, auth.RoleOwner,
	)
	if err != nil {
		return s.wrap("update member role", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		if _, known := s.MemberRole(teamID, userID); !known {
			return ErrNoMember
		}

		return ErrLastOwner
	}

	return nil
}

// RemoveMember deletes one membership. The owner row is excluded by the
// WHERE clause, so removing an owner reports ErrLastOwner.
func (s *SQLStore) RemoveMember(teamID, userID string) error {
	res, err := s.db.Exec(
		"DELETE FROM team_members WHERE team_id = ? AND user_id = ? AND role != ?",
		teamID, userID, auth.RoleOwner,
	)
	if err != nil {
		return s.wrap("remove member", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		if _, known := s.MemberRole(teamID, userID); !known {
			return ErrNoMember
		}

		return ErrLastOwner
	}

	return nil
}

// OwnedTeamCount returns how many teams the user created.
func (s *SQLStore) OwnedTeamCount(userID string) (int, error) {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM teams WHERE created_by = ?", userID).Scan(&count); err != nil {
		return 0, s.wrap("count owned teams", err)
	}

	return count, nil
}

// wrap prefixes storage errors without ever including user material.
func (s *SQLStore) wrap(op string, err error) error {
	return fmt.Errorf("teams store: %s failed: %w", op, err)
}

// parseTimeOr reads the store's RFC3339Nano timestamps; an unparsable value
// becomes the zero time instead of failing the whole listing.
func parseTimeOr(raw string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}

	return t
}

// fixedTimeLayout writes UTC timestamps with a fixed-width nanosecond
// fraction so lexicographic order equals chronological order — the property
// the member-listing ORDER BY created_at needs.
const fixedTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// nowUTCString is the one serialization the teams store writes.
func nowUTCString() string {
	return time.Now().UTC().Format(fixedTimeLayout)
}

// teamTimeString formats an explicit timestamp in the same layout.
func teamTimeString(t time.Time) string {
	return t.UTC().Format(fixedTimeLayout)
}
