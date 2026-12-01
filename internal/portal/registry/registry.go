// Package registry reads the list of apps the portal serves: one
// <name>.conf file per app in a directory (/etc/burrow/apps.d), put there
// by the app's own installer, with <name>.svg beside it as the app's icon.
//
// A file is KEY=VALUE lines, "#" comments and optional double quotes around
// a value. It is parsed, never executed: the same file is read by the
// updater's shell script, and neither treats it as code.
//
//	NAME=squirrel                         must equal the file's base name
//	TITLE=Squirrel
//	DESCRIPTION="Personal finance"
//	SOCKET=/run/squirrel/squirrel.sock    where the app listens
//	UNIT=squirrel.service
//	BINARY=/usr/local/bin/squirrel
//	REPO=/home/someone/Git/squirrel       the checkout the updater updates
//	TOKEN_PATHS="/api/v1/"                paths within the app that take an API token
//	ORDER=20                              position in the launcher (apps without one come last, by title)
//
// The portal's own entry (/etc/burrow/burrow.conf) has the same shape; it
// names the checkout the portal itself is updated from.
//
// The directory is looked at again when it is used, at most once a second,
// and read again when a file's name, size or time has changed: installing an
// app needs no restart of the portal. A file that does not hold up is left
// out with the reason logged, and the others still serve.
package registry

import (
	"bufio"
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App is one registered app (or the portal itself, see Self).
type App struct {
	Name        string
	Title       string
	Description string
	Socket      string
	Unit        string
	Binary      string
	Repo        string
	TokenPaths  []string // each starts with "/"; a request path within the app that begins with one may carry an API token
	Order       int
	Icon        string // the SVG file's text; "" when the app has none
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// reserved are the portal's own top-level paths, which an app cannot be
// named after.
var reserved = map[string]bool{
	"api": true, "_ui": true, "css": true, "js": true, "img": true, "static": true, "burrow": true,
	"login": true, "logout": true, "favicon.ico": true, "robots.txt": true,
}

// ValidName reports whether name can be an app's: the pattern, and not one
// of the portal's own paths.
func ValidName(name string) bool { return nameRE.MatchString(name) && !reserved[name] }

// defaultOrder puts an app that gives no ORDER after those that do.
const defaultOrder = 1000

// maxIcon bounds an icon file: it travels in the session's JSON.
const maxIcon = 64 << 10

// Registry is the apps directory and the portal's own entry, kept current.
type Registry struct {
	dir  string
	self string

	mu      sync.Mutex
	checked time.Time
	sig     string
	apps    []App
	byName  map[string]App
	selfApp App
	// Logf reports files that were left out; log.Printf unless replaced (tests).
	Logf func(format string, args ...any)
}

// New makes a registry over the apps directory and the portal's own conf
// file. Neither needs to exist: a missing directory is no apps.
func New(appsDir, selfConf string) *Registry {
	return &Registry{dir: appsDir, self: selfConf, Logf: log.Printf}
}

// recheckEvery is how often, at most, the directory is looked at for changes.
const recheckEvery = time.Second

// Apps lists the registered apps, by ORDER and then title.
func (r *Registry) Apps() []App {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	return append([]App(nil), r.apps...)
}

// App finds a registered app by name.
func (r *Registry) App(name string) (App, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	a, ok := r.byName[name]
	return a, ok
}

// Self is the portal's own entry: what its conf file says, with the name
// and title filled in ("burrow", "Burrow") whatever it says or lacks.
func (r *Registry) Self() App {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	return r.selfApp
}

// Reload looks at the directory now rather than within the second: for a
// caller that has just changed it.
func (r *Registry) Reload() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checked = time.Time{}
	r.refresh()
}

// refresh reads the directory again when it has changed. Called with mu held.
func (r *Registry) refresh() {
	if !r.checked.IsZero() && time.Since(r.checked) < recheckEvery {
		return
	}
	r.checked = time.Now()
	sig := r.signature()
	if sig == r.sig && r.byName != nil {
		return
	}
	r.sig = sig
	r.load()
}

// signature is the names, sizes and times of the files that matter; any
// change to one of them changes it.
func (r *Registry) signature() string {
	var b strings.Builder
	entries, _ := os.ReadDir(r.dir)
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); ext != ".conf" && ext != ".svg" {
			continue
		}
		if fi, err := e.Info(); err == nil {
			fmt.Fprintf(&b, "%s|%d|%d\n", e.Name(), fi.Size(), fi.ModTime().UnixNano())
		}
	}
	if fi, err := os.Stat(r.self); err == nil {
		fmt.Fprintf(&b, "self|%d|%d\n", fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

func (r *Registry) load() {
	r.apps, r.byName = nil, map[string]App{}
	entries, err := os.ReadDir(r.dir)
	if err != nil && !os.IsNotExist(err) {
		r.Logf("apps directory %s: %v", r.dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".conf" {
			continue
		}
		path := filepath.Join(r.dir, e.Name())
		a, err := readApp(path)
		if err != nil {
			r.Logf("app registry: leaving out %s: %v", path, err)
			continue
		}
		r.apps = append(r.apps, a)
		r.byName[a.Name] = a
	}
	sort.SliceStable(r.apps, func(i, j int) bool {
		a, b := r.apps[i], r.apps[j]
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if at, bt := strings.ToLower(a.Title), strings.ToLower(b.Title); at != bt {
			return at < bt
		}
		return a.Name < b.Name
	})

	r.selfApp = App{Name: "burrow", Title: "Burrow"}
	if data, err := os.ReadFile(r.self); err == nil {
		if kv, err := ParseConf(data); err != nil {
			r.Logf("%s: %v", r.self, err)
		} else {
			r.selfApp.Unit, r.selfApp.Binary, r.selfApp.Repo = kv["UNIT"], kv["BINARY"], kv["REPO"]
			if t := kv["TITLE"]; t != "" {
				r.selfApp.Title = t
			}
		}
	}
}

// readApp reads and checks one app's conf file, and its icon if it has one.
func readApp(path string) (App, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return App{}, err
	}
	kv, err := ParseConf(data)
	if err != nil {
		return App{}, err
	}
	base := strings.TrimSuffix(filepath.Base(path), ".conf")
	a := App{
		Name: kv["NAME"], Title: kv["TITLE"], Description: kv["DESCRIPTION"], Socket: kv["SOCKET"],
		Unit: kv["UNIT"], Binary: kv["BINARY"], Repo: kv["REPO"], Order: defaultOrder,
	}
	switch {
	case a.Name == "":
		return App{}, fmt.Errorf("NAME is missing")
	case a.Name != base:
		return App{}, fmt.Errorf("NAME=%s does not match the file's name (%s.conf)", a.Name, base)
	case !nameRE.MatchString(a.Name):
		return App{}, fmt.Errorf("NAME=%s: an app's name is a lower-case letter followed by up to 30 lower-case letters, digits or hyphens", a.Name)
	case reserved[a.Name]:
		return App{}, fmt.Errorf("NAME=%s is one of the portal's own paths", a.Name)
	case !filepath.IsAbs(a.Socket):
		return App{}, fmt.Errorf("SOCKET=%q must be an absolute path", a.Socket)
	}
	if a.Title == "" {
		a.Title = strings.ToUpper(a.Name[:1]) + a.Name[1:]
	}
	for _, p := range strings.Fields(kv["TOKEN_PATHS"]) {
		if !strings.HasPrefix(p, "/") {
			return App{}, fmt.Errorf("TOKEN_PATHS: %q must start with /", p)
		}
		a.TokenPaths = append(a.TokenPaths, p)
	}
	if o := kv["ORDER"]; o != "" {
		n, err := strconv.Atoi(o)
		if err != nil {
			return App{}, fmt.Errorf("ORDER=%q is not a number", o)
		}
		a.Order = n
	}
	icon := strings.TrimSuffix(path, ".conf") + ".svg"
	if fi, err := os.Stat(icon); err == nil && fi.Size() <= maxIcon {
		if svg, err := os.ReadFile(icon); err == nil && bytes.Contains(svg, []byte("<svg")) {
			a.Icon = strings.TrimSpace(string(svg))
		}
	}
	return a, nil
}

var keyRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// ParseConf reads KEY=VALUE lines. Blank lines and lines starting with "#"
// are skipped; a value may be wrapped in double quotes (with \" and \\
// inside), and an unquoted value ends at a "#" that follows white space. A
// later line for the same key wins.
func ParseConf(data []byte) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !keyRE.MatchString(key) {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", n)
		}
		val = strings.TrimSpace(val)
		if strings.HasPrefix(val, `"`) {
			v, err := unquote(val)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", n, err)
			}
			val = v
		} else {
			for _, sep := range []string{" #", "\t#"} {
				if i := strings.Index(val, sep); i >= 0 {
					val = strings.TrimSpace(val[:i])
				}
			}
		}
		out[key] = val
	}
	return out, sc.Err()
}

// unquote reads a double-quoted value; what follows the closing quote may
// only be white space or a comment.
func unquote(s string) (string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			if i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				i++
				b.WriteByte(s[i])
			} else {
				b.WriteByte(c)
			}
		case '"':
			rest := strings.TrimSpace(s[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return "", fmt.Errorf("unexpected text after the closing quote")
			}
			return b.String(), nil
		default:
			b.WriteByte(c)
		}
	}
	return "", fmt.Errorf("a quoted value is not closed")
}
