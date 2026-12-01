// Package db opens the PostgreSQL connection pool and applies a schema's
// migrations. It is what the portal and every app behind it share, so that
// they treat the one database the same way.
//
// The database holds a schema per program: Core for the portal, and one named
// after each app. A program connects with a search path of its own schema and
// then Core ("squirrel, core"), so its SQL stays unqualified: CREATE TABLE
// lands in its own schema, and FROM Users finds Core's.
//
// Migrations are the numbered .sql files of a directory, applied in order,
// each in its own transaction, and recorded in the Schema_Migrations table of
// the schema they were applied to (the first of the search path:
// current_schema()). Every migration not recorded there is applied, so numbers
// may have gaps (work on two branches that each took a number) and one that
// arrives later with a lower number is still applied; a recorded version the
// build does not have stops it.
// A released migration is never edited: schema changes are new files.
// Before a schema already in use is migrated the service dumps it to a file
// (Migrator.Before and backup.go).
package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options are what a program says about its sessions when it connects.
type Options struct {
	// App is the application_name the sessions carry (pg_stat_activity).
	App string
	// Loc is the sessions' time zone, so timestamptz columns (the *_LPT ones)
	// read and write as local prevailing time; nil leaves the server's.
	Loc *time.Location
	// SearchPath replaces the sessions' search_path ("squirrel, core"); ""
	// leaves it.
	SearchPath string
	// Params are further run-time parameters, e.g. {"jit": "off"}. One the
	// connection string already sets is left as the string has it.
	Params map[string]string
}

// Open connects to the database at dsn (a postgres:// URL or a key=value
// connection string) and checks that it answers.
func Open(ctx context.Context, dsn string, o Options) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	rp := cfg.ConnConfig.RuntimeParams
	if rp == nil {
		rp = map[string]string{}
		cfg.ConnConfig.RuntimeParams = rp
	}
	for k, v := range o.Params {
		if _, ok := rp[k]; !ok {
			rp[k] = v
		}
	}
	if o.App != "" {
		rp["application_name"] = o.App
	}
	if o.Loc != nil {
		rp["timezone"] = o.Loc.String()
	}
	if o.SearchPath != "" {
		rp["search_path"] = o.SearchPath
	}
	if cfg.MaxConns < 4 {
		cfg.MaxConns = 8
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Migrator applies the migrations of one program to its schema.
type Migrator struct {
	// FS holds the migrations as Dir/NNNN_name.sql (an embed.FS, usually).
	FS fs.FS
	// Dir is the directory within FS; "" means "migrations".
	Dir string
	// App names the program in messages ("install a newer squirrel").
	App string
	// LockKey is the advisory lock that keeps two starting processes from
	// migrating the same schema at once; each program has its own.
	LockKey int64
	// Before, when not nil, runs before a schema that is already in use
	// (version current > 0) is migrated, and an error from it stops the
	// migration with the schema untouched. Services use it to back the schema
	// up (see Backup). It is not called for a new, empty schema or when there
	// is nothing to apply.
	Before func(ctx context.Context, current, target int) error
}

type migration struct {
	version int
	name    string
	sql     string
}

func (m Migrator) dir() string {
	if m.Dir == "" {
		return "migrations"
	}
	return m.Dir
}

func (m Migrator) app() string {
	if m.App == "" {
		return "version of this program"
	}
	return m.App
}

func (m Migrator) load() ([]migration, error) {
	if m.FS == nil {
		return nil, errors.New("migrations: no file system given")
	}
	entries, err := fs.ReadDir(m.FS, m.dir())
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		num, _, ok := strings.Cut(name, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil {
			return nil, fmt.Errorf("migration %q: name must start with a number and an underscore", name)
		}
		body, err := fs.ReadFile(m.FS, path.Join(m.dir(), name))
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, mg := range out {
		if mg.version < 1 {
			return nil, fmt.Errorf("migration %q: versions start at 1", mg.name)
		}
		if i > 0 && out[i-1].version == mg.version {
			return nil, fmt.Errorf("migrations %q and %q have the same version %d", out[i-1].name, mg.name, mg.version)
		}
	}
	return out, nil
}

// Run brings the schema up to date and returns the names of the migrations it
// applied (none when already current).
//
// The schema is the one the pool's sessions create things in: the first of
// their search path. Its Schema_Migrations table is always addressed with
// that schema's name: an unqualified name would, in a schema that has none
// yet, find the one of a schema further down the search path (Core's).
func (m Migrator) Run(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	migs, err := m.load()
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, m.LockKey); err != nil {
		return nil, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, m.LockKey)

	var schema *string
	if err := conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return nil, err
	}
	if schema == nil {
		return nil, errors.New("no schema of the search path exists: create the schema first (the install script does)")
	}
	table := pgx.Identifier{*schema, "schema_migrations"}.Sanitize()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS `+table+` (
		    Version     int          NOT NULL,
		    Name        varchar(127) NOT NULL,
		    Applied_UTC timestamp(0) NOT NULL DEFAULT (now() AT TIME ZONE 'UTC'),
		    CONSTRAINT PK_Schema_Migrations PRIMARY KEY (Version)
		)`); err != nil {
		return nil, fmt.Errorf("create Schema_Migrations: %w", err)
	}

	var done []int
	if err := conn.QueryRow(ctx, `SELECT COALESCE(array_agg(Version ORDER BY Version), '{}') FROM `+table).Scan(&done); err != nil {
		return nil, err
	}
	known := map[int]bool{}
	for _, mg := range migs {
		known[mg.version] = true
	}
	current, target := 0, 0
	if len(done) > 0 {
		current = done[len(done)-1]
	}
	if len(migs) > 0 {
		target = migs[len(migs)-1].version
	}
	applied := map[int]bool{}
	for _, v := range done {
		if !known[v] {
			return nil, fmt.Errorf("schema %s has migration %d, which this build does not know (it knows up to %d); install a newer %s", *schema, v, target, m.app())
		}
		applied[v] = true
	}
	var pending []migration
	for _, mg := range migs {
		if !applied[mg.version] {
			pending = append(pending, mg)
		}
	}

	if m.Before != nil && len(done) > 0 && len(pending) > 0 {
		if err := m.Before(ctx, current, target); err != nil {
			return nil, err
		}
	}

	var names []string
	for _, mg := range pending {
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			// The simple protocol lets one Exec carry a whole multi-statement file.
			if _, err := tx.Conn().PgConn().Exec(ctx, mg.sql).ReadAll(); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO `+table+` (Version, Name) VALUES ($1, $2)`, mg.version, mg.name)
			return err
		})
		if err != nil {
			return names, fmt.Errorf("migration %s: %w", mg.name, err)
		}
		names = append(names, mg.name)
	}
	return names, nil
}
