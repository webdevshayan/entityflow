package auth

import (
	"errors"
	"sync"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Role names shared by the global user role and the per-team membership
// role. The privilege order is owner > admin > member > viewer; RoleRank
// maps each role to a rank so comparisons stay a single integer compare.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleViewer = "viewer"
)

// roleRank orders the roles; higher wins.
var roleRank = map[string]int{
	RoleViewer: 1,
	RoleMember: 2,
	RoleAdmin:  3,
	RoleOwner:  4,
}

// ValidRole reports whether s names one of the four roles.
func ValidRole(s string) bool {
	_, ok := roleRank[s]

	return ok
}

// RoleAtLeast reports whether role carries at least floor privilege or
// higher. An unknown role never passes (fail closed).
func RoleAtLeast(role, floor string) bool {
	return roleRank[role] >= roleRank[floor]
}

// User is the persisted identity record. PasswordHash is bcrypt only —
// plaintext never reaches this struct. Role is the global instance role;
// team-scoped roles live in the teams store.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	Role         string
}

// UserStore persists users. The libSQL implementation is SQLUserStore in
// sqlstore.go; tests and token-less local development use the in-memory one.
// CreateUser assigns roles by registration order: the first user on an
// instance becomes its owner, everyone after is a member.
type UserStore interface {
	CreateUser(email, passwordHash string) (User, error)
	UserByEmail(email string) (User, bool)
	UserByID(id string) (User, bool)
}

// ErrEmailTaken is returned by CreateUser when the email already exists.
var ErrEmailTaken = errors.New("email taken")

// ErrUserStoreFull is returned by CreateUser when the store hits maxUsers.
// Registration is unauthenticated input, so the store must not grow without
// bound — the handler answers a generic 500 (no enumeration signal).
var ErrUserStoreFull = errors.New("user store full")

// maxUsers bounds the in-memory user store so unauthenticated registration
// cannot exhaust process memory.
const maxUsers = 10000

// InMemoryUserStore is a process-local store guarded by a mutex. Data is
// lost on restart — acceptable until the Postgres store lands.
type InMemoryUserStore struct {
	mu      sync.Mutex
	byEmail map[string]User
	byID    map[string]User
}

// NewInMemoryUserStore returns an empty, ready-to-use store.
func NewInMemoryUserStore() *InMemoryUserStore {
	return &InMemoryUserStore{byEmail: map[string]User{}, byID: map[string]User{}}
}

// CreateUser stores a new user and returns it, or ErrEmailTaken /
// ErrUserStoreFull. The first user becomes the instance owner; the rest are
// members. Duplicate registrations keep their original row (the anti-
// enumeration contract: the handler absorbs the error silently).
func (s *InMemoryUserStore) CreateUser(email, passwordHash string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.byEmail[email]; exists {
		return User{}, ErrEmailTaken
	}
	if len(s.byEmail) >= maxUsers {
		return User{}, ErrUserStoreFull
	}

	role := RoleMember
	if len(s.byEmail) == 0 {
		role = RoleOwner
	}
	user := User{ID: ids.New(), Email: email, PasswordHash: passwordHash, Role: role}
	s.byEmail[email] = user
	s.byID[user.ID] = user

	return user, nil
}

// UserByEmail looks a user up by email.
func (s *InMemoryUserStore) UserByEmail(email string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, found := s.byEmail[email]

	return user, found
}

// UserByID looks a user up by id — the middleware's per-request identity
// load, so deleted users lose access immediately and role changes apply to
// live tokens.
func (s *InMemoryUserStore) UserByID(id string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, found := s.byID[id]

	return user, found
}

// AddUser inserts a fully-formed record, bypassing registration. Test and
// operations seam: registration cannot mint owners-on-demand or global
// viewers (it assigns owner/member by order), so seeding those roles goes
// through here. The in-memory store only — production users come from
// CreateUser or the database.
func (s *InMemoryUserStore) AddUser(user User) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if user.ID == "" || user.Email == "" {
		return errors.New("auth store: seeded user needs id and email")
	}
	if !ValidRole(user.Role) {
		return errors.New("auth store: seeded user role is not a known role")
	}
	if _, exists := s.byEmail[user.Email]; exists {
		return ErrEmailTaken
	}
	if len(s.byEmail) >= maxUsers {
		return ErrUserStoreFull
	}

	s.byEmail[user.Email] = user
	s.byID[user.ID] = user

	return nil
}
