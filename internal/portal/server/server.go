// Package server is the portal's HTTP side: its own JSON API under /api/
// (logging in, users, phones, API tokens, updates), the reverse proxy that puts
// each registered app under /<app>/, and the portal's pages for everything
// else.
//
// API conventions (docs/design.md has the reference):
//   - Requests and responses are JSON; errors are {"error": "message"} with
//     400 (invalid request), 401 (not logged in), 403 (not allowed), 404,
//     409 (the data forbids it) or 500.
//   - PATCH bodies are partial: absent keys are left alone, an explicit null
//     clears a nullable field.
//   - Logging in and GET /api/version and /api/session need no session;
//     everything else does, and managing users, tokens and updates needs an
//     admin. The /api/device routes are a signed-in phone's, and go by its
//     token instead (devices.go).
//   - A request that changes something is refused (403) when the browser
//     says it comes from another site. That holds for the proxied apps too,
//     so they do not repeat it.
package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lopezec007/burrow/internal/portal/registry"
	"github.com/lopezec007/burrow/internal/portal/store"
	"github.com/lopezec007/burrow/internal/portal/updates"
	"github.com/lopezec007/burrow/web"
)

// Info is what GET /api/version reports.
type Info struct {
	Version string `json:"version"`
	Date    string `json:"date"`
	Build   string `json:"build"`
}

// Server holds what the handlers need.
type Server struct {
	St      *store.Store
	Reg     *registry.Registry
	Updates updates.Dir
	Info    Info
	// Static serves the portal's own pages and the shared front end.
	Static http.Handler
	// HSTS tells browsers to insist on HTTPS from now on. Only with a
	// certificate browsers trust: with the self-signed one it would take
	// away their option to accept it.
	HSTS bool
	// FailDelay is the pause before answering a wrong password (0 = the
	// default; negative = none, for tests).
	FailDelay time.Duration

	limitOnce sync.Once
	limits    *loginLimiter

	apiOnce sync.Once
	apiMux  http.Handler

	connMu sync.Mutex
	conns  map[string]*appConn

	healthMu sync.Mutex
	health   map[string]appHealth
}

// Handler returns the portal: /api/ is its own API, /<app>/ a registered
// app, anything else its pages.
func (s *Server) Handler() http.Handler {
	return s.headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Printf("panic in %s %s: %v", r.Method, r.URL.Path, v)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
			}
		}()
		first, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if first == "api" {
			s.serveAPI(w, r)
			return
		}
		if app, ok := s.Reg.App(first); ok {
			s.serveApp(w, r, app)
			return
		}
		if s.Static != nil {
			s.Static.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

// headers keeps other sites from framing the portal or an app behind it
// (clickjacking) and browsers from second-guessing content types.
func (s *Server) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if s.HSTS && r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.ServeHTTP(w, r)
	})
}

// serveAPI answers the portal's own API.
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	s.apiOnce.Do(func() {
		mux := http.NewServeMux()
		for _, f := range registrars {
			f(s, mux)
		}
		mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such API endpoint: " + r.Method + " " + r.URL.Path})
		})
		s.apiMux = web.Gzip(mux)
	})
	// The device routes go by a bearer token alone, never by the cookie:
	// there is nothing there for a page of another site to ride on.
	if !devicePath(r.URL.Path) && crossSite(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request refused"})
		return
	}
	r, err := s.withSession(w, r)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.apiMux.ServeHTTP(w, r)
}

var registrars []func(*Server, *http.ServeMux)

// register queues a function that adds routes to the API's mux; call it
// from init(). Each area of the API lives in its own file and adds its own.
func register(f func(*Server, *http.ServeMux)) { registrars = append(registrars, f) }

// user wraps a handler that needs someone logged in.
func (s *Server) user(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
			return
		}
		h(w, r)
	}
}

// admin wraps a handler that needs an admin.
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return s.user(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can do this"})
			return
		}
		h(w, r)
	})
}

// maxJSONBody bounds the JSON bodies of the portal's own API (what is
// proxied to an app is not limited here).
const maxJSONBody = 1 << 20

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, err error) {
	var ve *store.ValidationError
	var ce *store.ConflictError
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ve.Msg})
	case errors.As(err, &ce):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ce.Msg})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	case errors.As(err, &tooBig):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request is too large"})
	default:
		log.Printf("internal error: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	}
}

// pathID reads the {id} path value as a positive integer.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// decode reads a JSON body into v, rejecting unknown fields and trailing data.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return store.Invalid("invalid JSON body: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return store.Invalid("invalid JSON body: unexpected data after the object")
	}
	return nil
}

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, s.Info)
		})
	})
}
