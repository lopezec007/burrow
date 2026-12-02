// Command devtool prepares scratch databases for development and the
// browser tests. It only touches a database whose name ends in _dev or _e2e.
//
//	devtool reset DSN [SCHEMA]   drop the Core schema (and with it everything pointing at it)
//	devtool demo DSN [SCHEMA]    migrate Core and add made-up users: Alex (an admin, password "alex"),
//	                             Jordan (a person without a password yet) and Joint (virtual)
//
// SCHEMA is "core" unless given: the browser tests keep one installation per
// browser in the one database, each in a schema of its own.
package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/db"
	"github.com/lopezec007/burrow/internal/portal/store"
)

// schemaRE is what a schema name may be: it goes into SQL as it is.
var schemaRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

func main() {
	if (len(os.Args) != 3 && len(os.Args) != 4) || (os.Args[1] != "reset" && os.Args[1] != "demo") {
		fmt.Fprintln(os.Stderr, "usage: devtool reset|demo DSN [SCHEMA]")
		os.Exit(2)
	}
	schema := "core"
	if len(os.Args) == 4 {
		schema = os.Args[3]
	}
	if !schemaRE.MatchString(schema) {
		fmt.Fprintf(os.Stderr, "devtool: %q is not a schema name (lower-case letters, digits and _)\n", schema)
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], schema); err != nil {
		fmt.Fprintln(os.Stderr, "devtool:", err)
		os.Exit(1)
	}
}

func run(cmd, dsn, schema string) error {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return err
	}
	if name := cfg.ConnConfig.Database; !strings.HasSuffix(name, "_dev") && !strings.HasSuffix(name, "_e2e") {
		return fmt.Errorf("refusing to touch database %q: its name must end in _dev or _e2e", name)
	}
	pool, err := db.Open(ctx, dsn, db.Options{App: "burrow-devtool", SearchPath: schema})
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd {
	case "reset":
		_, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		return err
	default: // demo
		if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema); err != nil {
			return err
		}
		if _, err := core.Migrate(ctx, pool); err != nil {
			return err
		}
		st := store.New(pool)
		if _, err := st.CreateFirstUser(ctx, "Alex", "alex"); err != nil {
			return err
		}
		blue, orange, green := "#4e79a7", "#f28e2b", "#59a14f"
		if _, err := pool.Exec(ctx, `UPDATE Users SET Color = $1 WHERE Name = 'Alex'`, blue); err != nil {
			return err
		}
		if _, err := st.CreateUser(ctx, store.NewUser{Name: "Jordan", Color: &orange}); err != nil {
			return err
		}
		_, err := st.CreateUser(ctx, store.NewUser{Name: "Joint", Color: &green, IsVirtual: true})
		return err
	}
}
