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

func TestUpdateAll(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), "TITLE=Fake")
	e.addApp("other", http.HandlerFunc(echo), "TITLE=Other")
	requests := func() string {
		entries, _ := os.ReadDir(filepath.Join(e.updDir, "requests"))
		var names []string
		for _, en := range entries {
			names = append(names, en.Name())
		}
		return strings.Join(names, " ")
	}
	clear := func() {
		entries, _ := os.ReadDir(filepath.Join(e.updDir, "requests"))
		for _, en := range entries {
			os.Remove(filepath.Join(e.updDir, "requests", en.Name()))
		}
	}
	status := func(name, state, latest string) {
		t.Helper()
		text := `{"name":"` + name + `","state":"` + state + `","installed":"","latest":"` + latest + `"}`
		if err := os.WriteFile(filepath.Join(e.updDir, "status", name+".json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	all := func(body jmap) (int, string) {
		code, _, rec := alice.do("POST", "/api/updates/install-all", body)
		return code, rec.Body.String()
	}

	// Nothing known yet: nothing to install.
	if code, body := all(jmap{"password": "pw"}); code != http.StatusConflict || !strings.Contains(body, "there is nothing to install") {
		t.Fatalf("nothing known: %d %s", code, body)
	}
	// The portal and Fake have a newer release; Other runs its latest (v9.8.7).
	status("burrow", "idle", "v0.1.1")
	status("fake", "idle", "v9.10.0")
	status("other", "idle", "v9.8.7")

	// The same guards as one install: the admin's password, an admin, this site.
	alice.must(http.StatusUnauthorized, "POST", "/api/updates/install-all", jmap{"password": "wrong"})
	alice.must(http.StatusUnauthorized, "POST", "/api/updates/install-all", jmap{})
	alice.must(http.StatusForbidden, "POST", "/api/updates/install-all", jmap{"password": "pw"}, "Origin: https://evil.example")
	bob, _ := e.person(alice, "Bob", "b")
	bob.must(http.StatusForbidden, "POST", "/api/updates/install-all", jmap{"password": "b"})
	// What is named must each be installable, or nothing is asked for.
	alice.must(http.StatusBadRequest, "POST", "/api/updates/install-all", jmap{"password": "pw", "names": []string{}})
	alice.must(http.StatusNotFound, "POST", "/api/updates/install-all", jmap{"password": "pw", "names": []string{"fake", "nosuch"}})
	if code, body := all(jmap{"password": "pw", "names": []string{"fake", "other"}}); code != http.StatusConflict ||
		!strings.Contains(body, "Other runs v9.8.7 and the latest release known is v9.8.7: there is nothing newer to install") {
		t.Fatalf("one named has nothing newer: %d %s", code, body)
	}
	if got := requests(); got != "" {
		t.Fatalf("nothing should have been asked for: %q", got)
	}

	// What the page listed and the admin confirmed: an install of each, queued.
	if code, body := all(jmap{"password": "pw", "names": []string{"fake", "burrow"}}); code != http.StatusAccepted {
		t.Fatalf("update all: %d %s", code, body)
	}
	if got := requests(); got != "install-burrow install-fake" {
		t.Fatalf("request files: %q", got)
	}
	rows := alice.list("GET", "/api/updates", nil)
	if rows[0]["state"] != "queued" || rows[1]["state"] != "queued" || rows[2]["state"] != "idle" {
		t.Fatalf("waiting: %v", rows)
	}
	// Asking again while they wait changes nothing.
	if code, body := all(jmap{"password": "pw"}); code != http.StatusAccepted || requests() != "install-burrow install-fake" {
		t.Fatalf("again: %d %s; %q", code, body, requests())
	}

	// Without names: every component with a newer release, but not one
	// being installed already (the portal, here).
	clear()
	status("burrow", "installing", "v0.1.1")
	status("other", "idle", "v9.9.0")
	alice.must(http.StatusConflict, "POST", "/api/updates/install-all", jmap{"password": "pw", "names": []string{"burrow"}})
	if code, body := all(jmap{"password": "pw"}); code != http.StatusAccepted {
		t.Fatalf("update all without names: %d %s", code, body)
	}
	if got := requests(); got != "install-fake install-other" {
		t.Fatalf("request files: %q", got)
	}

	// Everything at its latest: nothing to install.
	clear()
	status("burrow", "idle", "v0.1.0")
	status("fake", "failed", "v9.8.7")
	status("other", "idle", "v9.8.6")
	if code, body := all(jmap{"password": "pw"}); code != http.StatusConflict || !strings.Contains(body, "there is nothing to install") {
		t.Fatalf("all up to date: %d %s", code, body)
	}
	if got := requests(); got != "" {
		t.Fatalf("nothing should have been asked for: %q", got)
	}
}

func TestUpdateNotes(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), "TITLE=Fake")
	write := func(dir, file, text string) {
		t.Helper()
		os.MkdirAll(filepath.Join(e.updDir, dir), 0o755)
		if err := os.WriteFile(filepath.Join(e.updDir, dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fake := func() jmap {
		for _, r := range alice.list("GET", "/api/updates", nil) {
			if r["name"] == "fake" {
				return r
			}
		}
		return nil
	}

	// Nothing known: no notes, and the endpoint says so.
	if r := fake(); r["notes"] != false || r["last_from"] != "" || r["last_to"] != "" {
		t.Fatalf("no notes yet: %v", r)
	}
	if got := alice.must(http.StatusOK, "GET", "/api/updates/fake/notes", nil); got["pending"] != nil || got["last"] != nil {
		t.Fatalf("no notes yet: %v", got)
	}

	// A check found v9.9.0 (fake runs v9.8.7): what it brings, from what runs.
	write("status", "fake.json", `{"name": "fake", "state": "idle", "installed": "v9.8.6", "latest": "v9.9.0", "checked_utc": "2026-11-30T19:02:11Z"}`)
	write("notes", "fake.txt", "to v9.9.0\nfrom v9.8.6\nr v9.9.0 9.9.0: newest\nr v9.8.8 9.8.8: between\nr v9.8.7 9.8.7: what runs\nr v9.8.6 9.8.6: older\n"+
		"c ## 9.9.0 (2026-12-02)\nc ### Fixed\nc - <b>bold</b> \x1b[2J\nc ## 9.8.8\n")
	if r := fake(); r["notes"] != true {
		t.Fatalf("notes: %v", r)
	}
	got := alice.must(http.StatusOK, "GET", "/api/updates/fake/notes", nil)
	pending, _ := got["pending"].(map[string]any)
	rels, _ := pending["releases"].([]any)
	if pending["from"] != "v9.8.7" || pending["to"] != "v9.9.0" || len(rels) != 2 || got["last"] != nil {
		t.Fatalf("pending: %v", got)
	}
	r0, r1 := rels[0].(map[string]any), rels[1].(map[string]any)
	sec := r0["sections"].([]any)[0].(map[string]any)
	if r0["version"] != "9.9.0" || r0["source"] != "changelog" || sec["title"] != "Fixed" || sec["items"].([]any)[0] != "<b>bold</b> [2J" ||
		r1["version"] != "9.8.8" || r1["source"] != "commit" {
		t.Fatalf("pending releases: %v", rels)
	}

	// Notes for another release than the latest known: not shown.
	write("notes", "fake.txt", "to v9.8.9\nr v9.8.9 9.8.9: older check\n")
	if r := fake(); r["notes"] != false {
		t.Fatalf("stale notes: %v", r)
	}
	// Nothing newer than what runs: no pending notes, whatever the file says.
	write("status", "fake.json", `{"name": "fake", "state": "idle", "installed": "v9.8.7", "latest": "v9.8.7"}`)
	write("notes", "fake.txt", "to v9.8.7\nr v9.8.7 9.8.7: what runs\n")
	if r := fake(); r["notes"] != false {
		t.Fatalf("no update: %v", r)
	}

	// The last install's notes: from -> to on the row, the notes from the endpoint.
	write("notes", "fake.last.txt", "to v9.8.7\nfrom v9.8.6\nr v9.8.7 9.8.7: what runs; and a fix\nr v9.8.6 9.8.6: older\n")
	if r := fake(); r["last_from"] != "v9.8.6" || r["last_to"] != "v9.8.7" {
		t.Fatalf("last: %v", r)
	}
	got = alice.must(http.StatusOK, "GET", "/api/updates/fake/notes", nil)
	if last, _ := got["last"].(map[string]any); last["to"] != "v9.8.7" || len(last["releases"].([]any)) != 1 || got["pending"] != nil {
		t.Fatalf("last: %v", got)
	}
	// An unreadable notes file (a directory there) is no notes and no error.
	os.Remove(filepath.Join(e.updDir, "notes", "fake.last.txt"))
	os.Mkdir(filepath.Join(e.updDir, "notes", "fake.last.txt"), 0o755)
	if r := fake(); r["last_to"] != "" {
		t.Fatalf("unreadable: %v", r)
	}

	// The same guard as the rest of the updates API.
	alice.must(http.StatusNotFound, "GET", "/api/updates/nosuch/notes", nil)
	alice.must(http.StatusNotFound, "GET", "/api/updates/..%2fstatus/notes", nil)
	bob, _ := e.person(alice, "Bob", "b")
	bob.must(http.StatusForbidden, "GET", "/api/updates/fake/notes", nil)
	e.browser().must(http.StatusUnauthorized, "GET", "/api/updates/fake/notes", nil)
}
