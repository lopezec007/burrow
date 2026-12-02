// Command fakeapp is a stand-in for an app behind the portal, for the
// browser tests: it does what docs/design.md asks of an app (listens on a
// unix socket, trusts the portal's identity headers through app.Guard,
// serves its pages relatively with the shared front end under _ui/, reads
// the users from Core) and otherwise only says back what it was told.
//
//	fakeapp -addr unix:/tmp/x/fake.sock -db DSN -version-file FILE
//
// GET /api/version answers with the contents of -version-file ("1.0.0"
// until the file exists), so the stand-in updater can "install" a new one.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/app"
	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/db"
	"github.com/lopezec007/burrow/ui"
	"github.com/lopezec007/burrow/web"
)

//go:embed static
var staticFS embed.FS

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address (unix:/path or host:port)")
	dsn := flag.String("db", "", "PostgreSQL connection URL (the portal's database)")
	schema := flag.String("schema", "core", "the schema the portal's users are in")
	versionFile := flag.String("version-file", "", "a file holding the version to report")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The users come from Core, as they do for a real app. The portal may
	// still be starting (and migrating) when this does: connect on first use.
	var (
		poolOnce sync.Once
		pool     *pgxpool.Pool
		poolErr  error
	)
	users := func() (*pgxpool.Pool, error) {
		poolOnce.Do(func() { pool, poolErr = db.Open(ctx, *dsn, db.Options{App: "fakeapp", SearchPath: *schema}) })
		return pool, poolErr
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		version := "1.0.0"
		if b, err := os.ReadFile(*versionFile); err == nil && strings.TrimSpace(string(b)) != "" {
			version = strings.TrimSpace(string(b))
		}
		writeJSON(w, http.StatusOK, map[string]string{"version": version, "date": "2026-11-30", "build": "e2e"})
	})
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		id, _ := app.From(r.Context())
		if id.Auth == app.AuthToken {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
			return
		}
		p, err := users()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		u, err := core.UserByID(r.Context(), p, id.UserID)
		if errors.Is(err, core.ErrNoUser) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": u})
	})
	// What the portal passed on, for the tests to look at.
	echo := func(w http.ResponseWriter, r *http.Request) {
		id, _ := app.From(r.Context())
		if id.Auth == app.AuthToken && !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "tokens are for /api/v1/ only"})
			return
		}
		var cookies []string
		for _, c := range r.Cookies() {
			cookies = append(cookies, c.Name)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"auth": id.Auth, "user_id": id.UserID, "token": id.Token,
			"path": r.URL.Path, "prefix": r.Header.Get("X-Forwarded-Prefix"), "proto": r.Header.Get("X-Forwarded-Proto"),
			"authorization": r.Header.Get("Authorization"), "cookies": cookies,
		})
	}
	mux.HandleFunc("/api/whoami", echo)
	mux.HandleFunc("/api/v1/ping", echo)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
	})

	own, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatal(err)
	}
	static := web.Static(web.Mount(own, map[string]fs.FS{"_ui": ui.FS}), false)

	root := http.NewServeMux()
	root.Handle("/api/", app.Guard{}.Wrap(mux))
	root.Handle("/", static)

	ln, err := app.Listen(*addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("fakeapp listening on %s", ln.Addr())
	if err := app.Serve(ctx, ln, app.SecurityHeaders(root)); err != nil {
		log.Fatal(err)
	}
}
