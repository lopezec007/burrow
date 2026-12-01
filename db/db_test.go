package db_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/db"
	"github.com/lopezec007/burrow/testdb"
)

func migrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, sql := range files {
		fsys["migrations/"+name] = &fstest.MapFile{Data: []byte(sql)}
	}
	return fsys
}

// schemas returns the two schemas of a testdb pool: the app's and Core's.
func schemas(t *testing.T, pool *pgxpool.Pool) (app, core string) {
	t.Helper()
	var all []string
	if err := pool.QueryRow(context.Background(), `SELECT current_schemas(false)`).Scan(&all); err != nil || len(all) != 2 {
		t.Fatalf("current_schemas = %v, %v", all, err)
	}
	return all[0], all[1]
}

func TestOpenOptions(t *testing.T) {
	dsn := testdb.URL(t, testdb.Options{})
	ctx := context.Background()
	loc, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(ctx, dsn, db.Options{App: "kit-test", Loc: loc, SearchPath: "pg_catalog", Params: map[string]string{"jit": "off"}})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var app, tz, path, jit string
	if err := pool.QueryRow(ctx, `SELECT current_setting('application_name'), current_setting('timezone'), current_setting('search_path'), current_setting('jit')`).Scan(&app, &tz, &path, &jit); err != nil {
		t.Fatal(err)
	}
	if app != "kit-test" || tz != "America/Denver" || path != "pg_catalog" || jit != "off" {
		t.Errorf("session: application_name %q, timezone %q, search_path %q, jit %q", app, tz, path, jit)
	}

	// The connection string's own parameter wins over Params.
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	own, err := db.Open(ctx, dsn+sep+"jit=on", db.Options{Params: map[string]string{"jit": "off"}})
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	if err := own.QueryRow(ctx, `SELECT current_setting('jit')`).Scan(&jit); err != nil || jit != "on" {
		t.Errorf("jit = %q, %v; want the connection string's on", jit, err)
	}

	if _, err := db.Open(ctx, "postgres://%zz", db.Options{}); err == nil {
		t.Error("a URL that does not parse should fail")
	}
}

func TestMigratorRun(t *testing.T) {
	pool := testdb.New(t, testdb.Options{})
	ctx := context.Background()
	app, core := schemas(t, pool)

	m := db.Migrator{
		FS: migrations(map[string]string{
			"0001_things.sql": "CREATE TABLE Things (ID serial PRIMARY KEY, Owner_ID smallint REFERENCES Users (ID));\nCREATE INDEX IX_Things_Owner_ID ON Things (Owner_ID);",
			"0003_more.sql":   "ALTER TABLE Things ADD COLUMN Name text;",
			"README.md":       "not a migration",
		}),
		App:     "kit-test",
		LockKey: 0x4b495431,
	}
	hookCalls := 0
	m.Before = func(ctx context.Context, current, target int) error { hookCalls++; return nil }

	applied, err := m.Run(ctx, pool)
	if err != nil || !reflect.DeepEqual(applied, []string{"0001_things.sql", "0003_more.sql"}) {
		t.Fatalf("first run: %v, %v", applied, err)
	}
	if hookCalls != 0 {
		t.Errorf("the hook ran for a new, empty schema")
	}

	// Everything landed in the app's schema, Schema_Migrations included; Core
	// has its own, with its own version 1, which did not stand in the way.
	where := func(table string) []string {
		t.Helper()
		var out []string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(array_agg(table_schema::text ORDER BY table_schema), '{}') FROM information_schema.tables WHERE table_name = $1 AND table_schema = ANY($2)`, table, []string{app, core}).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := where("things"); !reflect.DeepEqual(got, []string{app}) {
		t.Errorf("Things is in %v, want %s", got, app)
	}
	if got := where("schema_migrations"); !reflect.DeepEqual(got, []string{app, core}) {
		t.Errorf("Schema_Migrations is in %v, want one each in %s and %s", got, app, core)
	}
	var coreVersions, appVersions []int
	if err := pool.QueryRow(ctx, `SELECT array_agg(Version ORDER BY Version) FROM `+core+`.Schema_Migrations`).Scan(&coreVersions); err != nil || len(coreVersions) == 0 || coreVersions[0] != 1 {
		t.Fatalf("Core's migrations: %v, %v", coreVersions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT array_agg(Version ORDER BY Version) FROM Schema_Migrations`).Scan(&appVersions); err != nil || !reflect.DeepEqual(appVersions, []int{1, 3}) {
		t.Fatalf("the app's migrations: %v, %v", appVersions, err)
	}
	// The foreign key found Core's Users through the search path.
	uid := testdb.AddUser(t, pool, "Owner")
	if _, err := pool.Exec(ctx, `INSERT INTO Things (Owner_ID, Name) VALUES ($1, 'x')`, uid); err != nil {
		t.Fatalf("a row pointing at a Core user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO Things (Owner_ID) VALUES ($1)`, uid+100); err == nil {
		t.Error("a row pointing at no user was accepted")
	}

	// Up to date: nothing applied, no hook.
	if applied, err := m.Run(ctx, pool); err != nil || len(applied) != 0 || hookCalls != 0 {
		t.Fatalf("up to date: applied %v, err %v, hook called %d times", applied, err, hookCalls)
	}

	// A migration that arrives later with a lower number is still applied,
	// after the hook, which is told the versions before and after.
	m.FS = migrations(map[string]string{
		"0001_things.sql": "SELECT 1/0;", // recorded: never run again
		"0002_late.sql":   "ALTER TABLE Things ADD COLUMN Late bool;",
		"0003_more.sql":   "SELECT 1/0;",
		"0005_last.sql":   "ALTER TABLE Things ADD COLUMN Last bool;",
	})
	m.Before = func(ctx context.Context, current, target int) error {
		hookCalls++
		if current != 3 || target != 5 {
			t.Errorf("hook got current=%d target=%d, want 3 5", current, target)
		}
		return errors.New("no backup")
	}
	if _, err := m.Run(ctx, pool); err == nil || !strings.Contains(err.Error(), "no backup") || hookCalls != 1 {
		t.Fatalf("a failing hook must stop the migration: err %v, called %d", err, hookCalls)
	}
	if err := pool.QueryRow(ctx, `SELECT array_agg(Version ORDER BY Version) FROM Schema_Migrations`).Scan(&appVersions); err != nil || !reflect.DeepEqual(appVersions, []int{1, 3}) {
		t.Fatalf("after a refused migration: %v, %v", appVersions, err)
	}
	m.Before = nil
	if applied, err := m.Run(ctx, pool); err != nil || !reflect.DeepEqual(applied, []string{"0002_late.sql", "0005_last.sql"}) {
		t.Fatalf("late and last: %v, %v", applied, err)
	}

	// A migration that fails leaves no trace of itself, and stops the rest.
	m.FS = migrations(map[string]string{
		"0001_things.sql": "", "0002_late.sql": "", "0003_more.sql": "", "0005_last.sql": "",
		"0006_bad.sql":   "CREATE TABLE Half (ID int);\nSELECT 1/0;",
		"0007_after.sql": "CREATE TABLE After (ID int);",
	})
	applied, err = m.Run(ctx, pool)
	if err == nil || !strings.Contains(err.Error(), "0006_bad.sql") || len(applied) != 0 {
		t.Fatalf("a failing migration: %v, %v", applied, err)
	}
	if got := append(where("half"), where("after")...); len(got) != 0 {
		t.Errorf("a failed migration left tables in %v", got)
	}

	// A schema ahead of the build is refused.
	m.FS = migrations(map[string]string{"0001_things.sql": ""})
	if _, err := m.Run(ctx, pool); err == nil || !strings.Contains(err.Error(), "install a newer kit-test") {
		t.Fatalf("a schema ahead of the build: %v", err)
	}
}

func TestMigratorFiles(t *testing.T) {
	pool := testdb.New(t, testdb.Options{})
	ctx := context.Background()
	for name, files := range map[string]map[string]string{
		"no number":      {"things.sql": ""},
		"no underscore":  {"0001.sql": ""},
		"zero":           {"0000_x.sql": ""},
		"same version":   {"0001_a.sql": "", "01_b.sql": ""},
		"missing folder": nil,
	} {
		m := db.Migrator{FS: migrations(files), LockKey: 0x4b495432}
		if _, err := m.Run(ctx, pool); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Another directory than "migrations".
	m := db.Migrator{FS: fstest.MapFS{"sql/0001_x.sql": {Data: []byte("CREATE TABLE X (ID int);")}}, Dir: "sql", LockKey: 0x4b495432}
	if applied, err := m.Run(ctx, pool); err != nil || len(applied) != 1 {
		t.Fatalf("Dir: %v, %v", applied, err)
	}
	if _, err := (db.Migrator{LockKey: 1}).Run(ctx, pool); err == nil {
		t.Error("a Migrator without files was accepted")
	}
}

// scratchDatabase makes a database of its own for a dump: other tests create
// and drop schemas in the shared one while they run, which a dump in progress
// trips over.
func scratchDatabase(t *testing.T) string {
	t.Helper()
	dsn := testdb.URL(t, testdb.Options{})
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump is not installed; skipping the backup test")
	}
	ctx := context.Background()
	admin, err := db.Open(ctx, dsn, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("burrow_backup_%d_test", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close()
		t.Skipf("cannot create a scratch database for the dump: %v", err)
	}
	t.Cleanup(func() {
		admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		admin.Close()
	})
	return strings.Replace(dsn, "/"+cfg.ConnConfig.Database, "/"+name, 1)
}

func TestBackup(t *testing.T) {
	dsn := scratchDatabase(t)
	ctx := context.Background()
	scratch, err := db.Open(ctx, dsn, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`CREATE SCHEMA core`, `CREATE TABLE core.Users (ID int PRIMARY KEY)`,
		`CREATE SCHEMA app`, `CREATE TABLE app.Things (ID int, Owner_ID int REFERENCES core.Users (ID))`,
		`CREATE SCHEMA "Odd.Name"`, `CREATE TABLE "Odd.Name".Oddities (ID int)`,
	} {
		if _, err := scratch.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	scratch.Close()

	const keep = 5
	dir := filepath.Join(t.TempDir(), "backups") // created on demand
	opts := db.BackupOptions{Prefix: "kit-pre-migration", Keep: keep}
	// Another program's dumps in the same directory, whose prefix starts the same way.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "kit-pre-migration-extra-20250101-000000-v1.dump")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for v := 1; v <= keep+2; v++ {
		opts.Label = fmt.Sprintf("v%d", v)
		path, err := db.Backup(ctx, dsn, dir, opts)
		if err != nil {
			t.Fatalf("backup: %v", err)
		}
		// Names carry the time to the second; make each one distinct.
		if err := os.Rename(path, filepath.Join(dir, fmt.Sprintf("kit-pre-migration-2026010%d-000000-v1.dump", v))); err != nil {
			t.Fatal(err)
		}
	}
	opts.Label = "v7"
	path, err := db.Backup(ctx, dsn, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < 100 || info.Mode().Perm() != 0o600 || !strings.HasSuffix(path, "-v7.dump") ||
		!strings.HasPrefix(filepath.Base(path), "kit-pre-migration-20") {
		t.Fatalf("backup file %s: %v, %v", path, info, err)
	}
	head := make([]byte, 5)
	f, _ := os.Open(path)
	f.Read(head)
	f.Close()
	if string(head) != "PGDMP" {
		t.Fatalf("not a pg_dump custom-format file: %q", head)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "kit-pre-migration-2*"))
	if len(left) != keep {
		t.Fatalf("want the newest %d backups kept, found %v", keep, left)
	}
	if _, err := os.Stat(filepath.Join(dir, "kit-pre-migration-20260101-000000-v1.dump")); !os.IsNotExist(err) {
		t.Fatalf("the oldest backup should be gone: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("another prefix's dump was pruned: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.partial")); len(left) != 0 {
		t.Errorf("partial files left: %v", left)
	}

	// One schema only, and no label; Keep 0 prunes nothing.
	list := func(path string) string {
		t.Helper()
		out, err := exec.Command("pg_restore", "--list", path).Output()
		if err != nil {
			t.Fatalf("pg_restore --list %s: %v", path, err)
		}
		return string(out)
	}
	if toc := list(path); !strings.Contains(toc, "TABLE app things") || !strings.Contains(toc, "TABLE core users") {
		t.Errorf("the whole database's dump lacks a table:\n%s", toc)
	}
	one := filepath.Join(t.TempDir(), "one")
	path, err = db.Backup(ctx, dsn, one, db.BackupOptions{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if base := filepath.Base(path); !strings.HasPrefix(base, "backup-20") || strings.Count(base, "-") != 2 {
		t.Errorf("unlabelled file name %q", base)
	}
	if toc := list(path); !strings.Contains(toc, "TABLE app things") || strings.Contains(toc, "core users") || strings.Contains(toc, "oddities") {
		t.Errorf("the dump of schema app holds the wrong things:\n%s", toc)
	}
	// A name pg_dump would otherwise read as a pattern (the dot) or fold.
	path, err = db.Backup(ctx, dsn, one, db.BackupOptions{Schema: "Odd.Name", Prefix: "odd"})
	if err != nil {
		t.Fatalf("a schema with an odd name: %v", err)
	}
	if toc := list(path); !strings.Contains(toc, "oddities") || strings.Contains(toc, "things") {
		t.Errorf("the dump of schema Odd.Name holds the wrong things:\n%s", toc)
	}

	// A dump that cannot be made is an error, and leaves no file behind.
	bad := filepath.Join(t.TempDir(), "b")
	if _, err := db.Backup(ctx, "postgres:///no_such_database_zz?host=/var/run/postgresql", bad, db.BackupOptions{}); err == nil {
		t.Fatal("backup of a missing database should fail")
	}
	if _, err := db.Backup(ctx, dsn, bad, db.BackupOptions{Schema: "no_such_schema"}); err == nil {
		t.Fatal("backup of a missing schema should fail")
	}
	if left, _ := filepath.Glob(filepath.Join(bad, "*")); len(left) != 0 {
		t.Fatalf("a failed backup left files: %v", left)
	}
	if _, err := db.Backup(ctx, dsn, "", db.BackupOptions{}); err == nil {
		t.Error("backup without a directory should fail")
	}
}
