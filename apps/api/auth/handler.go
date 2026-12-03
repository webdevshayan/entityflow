// Package auth implements registration, login, and the JWT middleware that
// guards every non-public /api route.
package auth

import (
	"net/http"
)

// authHandler carries the dependencies shared by the auth endpoints.
type authHandler struct {
	store  UserStore
	secret string
}

// NewAuthHandler mounts the public auth routes: POST /api/auth/register and
// POST /api/auth/login.
func NewAuthHandler(store UserStore, secret string) http.Handler {
	h := &authHandler{store: store, secret: secret}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/register", h.handleRegister)
	mux.HandleFunc("POST /api/auth/login", h.handleLogin)

	return mux
}
