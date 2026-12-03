// Package app is what a program behind the Burrow portal needs to be one:
// where it listens, and who is asking.
//
// An app has no login of its own. The portal authenticates every request
// (a session cookie, or an API token on the paths the app says take one) and
// passes the result on in headers: X-Burrow-Auth ("session" or "token"),
// X-Burrow-User (the logged-in user's id) and X-Burrow-Token (the token's
// name). Guard turns those into an Identity and refuses a request without
// one.
//
// The headers are believed as they come. What makes that safe is the socket:
// in production an app listens on a unix socket in a directory only it and
// the portal can enter (/run/<app>/<app>.sock, mode 0660, the burrow user a
// member of the app's group), and the portal removes any X-Burrow-* header a
// client sent before adding its own. So nothing but the portal can speak to
// the app at all. On a TCP address that does not hold, anything that can
// reach the port can claim to be anyone, so a TCP address is for development
// and the e2e tests, together with Guard.DevUser, which makes every request
// one fixed user and ignores the headers.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// The headers the portal sets on every request it passes on.
const (
	HeaderAuth  = "X-Burrow-Auth"
	HeaderUser  = "X-Burrow-User"
	HeaderToken = "X-Burrow-Token"
)

// The ways a request can have been authenticated (Identity.Auth).
const (
	AuthSession = "session" // a logged-in browser, or an app on a signed-in phone (the portal tells both the same way)
	AuthToken   = "token"   // another program, with an API token issued for this app
	AuthDev     = "dev"     // Guard.DevUser: no portal in front
)

// Identity is who a request comes from.
type Identity struct {
	Auth   string // AuthSession, AuthToken or AuthDev
	UserID int64  // the logged-in user; 0 for a token
	Token  string // the API token's name; "" for a session
}

// unixPrefix marks an address as a unix socket's path: "unix:/run/x/x.sock".
const unixPrefix = "unix:"

// Listen opens the address a program serves on: "unix:/run/x/x.sock" for a
// unix socket (what an app behind the portal uses) or "host:port" for TCP
// (development). A socket file left behind by a process that is gone is
// removed first; one that something still answers on is an error, as is
// anything at the path that is not a socket. The new socket is given mode
// 0660: its owner and group, which is how the portal gets in.
func Listen(addr string) (net.Listener, error) {
	path, ok := strings.CutPrefix(addr, unixPrefix)
	if !ok {
		return net.Listen("tcp", addr)
	}
	if path == "" {
		return nil, errors.New(`listen address "unix:" has no path`)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("%s is in use: another process is listening on it", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove the stale socket: %w", err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The umask decided the mode it was made with (a service's is 0077:
	// tighter than this, so there is no moment at which it is too open).
	if err := os.Chmod(path, 0o660); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// IsUnix reports whether a listener is a unix socket: the only kind on which
// the portal's headers can be believed. A program listening on anything else
// without a dev user should say so in its log.
func IsUnix(ln net.Listener) bool { return ln.Addr().Network() == "unix" }

// Guard lets through only requests that say who they are from.
type Guard struct {
	// DevUser, when > 0, makes every request this user (Auth "dev") and
	// ignores the portal's headers: for development and the e2e tests, where
	// there is no portal.
	DevUser int64
	// Public lists exact paths served without an identity. "/api/version"
	// always is: the portal asks for it over the socket to see that the app
	// is up and what it runs.
	Public []string
}

type ctxKey struct{}

// From returns the identity Guard found for the request, if any (a public
// path may have none).
func From(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// identify reads the portal's headers. A request whose headers do not add up
// to an identity has none.
func (g Guard) identify(r *http.Request) (Identity, bool) {
	if g.DevUser > 0 {
		return Identity{Auth: AuthDev, UserID: g.DevUser}, true
	}
	switch r.Header.Get(HeaderAuth) {
	case AuthSession:
		id, err := strconv.ParseInt(r.Header.Get(HeaderUser), 10, 64)
		if err != nil || id <= 0 {
			return Identity{}, false
		}
		return Identity{Auth: AuthSession, UserID: id}, true
	case AuthToken:
		name := r.Header.Get(HeaderToken)
		if name == "" {
			return Identity{}, false
		}
		return Identity{Auth: AuthToken, Token: name}, true
	}
	return Identity{}, false
}

// Wrap returns next behind the guard: the request's identity is in its
// context (From), and a request without one is answered 401 unless its path
// is public.
func (g Guard) Wrap(next http.Handler) http.Handler {
	public := map[string]bool{"/api/version": true}
	for _, p := range g.Public {
		public[p] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := g.identify(r)
		if ok {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
		} else if !public[r.URL.Path] {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "not logged in"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// shutdownGrace is how long requests in flight get to finish when the
// program is told to stop; a connection still open then (a stream of
// server-sent events) is closed.
const shutdownGrace = 5 * time.Second

// Serve answers requests on ln with h until ctx is done, then shuts down
// gracefully and returns nil. Any other end of serving is the error returned.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	served := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
		case <-served: // serving ended by itself: nothing to shut down
			return
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			srv.Close()
		}
	}()
	err := srv.Serve(ln)
	close(served)
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// SecurityHeaders keeps other sites from framing the app (clickjacking),
// browsers from second-guessing content types, and the app's URLs out of
// other sites' Referer headers.
func SecurityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		h.ServeHTTP(w, r)
	})
}
