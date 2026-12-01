package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// whoami answers with the identity Guard found, or "nobody".
var whoami = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	id, ok := From(r.Context())
	if !ok {
		io.WriteString(w, "nobody")
		return
	}
	json.NewEncoder(w).Encode(id)
})

func ask(h http.Handler, path string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func identity(t *testing.T, w *httptest.ResponseRecorder) Identity {
	t.Helper()
	var id Identity
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &id); err != nil {
		t.Fatalf("%v: %s", err, w.Body.String())
	}
	return id
}

func TestGuard(t *testing.T) {
	h := Guard{Public: []string{"/api/open"}}.Wrap(whoami)

	if got := identity(t, ask(h, "/api/ref", map[string]string{HeaderAuth: "session", HeaderUser: "3"})); got != (Identity{Auth: AuthSession, UserID: 3}) {
		t.Errorf("a session: %+v", got)
	}
	// A token has a name and no user, whatever else the request carries.
	if got := identity(t, ask(h, "/api/v1/prices", map[string]string{HeaderAuth: "token", HeaderToken: "magpie", HeaderUser: "3"})); got != (Identity{Auth: AuthToken, Token: "magpie"}) {
		t.Errorf("a token: %+v", got)
	}

	for name, hdr := range map[string]map[string]string{
		"nothing":                 nil,
		"a user without the auth": {HeaderUser: "3"},
		"a session without user":  {HeaderAuth: "session"},
		"user zero":               {HeaderAuth: "session", HeaderUser: "0"},
		"a negative user":         {HeaderAuth: "session", HeaderUser: "-3"},
		"a user that is no id":    {HeaderAuth: "session", HeaderUser: "alex"},
		"a token without a name":  {HeaderAuth: "token"},
		"the dev kind, claimed":   {HeaderAuth: "dev", HeaderUser: "3"},
		"an unknown kind":         {HeaderAuth: "cookie", HeaderUser: "3"},
	} {
		w := ask(h, "/api/ref", hdr)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"error":"not logged in"`) ||
			w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s (%v)", name, w.Code, w.Body.String(), w.Header())
		}
	}

	// Public paths are served without an identity, and with one when there is one.
	for _, p := range []string{"/api/version", "/api/open"} {
		if w := ask(h, p, nil); w.Code != 200 || w.Body.String() != "nobody" {
			t.Errorf("GET %s without an identity: %d %s", p, w.Code, w.Body.String())
		}
	}
	if got := identity(t, ask(h, "/api/version", map[string]string{HeaderAuth: "session", HeaderUser: "7"})); got.UserID != 7 {
		t.Errorf("a public path with a session: %+v", got)
	}
	// Exact paths only.
	for _, p := range []string{"/api/version/", "/api/open/more", "/api/versions", "/x/api/version"} {
		if w := ask(h, p, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without an identity: %d", p, w.Code)
		}
	}
}

func TestGuardDevUser(t *testing.T) {
	h := Guard{DevUser: 2}.Wrap(whoami)
	want := Identity{Auth: AuthDev, UserID: 2}
	if got := identity(t, ask(h, "/api/ref", nil)); got != want {
		t.Errorf("no headers: %+v", got)
	}
	// The headers are ignored: there is no portal to have set them.
	if got := identity(t, ask(h, "/api/ref", map[string]string{HeaderAuth: "session", HeaderUser: "9"})); got != want {
		t.Errorf("a claimed session: %+v", got)
	}
	if got := identity(t, ask(h, "/api/v1/x", map[string]string{HeaderAuth: "token", HeaderToken: "magpie"})); got != want {
		t.Errorf("a claimed token: %+v", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	w := ask(SecurityHeaders(whoami), "/", nil)
	if h := w.Header(); h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("headers: %v", h)
	}
}

// socketClient speaks HTTP over the unix socket at path, as the portal does.
func socketClient(path string) *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}},
	}
}

// The whole path a request takes in production: the portal's headers over a
// unix socket, through the guard, and a graceful stop afterwards.
func TestUnixSocketRoundTrip(t *testing.T) {
	// A service's umask: the socket must come out group-accessible all the same.
	defer syscall.Umask(syscall.Umask(0o077))
	path := filepath.Join(t.TempDir(), "app.sock")
	ln, err := Listen("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	if !IsUnix(ln) {
		t.Error("IsUnix is false for a unix socket")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o660 {
		t.Fatalf("socket: %v, %v (want a socket of mode 0660)", info, err)
	}
	// While it is served, the address is taken.
	if _, err := Listen("unix:" + path); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("a second listener on a live socket: %v", err)
	}

	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, SecurityHeaders(Guard{}.Wrap(whoami))) }()

	client := socketClient(path)
	req, _ := http.NewRequest("GET", "http://app/api/me", nil)
	req.Header.Set(HeaderAuth, "session")
	req.Header.Set(HeaderUser, "5")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var id Identity
	if err := json.NewDecoder(res.Body).Decode(&id); err != nil || id != (Identity{Auth: AuthSession, UserID: 5}) {
		t.Errorf("over the socket: %+v, %v", id, err)
	}
	res.Body.Close()
	if res.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("no security headers over the socket")
	}
	res, err = client.Get("http://app/api/me")
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without the portal's headers: %v, %v", res, err)
	}
	res.Body.Close()
	client.CloseIdleConnections()

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve after a stop: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after its context was done")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the socket is still there after a graceful stop: %v", err)
	}
}

func TestListenStaleSocketAndOthers(t *testing.T) {
	dir := t.TempDir()

	// A socket whose process is gone (it did not get to clean up) is replaced.
	stale := filepath.Join(dir, "stale.sock")
	old, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	old.Close()
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("the stale socket should still be on disk: %v", err)
	}
	ln, err := Listen("unix:" + stale)
	if err != nil {
		t.Fatalf("over a stale socket: %v", err)
	}
	ln.Close()

	// Anything else at the path is left alone.
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen("unix:" + file); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("over a file: %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "precious" {
		t.Error("the file at the socket's path was touched")
	}
	if _, err := Listen("unix:"); err == nil {
		t.Error(`"unix:" without a path was accepted`)
	}
	if _, err := Listen("unix:" + filepath.Join(dir, "no", "such", "dir.sock")); err == nil {
		t.Error("a socket in a missing directory was accepted")
	}

	// TCP, for development.
	tcp, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	if IsUnix(tcp) {
		t.Error("IsUnix is true for a TCP listener")
	}
}

// Serve ends with the listener's error when serving stops by itself.
func TestServeListenerError(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), ln, whoami) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Serve on a closed listener returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve on a closed listener did not return")
	}
}
