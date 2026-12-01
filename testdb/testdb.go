// Package testdb gives tests a database laid out as the real one is: a Core
// schema with the portal's tables, and beside it an empty schema for the
// program under test.
//
// Tests need a PostgreSQL server: the environment variable named in Options
// holds the URL of a database the tests may create schemas in (they skip when
// it is unset), e.g.
//
//	SQUIRREL_TEST_DATABASE_URL=postgres:///squirrel_test?host=/var/run/postgresql go test ./...
//
// Every call to New works in its own throwaway pair of schemas, t_<hex> and
// t_<hex>_core, dropped when the test ends, so tests can run in parallel
// against one database. The pool's search path is "t_<hex>, t_<hex>_core":
// what an app's is in production ("squirrel, core"), under other names. Core
// is already migrated; the app's own migrations are the caller's to run (its
// db.Migrator over the returned pool lands them in t_<hex>).
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/db"
)

// Options say where the test database is and how the program under test
// opens its sessions.
type Options struct {
	// EnvVar names the environment variable holding the database URL; "" means
	// BURROW_TEST_DATABASE_URL.
	EnvVar string
	// App, Loc and Params are passed on to db.Open (see db.Options).
	App    string
	Loc    *time.Location
	Params map[string]string
}

func (o Options) envVar() string {
	if o.EnvVar == "" {
		return "BURROW_TEST_DATABASE_URL"
	}
	return o.EnvVar
}

// URL returns the test database's URL, skipping the test when the
// environment does not give one.
func URL(t testing.TB, o Options) string {
	t.Helper()
	dsn := os.Getenv(o.envVar())
	if dsn == "" {
		t.Skipf("%s is not set; skipping database test", o.envVar())
	}
	return dsn
}

// New returns a pool over a fresh pair of schemas: the first empty, for the
// program under test, the second holding the Core schema.
func New(t testing.TB, o Options) *pgxpool.Pool {
	t.Helper()
	dsn := URL(t, o)
	ctx := context.Background()

	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	schema := "t_" + hex.EncodeToString(b[:])
	coreSchema := schema + "_core"

	admin, err := db.Open(ctx, dsn, db.Options{App: "testdb"})
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	drop := func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+", "+coreSchema+" CASCADE"); err != nil {
			t.Logf("drop schemas %s, %s: %v", schema, coreSchema, err)
		}
		admin.Close()
	}
	for _, name := range []string{schema, coreSchema} {
		if _, err := admin.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
			drop()
			t.Fatalf("create schema %s: %v", name, err)
		}
	}

	// Core is migrated as the portal does it: with its schema alone in the
	// search path.
	corePool, err := db.Open(ctx, dsn, db.Options{App: "testdb", SearchPath: coreSchema})
	if err == nil {
		_, err = core.Migrate(ctx, corePool)
		corePool.Close()
	}
	if err != nil {
		drop()
		t.Fatalf("migrate the Core schema: %v", err)
	}

	pool, err := db.Open(ctx, dsn, db.Options{App: o.App, Loc: o.Loc, Params: o.Params, SearchPath: schema + ", " + coreSchema})
	if err != nil {
		drop()
		t.Fatalf("connect to test schema: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		drop()
	})
	return pool
}

// AddUser adds a user (a person, without a password) to the Core schema and
// returns their id.
func AddUser(t testing.TB, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO Users (Name) VALUES ($1) RETURNING ID`, name).Scan(&id); err != nil {
		t.Fatalf("add user %q: %v", name, err)
	}
	return id
}
