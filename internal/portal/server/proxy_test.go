package server_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lopezec007/burrow/internal/portal/server"
)

// echo is a stand-in app: it answers with what it was asked, so a test can
// see what the portal passed on.
func echo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/version" {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"version":"9.8.7","date":"2026-01-01","build":"test"}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN") // the portal's own must win, once
	w.Header().Set("X-App-Header", "kept")
	json.NewEncoder(w).Encode(map[string]any{
		"method": r.Method, "path": r.URL.Path, "escaped": r.URL.EscapedPath(), "query": r.URL.RawQuery,
		"host": r.Host, "headers": r.Header, "body_bytes": len(body),
	})
}

func header(obj jmap, name string) string {
	h, _ := obj["headers"].(jmap)[name].([]any)
	if len(h) == 0 {
		return ""
	}
	return h[0].(string)
}

func TestProxyIdentity(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), `TOKEN_PATHS="/api/v1/ /hooks/"`)

	// Nobody: a page is sent to log in, anything else is refused.
	anon := e.browser()
	_, _, rec := anon.do("GET", "/fake/?account=3", nil, "Accept: text/html,application/xhtml+xml")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?next=%2Ffake%2F%3Faccount%3D3" {
		t.Fatalf("page without a session: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	anon.must(http.StatusUnauthorized, "GET", "/fake/api/ref", nil, "Accept: text/html")
	anon.must(http.StatusUnauthorized, "GET", "/fake/css/app.css", nil, "Accept: text/css,*/*")
	anon.must(http.StatusUnauthorized, "POST", "/fake/", nil, "Accept: text/html")
	if _, _, rec := anon.do("GET", "/fake/api/v1/accounts", nil); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("token path without anything: %d %v", rec.Code, rec.Header())
	}
	// The app's root is asked for with its slash.
	if _, _, rec := anon.do("GET", "/fake?x=1", nil); rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/fake/?x=1" {
		t.Fatalf("/fake: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// A name that is no app is the portal's own business.
	if _, _, rec := anon.do("GET", "/nosuch/", nil); !strings.Contains(rec.Body.String(), "portal page") {
		t.Fatalf("unregistered name: %s", rec.Body.String())
	}

	// A session: the app is told who, the prefix is gone, and nothing the
	// client claimed about itself gets through.
	got := alice.must(http.StatusOK, "POST", "/fake/api/ledger/7?x=a%20b", `{"n":1}`,
		"X-Burrow-User: 999", "X-Burrow-Auth: token", "X-Burrow-Token: forged", "x-burrow-anything: 1",
		"X-Forwarded-Prefix: /evil", "X-Forwarded-For: 6.6.6.6",
		"Cookie: theme=dark", "Authorization: Basic abc", "Content-Type: application/json")
	if got["method"] != "POST" || got["path"] != "/api/ledger/7" || got["query"] != "x=a%20b" || got["host"] != "burrow.lan" || got["body_bytes"] != float64(7) {
		t.Fatalf("forwarded request: %v", got)
	}
	if header(got, "X-Burrow-Auth") != "session" || header(got, "X-Burrow-User") != aliceID || header(got, "X-Burrow-Token") != "" || header(got, "X-Burrow-Anything") != "" {
		t.Fatalf("identity headers: %v", got["headers"])
	}
	if header(got, "X-Forwarded-Prefix") != "/fake" || header(got, "X-Forwarded-Proto") != "https" || header(got, "X-Forwarded-Host") != "burrow.lan" ||
		strings.Contains(header(got, "X-Forwarded-For"), "6.6.6.6") || header(got, "X-Forwarded-For") == "" {
		t.Fatalf("forwarded headers: %v", got["headers"])
	}
	if c := header(got, "Cookie"); c != "theme=dark" {
		t.Fatalf("cookies passed on: %q (the session cookie must not be, the others must)", c)
	}
	if header(got, "Authorization") != "Basic abc" {
		t.Fatalf("an Authorization header the portal did not use should pass: %v", got["headers"])
	}
	// The app's own response headers pass, but the portal's security headers are sent once, as the portal has them.
	if _, _, rec := alice.do("GET", "/fake/api/x", nil); rec.Header().Get("X-App-Header") != "kept" || len(rec.Header().Values("X-Frame-Options")) != 1 || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("response headers: %v", rec.Header())
	}
	// The app's root, and an encoded slash that must stay one.
	if got := alice.must(http.StatusOK, "GET", "/fake/", nil); got["path"] != "/" {
		t.Fatalf("root: %v", got)
	}
	if got := alice.must(http.StatusOK, "GET", "/fake/files/a%20b%3Fc/", nil); got["escaped"] != "/files/a%20b%3Fc/" || got["path"] != "/files/a b?c/" {
		t.Fatalf("encoded path: %v", got)
	}
	// A big upload is not the portal's to limit.
	if got := alice.must(http.StatusOK, "POST", "/fake/api/upload", strings.Repeat("x", 3<<20)); got["body_bytes"] != float64(3<<20) {
		t.Fatalf("upload: %v", got["body_bytes"])
	}

	// Cross-site writes are refused before they reach the app.
	alice.must(http.StatusForbidden, "POST", "/fake/api/ledger", `{}`, "Origin: https://evil.example")
	alice.must(http.StatusForbidden, "DELETE", "/fake/api/ledger/1", nil, "Sec-Fetch-Site: cross-site")
	alice.must(http.StatusOK, "GET", "/fake/api/ledger", nil, "Sec-Fetch-Site: cross-site")

	// A token: on the app's token paths only, for this app only.
	made := alice.must(http.StatusCreated, "POST", "/api/tokens", jmap{"app": "fake", "name": "magpie"})
	tok := "Authorization: Bearer " + made["token"].(string)
	got = anon.must(http.StatusOK, "PUT", "/fake/api/v1/prices", `{}`, tok, "Origin: https://elsewhere.example", "X-Burrow-User: 1")
	if header(got, "X-Burrow-Auth") != "token" || header(got, "X-Burrow-Token") != "magpie" || header(got, "X-Burrow-User") != "" || header(got, "Authorization") != "" {
		t.Fatalf("token request: %v", got["headers"])
	}
	anon.must(http.StatusOK, "GET", "/fake/hooks/x", nil, tok)
	anon.must(http.StatusUnauthorized, "GET", "/fake/api/ref", nil, tok) // not a token path
	anon.must(http.StatusUnauthorized, "GET", "/fake/api/v1/accounts", nil, "Authorization: Bearer guess")
	// A wrong token is refused even with a session; a session alone will do there.
	alice.must(http.StatusUnauthorized, "GET", "/fake/api/v1/accounts", nil, "Authorization: Bearer wrong")
	if got := alice.must(http.StatusOK, "GET", "/fake/api/v1/accounts", nil); header(got, "X-Burrow-Auth") != "session" {
		t.Fatalf("session on a token path: %v", got["headers"])
	}
	// Another app's token is no good here.
	e.addApp("other", http.HandlerFunc(echo), `TOKEN_PATHS="/api/v1/"`)
	anon.must(http.StatusUnauthorized, "GET", "/other/api/v1/accounts", nil, tok)
	// Revoked: at once.
	alice.must(http.StatusNoContent, "DELETE", "/api/tokens/"+jsonID(made["id"]), nil)
	anon.must(http.StatusUnauthorized, "GET", "/fake/api/v1/accounts", nil, tok)
}

func TestProxyAppDown(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	e.addApp("sleepy", nil, "TITLE=Sleepy")

	_, _, rec := alice.do("GET", "/sleepy/", nil, "Accept: text/html")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Sleepy is not running") || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page of an app that is down: %d %s", rec.Code, rec.Body.String())
	}
	if obj := alice.must(http.StatusBadGateway, "GET", "/sleepy/api/ref", nil, "Accept: text/html"); obj["error"] != "Sleepy is not running" {
		t.Fatalf("API of an app that is down: %v", obj)
	}

	// The session says so too, and says what the others run.
	e.addApp("fake", http.HandlerFunc(echo), `TITLE="Fake App"`+"\nDESCRIPTION=\"For tests\"\nORDER=1")
	apps := alice.must(http.StatusOK, "GET", "/api/session", nil)["apps"].([]any)
	if len(apps) != 2 {
		t.Fatalf("apps: %v", apps)
	}
	fake, sleepy := apps[0].(jmap), apps[1].(jmap)
	if fake["name"] != "fake" || fake["title"] != "Fake App" || fake["description"] != "For tests" || fake["href"] != "/fake/" || fake["up"] != true || fake["version"] != "9.8.7" {
		t.Fatalf("fake: %v", fake)
	}
	if sleepy["name"] != "sleepy" || sleepy["up"] != false || sleepy["version"] != "" {
		t.Fatalf("sleepy: %v", sleepy)
	}
}

// A response is passed on as it is written, not when it ends: server-sent
// events arrive while the stream is still open.
func TestProxyStreams(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	release := make(chan struct{})
	e.addApp("live", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: two\n\n")
	}), "")

	ts := httptest.NewServer(e.h)
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/live/api/events", nil)
	req.AddCookie(&http.Cookie{Name: server.SessionCookie, Value: alice.cookie})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %v", res.StatusCode, res.Header)
	}
	rd := bufio.NewReader(res.Body)
	first := make(chan string, 1)
	go func() {
		line, _ := rd.ReadString('\n')
		first <- line
	}()
	select {
	case line := <-first:
		if line != "data: one\n" {
			t.Fatalf("first event: %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first event did not arrive while the stream was open: the proxy is buffering")
	}
	close(release)
	rest, _ := io.ReadAll(rd)
	if !bytes.Contains(rest, []byte("data: two")) {
		t.Fatalf("rest of the stream: %q", rest)
	}
}

// rawRequest sends a request exactly as written (a client library would
// tidy the path first) and returns the status and body.
func rawRequest(t *testing.T, addr, req string) (int, string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, req)
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

// What the portal decides from a path must be what the app sees in it. A
// path that could read differently further on (dot segments, doubled or
// encoded slashes) is refused, so a token good for /api/v1/ cannot be walked
// out of it, and nothing reaches the app under a name the portal did not check.
func TestProxyRefusesAmbiguousPaths(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	var reached atomic.Int32
	e.addApp("fake", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			reached.Add(1)
		}
		echo(w, r)
	}), `TOKEN_PATHS="/api/v1/"`)
	tok := alice.must(http.StatusCreated, "POST", "/api/tokens", jmap{"app": "fake", "name": "t"})["token"].(string)

	ts := httptest.NewServer(e.h)
	defer ts.Close()
	addr := ts.Listener.Addr().String()
	bearer := "Authorization: Bearer " + tok + "\r\n"
	cookie := "Cookie: " + server.SessionCookie + "=" + alice.cookie + "\r\n"
	get := func(path, headers string) (int, string) {
		t.Helper()
		return rawRequest(t, addr, "GET "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\n"+headers+"\r\n")
	}

	for _, path := range []string{
		"/fake/api/v1/../ledger",
		"/fake/api/v1/%2e%2e/ledger",
		"/fake/api/v1/%2E%2e/ledger",
		"/fake/api/v1/.%2e/ledger",
		"/fake/api/v1/%2e/x",
		"/fake/api/v1/./x",
		"/fake/api/v1//x",
		"/fake/api/v1%2f..%2fledger",
		"/fake/api/v1/a%2Fb",
		"/fake/api/v1/a%5cb",
		"/fake/api/v1/a%5C..%5Cb",
		"/fake/api/v1/..",
		"/fake%2fapi/v1/x",
		"/fake/../api/users",
		"/fake/%2e%2e/api/users",
	} {
		for who, headers := range map[string]string{"token": bearer, "session": cookie} {
			if code, body := get(path, headers); code != http.StatusBadRequest || !strings.Contains(body, "bad path") {
				t.Errorf("%s with a %s: %d %s, want 400", path, who, code, body)
			}
		}
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("%d of the refused requests reached the app", n)
	}

	// Plain paths, dots and encoded characters that are no dot segments or slashes: passed on.
	for _, path := range []string{"/fake/api/v1/x", "/fake/api/v1/x/", "/fake/api/v1/a.b/..c/.d", "/fake/api/v1/a%2eb", "/fake/api/v1/a%20b"} {
		if code, body := get(path, bearer); code != http.StatusOK {
			t.Errorf("%s: %d %s, want 200", path, code, body)
		}
	}
	if n := reached.Load(); n != 5 {
		t.Fatalf("%d plain requests reached the app, want 5", n)
	}
}
