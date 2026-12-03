package updates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newDir(t *testing.T) Dir {
	t.Helper()
	d := t.TempDir()
	for _, sub := range []string{"requests", "status", "log"} {
		if err := os.Mkdir(filepath.Join(d, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return Dir(d)
}

func TestRequest(t *testing.T) {
	d := newDir(t)
	if err := d.Request(Check, "squirrel"); err != nil {
		t.Fatal(err)
	}
	if err := d.Request(Check, "squirrel"); err != nil {
		t.Fatalf("asking twice: %v", err)
	}
	// One the updater put back for its next run is its own (root's): asking
	// for it again is still no error, and leaves it as it is.
	if err := os.WriteFile(filepath.Join(string(d), "requests", "install-packrat"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := d.Request(Install, "packrat"); err != nil {
		t.Fatalf("asking for what waits already, someone else's: %v", err)
	}
	os.Remove(filepath.Join(string(d), "requests", "install-packrat"))
	fi, err := os.Stat(filepath.Join(string(d), "requests", "check-squirrel"))
	if err != nil || fi.Size() != 0 {
		t.Fatalf("request file: %v %v", fi, err)
	}
	// (installed-<name> is the installers' to leave, not the portal's.)
	for _, bad := range [][2]string{{"remove", "squirrel"}, {Installed, "squirrel"}, {Check, "../etc"}, {Install, "Squirrel"}, {Install, ""}, {Check, "a b"}} {
		if err := d.Request(bad[0], bad[1]); err == nil {
			t.Errorf("Request(%q, %q) should fail", bad[0], bad[1])
		}
	}
	entries, _ := os.ReadDir(filepath.Join(string(d), "requests"))
	if len(entries) != 1 {
		t.Errorf("requests holds %d files, want 1", len(entries))
	}
}

func TestStatus(t *testing.T) {
	d := newDir(t)
	status := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(string(d), "status", "squirrel.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Nothing known yet.
	if s := d.Status("squirrel"); s.State != Idle || s.Name != "squirrel" || s.Latest != "" {
		t.Fatalf("no file: %+v", s)
	}
	// A request waiting for the updater.
	if err := d.Request(Install, "squirrel"); err != nil {
		t.Fatal(err)
	}
	if s := d.Status("squirrel"); s.State != Queued || !s.Busy() {
		t.Fatalf("waiting request: %+v", s)
	}
	// The updater at work outranks the waiting file.
	status(`{"name":"squirrel","state":"installing","installed":"v0.8.0","latest":"v0.8.1","checked_utc":"2026-11-30T19:02:11Z","updated_utc":"","message":""}`)
	if s := d.Status("squirrel"); s.State != Installing || s.Installed != "v0.8.0" || s.Latest != "v0.8.1" || s.CheckedUTC != "2026-11-30T19:02:11Z" {
		t.Fatalf("installing: %+v", s)
	}
	os.Remove(filepath.Join(string(d), "requests", "install-squirrel"))
	status(`{"name":"squirrel","state":"failed","message":"the checkout has local changes"}`)
	if s := d.Status("squirrel"); s.State != Failed || s.Busy() || s.Message == "" {
		t.Fatalf("failed: %+v", s)
	}
	// Half-written or nonsense: idle, saying so.
	status(`{"name":"squirrel","sta`)
	if s := d.Status("squirrel"); s.State != Idle || !strings.Contains(s.Message, "could not be read") {
		t.Fatalf("half-written: %+v", s)
	}
	status(`{"name":"other","state":"exploding"}`)
	if s := d.Status("squirrel"); s.State != Idle || s.Name != "squirrel" {
		t.Fatalf("unknown state: %+v", s)
	}
	if s := d.Status("../../etc/passwd"); s.State != Idle {
		t.Fatalf("bad name: %+v", s)
	}
	// What an installer run by hand leaves waits like the portal's own requests.
	status(`{"name":"squirrel","state":"idle","installed":"v0.8.0","latest":"v0.8.0"}`)
	if err := os.WriteFile(filepath.Join(string(d), "requests", "installed-squirrel"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s := d.Status("squirrel"); s.State != Queued || s.Latest != "v0.8.0" {
		t.Fatalf("after an install by hand: %+v", s)
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v0.8.1", "0.8.1", 0, true},
		{"v0.8.1", "v0.8.2", -1, true},
		{"0.10.0", "v0.9.9", 1, true}, // by number, not as text
		{"v1.2", "1.2.0", 0, true},
		{"v1", "v1.0.0.1", -1, true},
		{"v2", "v1.99.99", 1, true},
		{"v0.3.0", "v0.2.1", 1, true},
		{"", "v0.8.1", 0, false},
		{"v0.8.1", "", 0, false},
		{"v0.8.1-rc1", "v0.8.1", 0, false},
		{"v1.2.3.4.5", "v1", 0, false},
		{"v1..2", "v1", 0, false},
		{"v+1", "v1", 0, false},
		{"vv1", "v1", 0, false},
	} {
		got, ok := Compare(c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}

func TestLog(t *testing.T) {
	d := newDir(t)
	if text, err := d.Log("squirrel"); err != nil || text != "" {
		t.Fatalf("no log: %q %v", text, err)
	}
	path := filepath.Join(string(d), "log", "squirrel.log")
	if err := os.WriteFile(path, []byte("==> building\nok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := d.Log("squirrel"); err != nil || text != "==> building\nok\n" {
		t.Fatalf("log: %q %v", text, err)
	}
	big := strings.Repeat("x", maxLog) + "THE END\n"
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := d.Log("squirrel")
	if err != nil || !strings.HasPrefix(text, "[...]\n") || !strings.HasSuffix(text, "THE END\n") || len(text) > maxLog+10 {
		t.Fatalf("long log: %d bytes, %v", len(text), err)
	}
	if _, err := d.Log("../x"); err == nil {
		t.Error("a bad name should fail")
	}
}
