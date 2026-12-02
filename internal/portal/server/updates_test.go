package server_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdates(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), "TITLE=Fake")
	requests := func() []string {
		entries, _ := os.ReadDir(filepath.Join(e.updDir, "requests"))
		var names []string
		for _, en := range entries {
			names = append(names, en.Name())
		}
		return names
	}
	status := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.updDir, "status", name+".json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// The portal first, then the apps; nothing known yet.
	rows := alice.list("GET", "/api/updates", nil)
	if len(rows) != 2 || rows[0]["name"] != "burrow" || rows[0]["title"] != "Burrow" || rows[0]["running"] != "v0.1.0" ||
		rows[1]["name"] != "fake" || rows[1]["running"] != "v9.8.7" || rows[1]["state"] != "idle" || rows[1]["latest"] != "" {
		t.Fatalf("updates: %v", rows)
	}

	// Checking asks for every component, and they wait for the updater.
	code, _, rec := alice.do("POST", "/api/updates/check", nil)
	if code != http.StatusAccepted {
		t.Fatalf("check: %d %s", code, rec.Body.String())
	}
	if got := strings.Join(requests(), " "); got != "check-burrow check-fake" {
		t.Fatalf("request files: %q", got)
	}
	if rows := alice.list("GET", "/api/updates", nil); rows[0]["state"] != "queued" || rows[1]["state"] != "queued" {
		t.Fatalf("waiting: %v", rows)
	}

	// The updater picked them up and found a newer tag.
	os.Remove(filepath.Join(e.updDir, "requests", "check-burrow"))
	os.Remove(filepath.Join(e.updDir, "requests", "check-fake"))
	status("fake", `{"name":"fake","state":"idle","installed":"v9.8.7","latest":"v9.9.0","checked_utc":"2026-11-30T19:02:11Z","updated_utc":"","message":""}`)
	if rows := alice.list("GET", "/api/updates", nil); rows[1]["latest"] != "v9.9.0" || rows[1]["installed"] != "v9.8.7" || rows[1]["checked_utc"] != "2026-11-30T19:02:11Z" || rows[1]["state"] != "idle" ||
		rows[1]["update"] != "v9.9.0" || rows[1]["ahead"] != false {
		t.Fatalf("after the check: %v", rows[1])
	}

	// What runs is compared with the latest release by version, not as
	// text; Install is offered only for a newer one, and refused otherwise.
	for _, c := range []struct {
		latest, update string
		ahead          bool
	}{
		{"v9.8.7", "", false},
		{"v9.8.6", "", true},
		{"v9.10.0", "v9.10.0", false}, // as text, "v9.10.0" < "v9.8.7"
		{"v10.0", "v10.0", false},
		{"", "", false},
	} {
		status("fake", `{"name":"fake","state":"idle","installed":"v9.8.7","latest":"`+c.latest+`"}`)
		rows := alice.list("GET", "/api/updates", nil)
		if rows[1]["update"] != c.update || rows[1]["ahead"] != c.ahead {
			t.Errorf("latest %q: update %v, ahead %v; want %q, %v", c.latest, rows[1]["update"], rows[1]["ahead"], c.update, c.ahead)
		}
		if c.update == "" {
			alice.must(http.StatusConflict, "POST", "/api/updates/fake/install", jmap{"password": "pw"})
		}
	}
	if len(requests()) != 0 {
		t.Fatalf("nothing newer, so nothing should have been asked for: %v", requests())
	}
	// What an installer run by hand leaves waits like the portal's requests.
	if err := os.WriteFile(filepath.Join(e.updDir, "requests", "installed-fake"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if rows := alice.list("GET", "/api/updates", nil); rows[1]["state"] != "queued" {
		t.Fatalf("after an install by hand: %v", rows[1])
	}
	os.Remove(filepath.Join(e.updDir, "requests", "installed-fake"))
	status("fake", `{"name":"fake","state":"idle","installed":"v9.8.7","latest":"v9.9.0","checked_utc":"2026-11-30T19:02:11Z","updated_utc":"","message":""}`)

	// Installing needs the admin's password again.
	alice.must(http.StatusUnauthorized, "POST", "/api/updates/fake/install", jmap{"password": "wrong"})
	alice.must(http.StatusUnauthorized, "POST", "/api/updates/fake/install", jmap{})
	alice.must(http.StatusNotFound, "POST", "/api/updates/nosuch/install", jmap{"password": "pw"})
	if len(requests()) != 0 {
		t.Fatalf("nothing should have been asked for: %v", requests())
	}
	if code, _, rec := alice.do("POST", "/api/updates/fake/install", jmap{"password": "pw"}); code != http.StatusAccepted {
		t.Fatalf("install: %d %s", code, rec.Body.String())
	}
	if got := strings.Join(requests(), " "); got != "install-fake" {
		t.Fatalf("request files: %q", got)
	}
	// While the updater is at it, a second install is refused.
	os.Remove(filepath.Join(e.updDir, "requests", "install-fake"))
	status("fake", `{"name":"fake","state":"installing","installed":"v9.8.7","latest":"v9.9.0"}`)
	alice.must(http.StatusConflict, "POST", "/api/updates/fake/install", jmap{"password": "pw"})
	// The portal updates itself the same way.
	alice.must(http.StatusConflict, "POST", "/api/updates/burrow/install", jmap{"password": "pw"}) // no release known yet
	status("burrow", `{"name":"burrow","state":"idle","installed":"v0.1.0","latest":"v0.1.1"}`)
	if code, _, _ := alice.do("POST", "/api/updates/burrow/install", jmap{"password": "pw"}); code != http.StatusAccepted {
		t.Fatalf("install burrow: %d", code)
	}

	// The log of the last run.
	if _, _, rec := alice.do("GET", "/api/updates/fake/log", nil); rec.Code != http.StatusOK || rec.Body.String() != "" {
		t.Fatalf("no log yet: %d %q", rec.Code, rec.Body.String())
	}
	if err := os.WriteFile(filepath.Join(e.updDir, "log", "fake.log"), []byte("==> building fake v9.9.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, rec := alice.do("GET", "/api/updates/fake/log", nil); rec.Body.String() != "==> building fake v9.9.0\n" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("log: %q", rec.Body.String())
	}
	alice.must(http.StatusNotFound, "GET", "/api/updates/nosuch/log", nil)

	// Not for anyone but an admin.
	bob, _ := e.person(alice, "Bob", "b")
	bob.must(http.StatusForbidden, "POST", "/api/updates/check", nil)
	bob.must(http.StatusForbidden, "POST", "/api/updates/fake/install", jmap{"password": "b"})
	bob.must(http.StatusForbidden, "GET", "/api/updates/fake/log", nil)
}
