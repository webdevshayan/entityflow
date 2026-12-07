// Package db is the EntityFlow persistence foundation: it opens the
// Turso/libSQL connection described by DATABASE_URL + DATABASE_AUTH_TOKEN
// and applies the embedded SQL migrations idempotently.
//
// URL schemes:
//
//   - libsql:// (Turso), https://, http://, ws://, wss:// — remote libSQL;
//     requires DATABASE_AUTH_TOKEN, passed via the connector option, never
//     as a URL query parameter (the driver rejects tokens in URLs, and a
//     token inside a URL tends to leak into logs and error reports).
//   - file: — local SQLite through the registered pure-Go driver; used for
//     local development and tests. The auth token, if set, is ignored.
//
// Credential rules: no function in this package logs, wraps into errors, or
// string-formats the token, and no error message interpolates the URL.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/tursodatabase/libsql-client-go/libsql"
	_ "modernc.org/sqlite" // file: URLs delegate to a registered sqlite driver
)

// Credential-safe errors: none of them ever interpolate the URL or token.
var (
	ErrNotConfigured     = errors.New("db: DATABASE_URL is not configured")
	ErrAuthTokenRequired = errors.New("db: DATABASE_AUTH_TOKEN is required for remote database URLs (configure it as an environment variable, never inside the URL)")
	ErrUnsupportedScheme = errors.New("db: unsupported DATABASE_URL scheme (use libsql://, https://, http://, ws://, wss://, or file:)")
)

// Config carries the database connection settings. It deliberately has no
// String method so the token can never leak through fmt or logging paths.
type Config struct {
	URL       string
	AuthToken string
}

// ConfigFromEnv reads the two documented environment variables verbatim.
func ConfigFromEnv() Config {
	return Config{
		URL:       os.Getenv("DATABASE_URL"),
		AuthToken: os.Getenv("DATABASE_AUTH_TOKEN"),
	}
}

// supportedSchemes mirrors the libsql driver's own scheme set; anything
// else (for example a leftover postgresql:// URL) must fail loudly here
// rather than behave mysteriously at first query.
var supportedSchemes = map[string]bool{
	"libsql": true,
	"https":  true,
	"http":   true,
	"ws":     true,
	"wss":    true,
	"file":   true,
}

// Open builds a database/sql handle from cfg. The auth token rides the
// connector option — never the URL — so it cannot end up in DSN strings,
// logs, or error messages.
func Open(cfg Config) (*sql.DB, error) {
	if cfg.URL == "" {
		return nil, ErrNotConfigured
	}

	u, err := url.Parse(cfg.URL)
	if err != nil || !supportedSchemes[u.Scheme] {
		// A URL that cannot be parsed is by definition an unsupported scheme;
		// both cases answer with the same credential-safe error.
		return nil, ErrUnsupportedScheme
	}
	if u.Scheme != "file" && cfg.AuthToken == "" {
		return nil, ErrAuthTokenRequired
	}

	var opts []libsql.Option
	if cfg.AuthToken != "" {
		opts = append(opts, libsql.WithAuthToken(cfg.AuthToken))
	}

	connector, err := libsql.NewConnector(cfg.URL, opts...)
	if err != nil {
		// Connector errors never contain the token; never wrap them with cfg.
		return nil, fmt.Errorf("db: open failed: %w", err)
	}

	return sql.OpenDB(connector), nil
}
