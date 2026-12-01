package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/internal/portal/registry"
	"github.com/lopezec007/burrow/internal/portal/server"
	"github.com/lopezec007/burrow/internal/portal/store"
	"github.com/lopezec007/burrow/internal/portal/updates"
	"github.com/lopezec007/burrow/testdb"
)

type jmap = map[string]any

// env is a portal over a throwaway database, an apps directory and an
// update directory of its own.
type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	st      *store.Store
	srv     *server.Server
	h       http.Handler
	dir     string
	appsDir string
	updDir  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	// The pool's search path is the app's half first and Core second; the
	// portal's tables are found in the second, and the first is free for a
	// stand-in app's tables (users_test.go).
	pool := testdb.New(t, testdb.Options{App: "burrow-test"})
	dir := t.TempDir()
	e := &env{t: t, pool: pool, st: store.New(pool), dir: dir, appsDir: filepath.Join(dir, "apps.d"), updDir: filepath.Join(dir, "update")}
	for _, d := range []string{e.appsDir, filepath.Join(e.updDir, "requests"), filepath.Join(e.updDir, "status"), filepath.Join(e.updDir, "log")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	reg := registry.New(e.appsDir, filepath.Join(dir, "burrow.conf"))
	reg.Logf = t.Logf
	e.srv = &server.Server{
		St: e.st, Reg: reg, Updates: updates.Dir(e.updDir),
		Info:      server.Info{Version: "0.1.0", Date: "2026-11-30", Build: "test"},
		FailDelay: -1,
		Static: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "portal page %s", r.URL.Path)
		}),
	}
	e.h = e.srv.Handler()
	return e
}

// addApp registers an app and, when h is not nil, serves it on a unix
// socket in the test's directory.
func (e *env) addApp(name string, h http.Handler, extra string) {
	e.t.Helper()
	sock := filepath.Join(e.dir, name+".sock")
	conf := fmt.Sprintf("NAME=%s\nSOCKET=%s\nUNIT=%s.service\n%s\n", name, sock, name, extra)
	if err := os.WriteFile(filepath.Join(e.appsDir, name+".conf"), []byte(conf), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.srv.Reg.Reload()
	if h == nil {
		return
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		e.t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	e.t.Cleanup(func() { srv.Close() })
}

// browser is one client of the portal, keeping its session cookie the way
// a browser would.
type browser struct {
	t      *testing.T
	h      http.Handler
	cookie string // the session token; "" = logged out
}

func (e *env) browser() *browser { return &browser{t: e.t, h: e.h} }

// do sends a request; headers are "Name: value" strings.
func (b *browser) do(method, path string, body any, headers ...string) (int, jmap, *httptest.ResponseRecorder) {
	b.t.Helper()
	var rd *strings.Reader
	switch v := body.(type) {
	case nil:
		rd = strings.NewReader("")
	case string:
		rd = strings.NewReader(v)
	default:
		js, _ := json.Marshal(v)
		rd = strings.NewReader(string(js))
	}
	req := httptest.NewRequest(method, "https://burrow.lan"+path, rd)
	if b.cookie != "" {
		req.AddCookie(&http.Cookie{Name: server.SessionCookie, Value: b.cookie})
	}
	for _, h := range headers {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Add(k, v)
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == server.SessionCookie {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
				b.t.Errorf("%s %s: session cookie %+v should be HttpOnly, Secure, SameSite=Strict, Path=/", method, path, c)
			}
			if c.MaxAge < 0 || c.Value == "" {
				b.cookie = ""
			} else {
				b.cookie = c.Value
			}
		}
	}
	var obj jmap
	_ = json.Unmarshal(rec.Body.Bytes(), &obj)
	return rec.Code, obj, rec
}

func (b *browser) must(want int, method, path string, body any, headers ...string) jmap {
	b.t.Helper()
	code, obj, rec := b.do(method, path, body, headers...)
	if code != want {
		b.t.Fatalf("%s %s: status %d, want %d: %s", method, path, code, want, rec.Body.String())
	}
	return obj
}

// list is must for an endpoint that answers with an array.
func (b *browser) list(method, path string, body any) []jmap {
	b.t.Helper()
	code, _, rec := b.do(method, path, body)
	if code/100 != 2 {
		b.t.Fatalf("%s %s: status %d: %s", method, path, code, rec.Body.String())
	}
	var out []jmap
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		b.t.Fatalf("%s %s: not a JSON array: %s", method, path, rec.Body.String())
	}
	return out
}

// firstUser makes the installation's first user (an admin) and returns
// their logged-in browser and id.
func (e *env) firstUser(name, pw string) (*browser, string) {
	e.t.Helper()
	b := e.browser()
	me := b.must(http.StatusCreated, "POST", "/api/auth/first-user", jmap{"name": name, "password": pw})["user"].(jmap)
	return b, jsonID(me["id"])
}

// person adds a user through the admin and logs them in with a first password.
func (e *env) person(admin *browser, name, pw string) (*browser, string) {
	e.t.Helper()
	u := admin.must(http.StatusCreated, "POST", "/api/users", jmap{"name": name})
	b := e.browser()
	b.must(http.StatusOK, "POST", "/api/auth/first-password", jmap{"user_id": u["id"], "password": pw})
	return b, jsonID(u["id"])
}

func jsonID(v any) string { return fmt.Sprintf("%.0f", v.(float64)) }

func loginUsers(obj jmap) map[string]jmap {
	out := map[string]jmap{}
	for _, u := range obj["users"].([]any) {
		out[u.(jmap)["name"].(string)] = u.(jmap)
	}
	return out
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}
