// Package store is the portal's data access layer over the Core schema:
// the users, their passwords and sessions (auth.go, users.go), their
// signed-in phones (devices.go) and the API tokens (tokens.go).
//
// Methods take a context and return ErrNotFound, a *ValidationError (the
// caller sent something wrong; 400) or a *ConflictError (the request is
// well formed but the data forbids it; 409). Anything else is an internal
// error. SQL is unqualified: the pool's search path is the Core schema.
package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store wraps the connection pool.
type Store struct {
	Pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool} }

// ErrNotFound is returned when the addressed row does not exist.
var ErrNotFound = errors.New("not found")

// ValidationError reports a request the caller must fix (HTTP 400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Invalid makes a *ValidationError.
func Invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// ConflictError reports a well-formed request the current data forbids, such
// as a duplicate name or deleting a user an app still refers to (HTTP 409).
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// Conflict makes a *ConflictError.
func Conflict(format string, args ...any) error {
	return &ConflictError{Msg: fmt.Sprintf(format, args...)}
}

// PG error codes the store translates.
const (
	pgForeignKeyViolation = "23503"
	pgUniqueViolation     = "23505"
	pgCheckViolation      = "23514"
	pgStringTooLong       = "22001"
)

// translateErr turns the PostgreSQL errors a caller can cause into
// Validation/Conflict errors that name `what` ("user", "API token"). Other
// errors pass through unchanged.
func translateErr(err error, what string) error {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return err
	}
	switch pe.Code {
	case pgUniqueViolation:
		return Conflict("that %s already exists", what)
	case pgCheckViolation:
		return Invalid("%s breaks the rule %s", what, pe.ConstraintName)
	case pgStringTooLong:
		return Invalid("%s: %s", what, pe.Message)
	}
	return err
}

// utc formats a *_UTC column (a timestamp without zone holding UTC wall
// time) the way the API gives times: RFC 3339 with a Z.
func utc(t time.Time) string { return t.Format("2006-01-02T15:04:05Z") }

func utcPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := utc(*t)
	return &s
}
