// Command burrow is the portal the home server's web tools live behind: it
// serves HTTPS, logs people in, and passes each registered app's requests on
// to it over a unix socket (docs/design.md).
//
// Usage:
//
//	burrow [-addr :443] [-http-addr :80] [-db postgres:///burrow?host=/var/run/postgresql] [-schema core]
//	       [-tls-cert FILE -tls-key FILE] [-tls-dir DIR] [-tls on|off] [-backup-dir DIR]
//	       [-apps-dir /etc/burrow/apps.d] [-conf /etc/burrow/burrow.conf] [-update-dir /var/lib/burrow/update]
//	       [-static DIR]
//	burrow token add -app APP -name NAME [-stdin]
//	burrow -version
//
// The flags default to the environment variables BURROW_ADDR,
// BURROW_HTTP_ADDR, BURROW_DATABASE_URL, BURROW_SCHEMA, BURROW_TLS_CERT,
// BURROW_TLS_KEY, BURROW_TLS_DIR, BURROW_TLS, BURROW_BACKUP_DIR,
// BURROW_APPS_DIR, BURROW_CONF, BURROW_UPDATE_DIR and BURROW_STATIC_DIR.
//
// On start the Core schema (users, sessions, API tokens) is brought up to
// date from the migrations built into the binary (core/migrations). A schema
// that already holds data is first dumped with pg_dump into the backup
// directory (-backup-dir; default /var/lib/burrow/backups as a service,
// else ./backups; "off" migrates without); if the dump fails the schema is
// left alone and the portal does not start.
//
// The portal speaks HTTPS, with the certificate and key given
// (-tls-cert/-tls-key, read again when the files are replaced) or else a
// self-signed certificate it makes on first start and keeps in -tls-dir
// (default /var/lib/burrow/tls as a service, else ./tls), so that a
// browser's exception for it lasts. Plain HTTP is redirected to https://:
// requests to the HTTPS port itself, and everything on -http-addr ("off" for
// no such listener). -tls off serves plain HTTP on -addr instead, only for
// behind something else that does the HTTPS (the session cookie is marked
// Secure, so browsers send it over https:// or to localhost only).
//
// "burrow token add" makes an API token for an app and prints it (the one
// time it can be seen); with -stdin it stores the token given on standard
// input instead (all of it, less surrounding white space), to carry over one
// an app used to keep itself. It takes -db and -schema like the portal, and
// fails when the app already has a token of that name.
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/db"
	"github.com/lopezec007/burrow/internal/portal/registry"
	"github.com/lopezec007/burrow/internal/portal/server"
	"github.com/lopezec007/burrow/internal/portal/store"
	"github.com/lopezec007/burrow/internal/portal/updates"
	"github.com/lopezec007/burrow/internal/tlsserve"
	"github.com/lopezec007/burrow/ui"
	"github.com/lopezec007/burrow/web"
)

//go:embed static
var staticFS embed.FS

// Version is the semantic version of this release and VersionDate the day it
// was cut. build is the git description, set via -ldflags "-X main.build=...".
const (
	Version     = "0.4.0"
	VersionDate = "2026-12-02"
)

var build = "dev"

const (
	defaultDSN    = "postgres:///burrow?host=/var/run/postgresql"
	defaultSchema = "core"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// stateDir is where the portal keeps something when nothing says otherwise:
// under /var/lib/burrow as a service, else under the working directory. (The
// unit names its directories itself, BURROW_TLS_DIR and so on; systemd's
// STATE_DIRECTORY lists several there, so it only says "this is a service".)
func stateDir(name string) string {
	if os.Getenv("STATE_DIRECTORY") != "" {
		return filepath.Join("/var/lib/burrow", name)
	}
	return name
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "token" {
		if err := tokenCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "burrow token:", err)
			os.Exit(1)
		}
		return
	}

	addr := flag.String("addr", envOr("BURROW_ADDR", ":443"), "listen address (HTTPS)")
	httpAddr := flag.String("http-addr", envOr("BURROW_HTTP_ADDR", ":80"), `listen address for plain HTTP, which only redirects to https:// ("off" = none)`)
	dsn := flag.String("db", envOr("BURROW_DATABASE_URL", defaultDSN), "PostgreSQL connection URL")
	schema := flag.String("schema", envOr("BURROW_SCHEMA", defaultSchema), "the schema the portal's tables live in")
	staticDir := flag.String("static", envOr("BURROW_STATIC_DIR", ""), "serve the portal's pages from this directory instead of the copy built into the binary (for development)")
	backupDir := flag.String("backup-dir", envOr("BURROW_BACKUP_DIR", stateDir("backups")), `where the schema is dumped before it is migrated ("off" = migrate without a backup)`)
	tlsCert := flag.String("tls-cert", envOr("BURROW_TLS_CERT", ""), "TLS certificate file (PEM, with any intermediates); default: a self-signed one in -tls-dir")
	tlsKey := flag.String("tls-key", envOr("BURROW_TLS_KEY", ""), "the TLS certificate's private key file (PEM)")
	tlsDir := flag.String("tls-dir", envOr("BURROW_TLS_DIR", stateDir("tls")), "where the self-signed certificate is made and kept when -tls-cert is not given")
	tlsMode := flag.String("tls", envOr("BURROW_TLS", "on"), `"on" serves HTTPS; "off" plain HTTP, only behind something else that does the HTTPS`)
	appsDir := flag.String("apps-dir", envOr("BURROW_APPS_DIR", "/etc/burrow/apps.d"), "the app registry: a <name>.conf (and <name>.svg) per app")
	conf := flag.String("conf", envOr("BURROW_CONF", "/etc/burrow/burrow.conf"), "the portal's own registry entry (the checkout it is updated from)")
	updateDir := flag.String("update-dir", envOr("BURROW_UPDATE_DIR", "/var/lib/burrow/update"), "where update requests are left for the updater and its status and logs are read")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("burrow %s (%s, build %s)\n", Version, VersionDate, build)
		return
	}
	if *tlsMode != "on" && *tlsMode != "off" {
		log.Fatalf(`-tls (BURROW_TLS) must be "on" or "off", not %q`, *tlsMode)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, *dsn, db.Options{App: "burrow", SearchPath: *schema})
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer pool.Close()
	// The installer makes the schema (owned by the portal's role); a
	// development database has none until the portal makes it here. Asked
	// first rather than CREATE ... IF NOT EXISTS, which wants the right to
	// create schemas even when there is nothing to create.
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = lower($1))`, *schema).Scan(&exists); err != nil {
		log.Fatalf("schema %s: %v", *schema, err)
	}
	if !exists {
		if _, err := pool.Exec(ctx, "CREATE SCHEMA "+quoteIdent(*schema)); err != nil {
			log.Fatalf("schema %s does not exist and could not be made: %v", *schema, err)
		}
	}

	// A schema in use is dumped to a file before it is changed; without the
	// dump there is no migration.
	m := core.Migrator()
	m.Before = func(ctx context.Context, current, target int) error {
		if *backupDir == "off" {
			log.Printf("migrating the %s schema from version %d to %d WITHOUT a backup (the backup directory is \"off\")", *schema, current, target)
			return nil
		}
		log.Printf("%s schema version %d is behind this build's %d: backing it up before migrating", *schema, current, target)
		path, err := db.Backup(ctx, *dsn, *backupDir, db.BackupOptions{
			Schema: *schema, Prefix: "burrow-pre-migration", Label: fmt.Sprintf("v%d", current), Keep: 5,
		})
		if err != nil {
			return fmt.Errorf("backup before migration failed, so nothing was changed: %w (fix this, or set BURROW_BACKUP_DIR=off to migrate without a backup)", err)
		}
		log.Printf("schema backed up to %s (restore with pg_restore; see README)", path)
		return nil
	}
	applied, err := m.Run(ctx, pool)
	if err != nil {
		log.Fatalf("migrate database: %v", err)
	}
	for _, name := range applied {
		log.Printf("applied schema migration %s", name)
	}

	var own fs.FS
	if *staticDir != "" {
		own = os.DirFS(*staticDir)
		log.Printf("serving the portal's pages from %s", *staticDir)
	} else if own, err = fs.Sub(staticFS, "static"); err != nil {
		log.Fatal(err)
	}
	// The shared front end sits under _ui/ beside the portal's own files,
	// as it does in every app.
	static := web.Mount(own, map[string]fs.FS{"_ui": ui.FS})

	srv := &server.Server{
		St:      store.New(pool),
		Reg:     registry.New(*appsDir, *conf),
		Updates: updates.Dir(*updateDir),
		Info:    server.Info{Version: Version, Date: VersionDate, Build: build},
		Static:  web.Static(static, *staticDir != ""),
	}
	for _, a := range srv.Reg.Apps() {
		log.Printf("app %s at /%s/ -> %s", a.Title, a.Name, a.Socket)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	scheme := "https"
	if *tlsMode == "off" {
		scheme = "http"
		log.Printf("WARNING: serving plain HTTP (BURROW_TLS=off): passwords and data cross the network unencrypted unless something in front does HTTPS")
	} else {
		cert, made, err := tlsserve.Certificate(*tlsCert, *tlsKey, *tlsDir)
		if err != nil {
			log.Fatalf("TLS certificate: %v", err)
		}
		if made {
			log.Printf("made a self-signed TLS certificate in %s", *tlsDir)
		}
		tlsCfg := &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
			NextProtos:   []string{"h2", "http/1.1"},
		}
		if *tlsCert == "" {
			log.Printf("self-signed TLS certificate, SHA-256 fingerprint %s (compare it with what the browser shows before accepting it)", tlsserve.Fingerprint(cert))
		} else {
			// A given certificate is renewed in place (deploy/burrow-cert.sh):
			// the files are looked at once a minute and loaded again when
			// changed, so a renewal needs no restart.
			rl, err := tlsserve.NewReloader(*tlsCert, *tlsKey)
			if err != nil {
				log.Fatalf("TLS certificate: %v", err)
			}
			tlsCfg.Certificates, tlsCfg.GetCertificate = nil, rl.GetCertificate
			log.Printf("TLS certificate from %s: %s", *tlsCert, tlsserve.Describe(rl.Current()))
			// A certificate the administrator supplies is one browsers are
			// meant to trust: have them insist on HTTPS. Never with the
			// self-signed one, where it would take away their "accept the
			// risk" button.
			srv.HSTS = true
		}
		ln = tlsserve.Listen(ln, tlsCfg)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// No read or write timeout: uploads to an app and its event streams
		// take as long as they take.
		//
		// A browser that has not accepted the self-signed certificate yet
		// aborts a handshake on every connection: not worth a log line each.
		ErrorLog: log.New(dropLines{"TLS handshake error"}, "", log.LstdFlags),
	}
	servers := []*http.Server{httpSrv}

	// Port 80 exists to send people on to https://.
	if *httpAddr != "off" && *httpAddr != "" && scheme == "https" {
		rln, err := net.Listen("tcp", *httpAddr)
		if err != nil {
			log.Fatalf("plain-HTTP listener: %v (set BURROW_HTTP_ADDR=off to do without it)", err)
		}
		redirect := &http.Server{Handler: redirectToHTTPS(*addr), ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, redirect)
		go func() {
			if err := redirect.Serve(rln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("plain-HTTP listener: %v", err)
			}
		}()
		log.Printf("redirecting http://%s to https", rln.Addr())
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, s := range servers {
			s.Shutdown(shutdownCtx)
		}
	}()

	log.Printf("burrow %s (%s) listening on %s://%s", Version, build, scheme, ln.Addr())
	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// redirectToHTTPS answers every request with a redirect to the same URL on
// the HTTPS listener (httpsAddr; its port is left out when it is 443).
func redirectToHTTPS(httpsAddr string) http.Handler {
	_, port, _ := net.SplitHostPort(httpsAddr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if port != "" && port != "443" {
			host = net.JoinHostPort(host, port)
		}
		w.Header().Set("Connection", "close")
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}

// quoteIdent quotes a name for use as an SQL identifier. The schema is
// looked for in lower case, as an unquoted name would be.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(strings.ToLower(name), `"`, `""`) + `"`
}

// dropLines writes log lines to stderr, except those containing its text.
type dropLines struct{ text string }

func (d dropLines) Write(p []byte) (int, error) {
	if strings.Contains(string(p), d.text) {
		return len(p), nil
	}
	return os.Stderr.Write(p)
}

// tokenCommand is "burrow token add": for installers, and for an
// administrator at a shell.
func tokenCommand(args []string) error {
	if len(args) == 0 || args[0] != "add" {
		return errors.New("usage: burrow token add -app APP -name NAME [-stdin] [-db URL] [-schema NAME]")
	}
	fs := flag.NewFlagSet("burrow token add", flag.ContinueOnError)
	app := fs.String("app", "", "the app the token is for")
	name := fs.String("name", "", "what will use the token")
	stdin := fs.Bool("stdin", false, "store the token read from standard input instead of making a new one")
	dsn := fs.String("db", envOr("BURROW_DATABASE_URL", defaultDSN), "PostgreSQL connection URL")
	schema := fs.String("schema", envOr("BURROW_SCHEMA", defaultSchema), "the schema the portal's tables live in")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if !registry.ValidName(*app) {
		return fmt.Errorf("-app %q is not an app's name", *app)
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, *dsn, db.Options{App: "burrow", SearchPath: *schema})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()
	st := store.New(pool)

	// A second token of the same name is refused: say which, for whoever
	// reads an installer's output.
	explain := func(err error) error {
		var ce *store.ConflictError
		if errors.As(err, &ce) {
			return fmt.Errorf("%s already has an API token named %q (revoke it under API tokens first, or choose another name)", *app, *name)
		}
		return err
	}
	if *stdin {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<16))
		if err != nil {
			return fmt.Errorf("read the token from standard input: %w", err)
		}
		value := strings.TrimSpace(string(data))
		if value == "" {
			return errors.New("no token on standard input")
		}
		if _, err := st.AddToken(ctx, *app, *name, value); err != nil {
			return explain(err)
		}
		fmt.Fprintf(os.Stderr, "stored the API token %q for %s\n", *name, *app)
		return nil
	}
	_, value, err := st.CreateToken(ctx, *app, *name)
	if err != nil {
		return explain(err)
	}
	fmt.Println(value)
	return nil
}
