// Package core is the Core schema: the tables the portal keeps for every app
// behind it (users, their sessions, API tokens), as migrations, and the part
// of them an app may read.
//
// The portal applies the migrations when it starts (Migrate) and is the only
// program that writes to the schema. An app's database role sees Users, and
// of it only the columns of User: no password hashes, sessions or tokens. Apps
// reach it through their search path ("squirrel, core"), so the readers here
// say just Users, and work the same in a test's throwaway schemas.
package core

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/db"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migrationLock is the advisory lock that keeps two starting processes from
// migrating Core at once ("BRRW" in ASCII).
const migrationLock = 0x42525257

// Migrator returns the Core schema's migrations, for a caller that wants a
// step in front of them (the portal backs the schema up first: set Before).
func Migrator() db.Migrator {
	return db.Migrator{FS: migrationFS, Dir: "migrations", App: "burrow", LockKey: migrationLock}
}

// Migrate brings the Core schema up to date in the schema the pool's
// sessions create things in (the first of their search path: Core for the
// portal, a throwaway one in tests), and returns the names of the migrations
// it applied.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	return Migrator().Run(ctx, pool)
}

// User is a user as an app may see one.
type User struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Color *string `json:"color"` // "#rrggbb"; nil = an automatic colour
	// IsVirtual marks an owner that is not a person and cannot log in.
	IsVirtual bool `json:"is_virtual"`
	IsAdmin   bool `json:"is_admin"`
}

// ErrNoUser is what UserByID and UserByName return when there is no such user.
var ErrNoUser = errors.New("no such user")

// Querier is what the readers need of a connection: a pool, a connection and
// a transaction all have it.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var (
	_ Querier = (*pgxpool.Pool)(nil)
	_ Querier = (pgx.Tx)(nil)
	_ Querier = (*pgx.Conn)(nil)
)

// Only these columns: an app's role has no right to the others, and a
// SELECT * would be refused.
const userColumns = `ID, Name, Color, Is_Virtual, Is_Admin`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Color, &u.IsVirtual, &u.IsAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoUser
	}
	return u, err
}

// Users lists every user, virtual ones included, by name.
func Users(ctx context.Context, q Querier) ([]User, error) {
	rows, err := q.Query(ctx, `SELECT `+userColumns+` FROM Users ORDER BY lower(Name), ID`)
	if err != nil {
		return nil, err
	}
	users, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scanUser(r) })
	if err != nil {
		return nil, err
	}
	if users == nil {
		users = []User{}
	}
	return users, nil
}

// UserByID returns the user with this id, or ErrNoUser.
func UserByID(ctx context.Context, q Querier, id int64) (User, error) {
	return scanUser(q.QueryRow(ctx, `SELECT `+userColumns+` FROM Users WHERE ID = $1`, id))
}

// UserByName returns the user with this name, or ErrNoUser. Case is ignored
// unless two users differ by it alone, in which case the exact one wins.
func UserByName(ctx context.Context, q Querier, name string) (User, error) {
	return scanUser(q.QueryRow(ctx, `
		SELECT `+userColumns+` FROM Users
		 WHERE lower(Name) = lower($1)
		 ORDER BY (Name = $1) DESC, ID
		 LIMIT 1`, name))
}
