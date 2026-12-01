package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseConf(t *testing.T) {
	kv, err := ParseConf([]byte(`
# a comment
NAME=squirrel   # trailing comment
TITLE = Squirrel
DESCRIPTION="Personal finance, \"hoarded\" # not a comment"   # but this is
TOKEN_PATHS="/api/v1/ /hooks/"
EMPTY=
URL=http://x/#frag
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"NAME": "squirrel", "TITLE": "Squirrel", "DESCRIPTION": `Personal finance, "hoarded" # not a comment`,
		"TOKEN_PATHS": "/api/v1/ /hooks/", "EMPTY": "", "URL": "http://x/#frag",
	}
	for k, v := range want {
		if kv[k] != v {
			t.Errorf("%s = %q, want %q", k, kv[k], v)
		}
	}
	for _, bad := range []string{"just words", "lower=case", `A="unclosed`, `A="x" y`, "$(rm -rf /)"} {
		if _, err := ParseConf([]byte(bad)); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestRegistry(t *testing.T) {
	dir := t.TempDir()
	apps := filepath.Join(dir, "apps.d")
	if err := os.Mkdir(apps, 0o755); err != nil {
		t.Fatal(err)
	}
	var logged []string
	r := New(apps, filepath.Join(dir, "burrow.conf"))
	r.Logf = func(format string, args ...any) { logged = append(logged, format) }

	if got := r.Apps(); len(got) != 0 {
		t.Fatalf("empty directory: %v", got)
	}
	if s := r.Self(); s.Name != "burrow" || s.Title != "Burrow" || s.Repo != "" {
		t.Fatalf("self without a conf: %+v", s)
	}

	write(t, filepath.Join(apps, "squirrel.conf"), "NAME=squirrel\nTITLE=Squirrel\nDESCRIPTION=\"Personal finance\"\nSOCKET=/run/squirrel/squirrel.sock\nUNIT=squirrel.service\nBINARY=/usr/local/bin/squirrel\nREPO=/srv/squirrel\nTOKEN_PATHS=\"/api/v1/\"\nORDER=20\n")
	write(t, filepath.Join(apps, "squirrel.svg"), "<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'/>\n")
	write(t, filepath.Join(apps, "packrat.conf"), "NAME=packrat\nSOCKET=/run/packrat/packrat.sock\nORDER=10\n")
	// Left out, each for its own reason.
	write(t, filepath.Join(apps, "api.conf"), "NAME=api\nSOCKET=/run/api.sock\n")
	write(t, filepath.Join(apps, "other.conf"), "NAME=different\nSOCKET=/run/x.sock\n")
	write(t, filepath.Join(apps, "relative.conf"), "NAME=relative\nSOCKET=run/x.sock\n")
	write(t, filepath.Join(apps, "Bad_Name.conf"), "NAME=Bad_Name\nSOCKET=/run/x.sock\n")
	write(t, filepath.Join(apps, "broken.conf"), "NAME=broken\nnot a line\n")
	write(t, filepath.Join(apps, "notes.txt"), "ignored")
	write(t, filepath.Join(dir, "burrow.conf"), "NAME=burrow\nUNIT=burrow.service\nBINARY=/usr/local/bin/burrow\nREPO=/srv/burrow\n")
	r.checked = time.Time{} // look again now rather than in a second

	got := r.Apps()
	if len(got) != 2 || got[0].Name != "packrat" || got[1].Name != "squirrel" {
		t.Fatalf("apps: %+v", got)
	}
	if got[0].Title != "Packrat" || got[0].Icon != "" {
		t.Errorf("defaults: %+v", got[0])
	}
	sq := got[1]
	if sq.Title != "Squirrel" || sq.Description != "Personal finance" || sq.Socket != "/run/squirrel/squirrel.sock" ||
		sq.Repo != "/srv/squirrel" || len(sq.TokenPaths) != 1 || sq.TokenPaths[0] != "/api/v1/" || sq.Order != 20 ||
		!strings.HasPrefix(sq.Icon, "<svg") {
		t.Errorf("squirrel: %+v", sq)
	}
	if len(logged) != 5 {
		t.Errorf("expected 5 files left out, logged %d: %v", len(logged), logged)
	}
	if _, ok := r.App("api"); ok {
		t.Error("a reserved name was registered")
	}
	if s := r.Self(); s.Repo != "/srv/burrow" || s.Unit != "burrow.service" {
		t.Errorf("self: %+v", s)
	}

	// A change is picked up without a restart.
	if err := os.Remove(filepath.Join(apps, "packrat.conf")); err != nil {
		t.Fatal(err)
	}
	r.checked = time.Time{}
	if _, ok := r.App("packrat"); ok {
		t.Error("a removed app is still registered")
	}
	if _, ok := r.App("squirrel"); !ok {
		t.Error("squirrel went missing")
	}
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"squirrel", "a", "pack-rat2"} {
		if !ValidName(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "api", "_ui", "burrow", "Squirrel", "2fast", "a/b", "a.b", strings.Repeat("a", 32)} {
		if ValidName(bad) {
			t.Errorf("%q should not be valid", bad)
		}
	}
}
