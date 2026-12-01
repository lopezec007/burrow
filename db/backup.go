package db

// A copy of a schema (or the whole database) taken before it is migrated, so
// an upgrade that goes wrong can be undone: pg_dump's custom format, restored
// with pg_restore. Services pass a function that calls Backup as their
// Migrator's Before, and do not migrate when it fails.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BackupOptions say what to dump and what to call it.
type BackupOptions struct {
	// Schema limits the dump to this schema (pg_dump -n): an app dumps its
	// own, which is all its role may read. "" dumps the whole database.
	Schema string
	// Prefix starts the file's name, e.g. "squirrel-pre-migration"; "" means
	// "backup".
	Prefix string
	// Label ends it, e.g. "v14" for the schema version being left behind; ""
	// leaves it out.
	Label string
	// Keep is how many files with this Prefix stay in the directory, the
	// newest ones; older ones are removed once a new one is written. 0 keeps
	// them all.
	Keep int
}

const backupSuffix = ".dump"

func (o BackupOptions) prefix() string {
	if o.Prefix == "" {
		return "backup"
	}
	return o.Prefix
}

// pgTool finds one of PostgreSQL's client programs: on the PATH, otherwise
// the newest one under Debian's /usr/lib/postgresql/<version>/bin (a
// service's PATH does not always reach there).
func pgTool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	found, _ := filepath.Glob("/usr/lib/postgresql/*/bin/" + name)
	best, bestVersion := "", -1.0
	for _, p := range found {
		v, err := strconv.ParseFloat(filepath.Base(filepath.Dir(filepath.Dir(p))), 64)
		if err == nil && v > bestVersion {
			best, bestVersion = p, v
		}
	}
	if best == "" {
		return "", fmt.Errorf("%s not found (on Debian it is in the postgresql-client package)", name)
	}
	return best, nil
}

// Backup dumps the database at dsn (or one schema of it) into dir and returns
// the file written: <Prefix>-<UTC time>[-<Label>].dump. The file appears
// under that name only once pg_dump has finished and the dump has been read
// back (pg_restore --list), so a file that is there is a whole one. It is
// readable by its owner only: a dump is as sensitive as the data.
// Afterwards all but the newest Keep such files are removed.
//
// pg_dump must be no older than the server.
func Backup(ctx context.Context, dsn, dir string, o BackupOptions) (string, error) {
	pgDump, err := pgTool("pg_dump")
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", errors.New("no backup directory is set")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create the backup directory: %w", err)
	}
	name := o.prefix() + "-" + time.Now().UTC().Format("20060102-150405")
	if o.Label != "" {
		name += "-" + o.Label
	}
	path := filepath.Join(dir, name+backupSuffix)
	partial := path + ".partial"
	defer os.Remove(partial) // gone already when all went well

	// Made here rather than by pg_dump, so that it is never readable by
	// anyone else, not even while it is being written.
	out, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	args := []string{"--format=custom", "--no-password", "--dbname=" + dsn}
	if o.Schema != "" {
		// Quoted, so that pg_dump takes the name as it is and not as a pattern.
		args = append(args, `--schema="`+strings.ReplaceAll(o.Schema, `"`, `""`)+`"`)
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, pgDump, args...)
	cmd.Stdout, cmd.Stderr = out, &stderr
	runErr := cmd.Run()
	if err := out.Sync(); runErr == nil {
		runErr = err
	}
	if err := out.Close(); runErr == nil {
		runErr = err
	}
	if runErr != nil {
		return "", toolError("pg_dump", runErr, stderr.String())
	}
	if info, err := os.Stat(partial); err != nil || info.Size() == 0 {
		return "", errors.New("pg_dump wrote an empty dump")
	}
	// Read it back: a dump that cannot be listed could not be restored.
	if pgRestore, err := pgTool("pg_restore"); err == nil {
		stderr.Reset()
		list := exec.CommandContext(ctx, pgRestore, "--list", partial)
		list.Stderr = &stderr
		if err := list.Run(); err != nil {
			return "", toolError("the dump cannot be read back (pg_restore --list)", err, stderr.String())
		}
	}
	if err := os.Rename(partial, path); err != nil {
		return "", err
	}
	if o.Keep > 0 {
		pruneBackups(dir, o.prefix(), o.Keep)
	}
	return path, nil
}

func toolError(what string, err error, stderr string) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%s: %w: %s", what, err, msg)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// pruneBackups removes all but the newest keep backups with this prefix in
// dir. Only files named as Backup names them count (the prefix, then the
// time), so another prefix that merely starts the same way is left alone;
// those names sort by time, so no file needs to be opened. Failures are
// ignored: an old backup left behind is not worth refusing to start over.
func pruneBackups(dir, prefix string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	ours := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-\d{8}-\d{6}(-.*)?` + regexp.QuoteMeta(backupSuffix) + `$`)
	var old []string
	for _, e := range entries {
		if !e.IsDir() && ours.MatchString(e.Name()) {
			old = append(old, e.Name())
		}
	}
	if len(old) <= keep {
		return
	}
	sort.Strings(old)
	for _, name := range old[:len(old)-keep] {
		os.Remove(filepath.Join(dir, name))
	}
}
