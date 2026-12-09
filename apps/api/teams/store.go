// Package teams implements workspaces over the registered users: every team
// has an owner and its members carry one of the shared roles (owner, admin,
// member, viewer). Permission walls live in the handler — the store is a
// plain persistence of team state, while the HTTP layer decides who may
// invite, promote, demote, remove, or delete. All endpoints sit behind
// auth.RequireAuth (mount order in NewMux), so a handler always has a
// verified identity to authorize against.
package teams

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Team is one workspace. CreatedBy is the owning user's id.
type Team struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Member is one team membership; Email is denormalized from the users store
// for display. Role is the team-scoped role, one of the auth.Role* values.
type Member struct {
	TeamID    string    `json:"team_id"`
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Membership is one user's view of a team they belong to.
type Membership struct {
	TeamID    string    `json:"team_id"`
	TeamName  string    `json:"team_name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Store errors shared by both implementations. Unknown team and unknown
// membership are the same error so ids stay non-enumerable.
var (
	ErrNotFound      = errors.New("team not found")
	ErrMemberExists  = errors.New("user is already a member of the team")
	ErrNoMember      = errors.New("membership not found")
	ErrLastOwner     = errors.New("cannot demote or remove the team owner")
	ErrTeamNameTaken = errors.New("team name taken")
)

// maxTeamsPerOwner bounds one user's owned teams so authenticated-but-
// hostile members cannot grow the store without bound.
const maxTeamsPerOwner = 100

// Store persists teams and memberships. Implementations: InMemoryStore
// (tests, token-less local dev) and SQLStore (libSQL/Turso).
type Store interface {
	CreateTeam(team Team) (Team, error)
	DeleteTeam(teamID string) error
	TeamByID(teamID string) (Team, bool)
	TeamsForUser(userID string) ([]Membership, error)
	Members(teamID string) ([]Member, error)
	MemberRole(teamID, userID string) (string, bool)
	AddMember(teamID, userID, role string) error
	UpdateMemberRole(teamID, userID, role string) error
	RemoveMember(teamID, userID string) error
	OwnedTeamCount(userID string) (int, error)
}

// InMemoryStore is a process-local team store guarded by one mutex.
type InMemoryStore struct {
	mu      sync.Mutex
	teams   map[string]Team
	members map[string][]Member // teamID -> members
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{teams: map[string]Team{}, members: map[string][]Member{}}
}

// CreateTeam stores the team and inserts its creator as the owner role.
func (s *InMemoryStore) CreateTeam(team Team) (Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if team.Name == "" {
		return Team{}, errors.New("team name required")
	}

	count := 0
	for _, t := range s.teams {
		if t.CreatedBy == team.CreatedBy {
			count++
		}
	}
	if count >= maxTeamsPerOwner {
		return Team{}, errors.New("team limit reached")
	}

	team.ID = ids.New()
	team.CreatedAt = time.Now().UTC()
	s.teams[team.ID] = team
	s.members[team.ID] = []Member{{
		TeamID: team.ID, UserID: team.CreatedBy, Role: auth.RoleOwner, CreatedAt: team.CreatedAt,
	}}

	return team, nil
}

// DeleteTeam removes the team and its memberships.
func (s *InMemoryStore) DeleteTeam(teamID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.teams[teamID]; !ok {
		return ErrNotFound
	}
	delete(s.teams, teamID)
	delete(s.members, teamID)

	return nil
}

// TeamByID returns one team; unknown ids are the same miss everywhere.
func (s *InMemoryStore) TeamByID(teamID string) (Team, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	team, ok := s.teams[teamID]

	return team, ok
}

// TeamsForUser lists the teams the user belongs to, with their role in each.
func (s *InMemoryStore) TeamsForUser(userID string) ([]Membership, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []Membership{}
	for teamID, members := range s.members {
		for _, m := range members {
			if m.UserID != userID {
				continue
			}
			team, ok := s.teams[teamID]
			if !ok {
				continue
			}
			out = append(out, Membership{
				TeamID: teamID, TeamName: team.Name, Role: m.Role, CreatedAt: m.CreatedAt,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })

	return out, nil
}

// Members lists the team's members with their display emails.
func (s *InMemoryStore) Members(teamID string) ([]Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.teams[teamID]; !ok {
		return nil, ErrNotFound
	}

	out := make([]Member, len(s.members[teamID]))
	copy(out, s.members[teamID])
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].UserID < out[j].UserID
		}

		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})

	return out, nil
}

// MemberRole returns the user's role inside the team.
func (s *InMemoryStore) MemberRole(teamID, userID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, m := range s.members[teamID] {
		if m.UserID == userID {
			return m.Role, true
		}
	}

	return "", false
}

// AddMember inserts one membership; an existing membership is an error.
func (s *InMemoryStore) AddMember(teamID, userID, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.teams[teamID]; !ok {
		return ErrNotFound
	}
	for _, m := range s.members[teamID] {
		if m.UserID == userID {
			return ErrMemberExists
		}
	}

	s.members[teamID] = append(s.members[teamID], Member{
		TeamID: teamID, UserID: userID, Role: role, CreatedAt: time.Now().UTC(),
	})

	return nil
}

// UpdateMemberRole changes one membership's role. The owner role row is
// immutable here: the handler refuses to demote the owner before the store
// is reached, and the store double-checks as the authority.
func (s *InMemoryStore) UpdateMemberRole(teamID, userID, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	members, ok := s.members[teamID]
	if !ok {
		return ErrNotFound
	}
	for i := range members {
		if members[i].UserID == userID {
			if members[i].Role == auth.RoleOwner {
				return ErrLastOwner
			}
			members[i].Role = role

			return nil
		}
	}

	return ErrNoMember
}

// RemoveMember deletes one membership. The owner cannot be removed; that is
// the store-level authority behind the handler's wall.
func (s *InMemoryStore) RemoveMember(teamID, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	members, ok := s.members[teamID]
	if !ok {
		return ErrNotFound
	}
	for i := range members {
		if members[i].UserID == userID {
			if members[i].Role == auth.RoleOwner {
				return ErrLastOwner
			}
			s.members[teamID] = append(members[:i], members[i+1:]...)

			return nil
		}
	}

	return ErrNoMember
}

// OwnedTeamCount returns how many teams the user created — the create-team
// quota input.
func (s *InMemoryStore) OwnedTeamCount(userID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for _, t := range s.teams {
		if t.CreatedBy == userID {
			count++
		}
	}

	return count, nil
}
