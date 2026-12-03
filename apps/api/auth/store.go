package auth

import (
	"errors"
	"sync"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// User is the persisted identity record. PasswordHash is bcrypt only —
// plaintext never reaches this struct.
type User struct {
	ID           string
	Email        string
	PasswordHash string
}

// UserStore persists users. The Postgres (pgx) implementation lands with the
// persistence work; tests and the current deployment use the in-memory one.
type UserStore interface {
	CreateUser(email, passwordHash string) (User, error)
	UserByEmail(email string) (User, bool)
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
}

// NewInMemoryUserStore returns an empty, ready-to-use store.
func NewInMemoryUserStore() *InMemoryUserStore {
	return &InMemoryUserStore{byEmail: map[string]User{}}
}

// CreateUser stores a new user and returns it, or ErrEmailTaken / ErrUserStoreFull.
func (s *InMemoryUserStore) CreateUser(email, passwordHash string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.byEmail[email]; exists {
		return User{}, ErrEmailTaken
	}
	if len(s.byEmail) >= maxUsers {
		return User{}, ErrUserStoreFull
	}

	user := User{ID: ids.New(), Email: email, PasswordHash: passwordHash}
	s.byEmail[email] = user

	return user, nil
}

// UserByEmail looks a user up by email.
func (s *InMemoryUserStore) UserByEmail(email string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, found := s.byEmail[email]

	return user, found
}
