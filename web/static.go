// Package web holds the HTTP plumbing around a program's handlers: serving
// the UI's static files (Static, with Mount to add the shared front end) and
// compressing responses (Gzip).
//
// Both are written for a slow link (a VPN: high latency, modest bandwidth),
// where the number of round trips matters more than anything else:
//
//   - Every file has a strong ETag (a hash of its content), so a browser
//     revalidating its copy gets a 304 instead of the file again.
//   - Text files are gzipped once, when they are loaded, not per request.
//   - HTML pages are rewritten as they are loaded so the browser need not ask
//     again at all: their links to the CSS and JS files carry the file's hash
//     (css/app.css?v=1a2b...), an import map does the same for every ES
//     module the scripts import, and a URL carrying the current hash is
//     served as cacheable forever (it names that exact content). So a
//     returning visitor asks for the page alone (a 304) and runs everything
//     else from its cache; after an upgrade the hashes change and the new
//     files are fetched. A page also lists its scripts' static imports as
//     <link rel="modulepreload">, so they are fetched in parallel instead of
//     one level of the import tree after another.
//
// Nothing here knows where the program is served from. An app is at / on a
// port of its own in development and under /<app>/ behind the portal, and
// does not know which: its pages link to their files relatively
// (href="css/app.css", src="js/app.js", import './util.js'), and what is
// written into a page is relative too, the import map's keys included (the
// browser resolves those against the page's URL).
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Static serves the files of fsys. With live set (a directory being
// edited, the -static flag) it notices changed files on the next request;
// otherwise (the copy built into the binary) the files are read once.
func Static(fsys fs.FS, live bool) http.Handler {
	s := &static{fsys: fsys, live: live}
	if !live {
		if err := s.load(); err != nil {
			log.Printf("static files: %v", err)
		}
	}
	return s
}

type asset struct {
	body     []byte
	gz       []byte // nil: not worth compressing
	hash     string // hex, a prefix of the content's SHA-256
	ctype    string
	modTime  time.Time
	size     int64
	imports  []string // ES modules: the files this one imports statically (asset names)
	compress bool
	page     bool // an HTML page: rewritten, and never linked to by hash
}

type static struct {
	fsys fs.FS
	live bool

	mu     sync.RWMutex
	assets map[string]*asset // by name, e.g. "js/app.js"
	sig    string            // live mode: names, sizes and times of the files loaded
}

// immutable is how long a URL carrying a file's hash may be cached: it names
// that exact content, so it never goes stale.
const immutable = "max-age=31536000, immutable"

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.live {
		if err := s.refresh(); err != nil {
			log.Printf("static files: %v", err)
		}
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	dir := name == "" || strings.HasSuffix(r.URL.Path, "/")
	if dir {
		name = path.Join(name, "index.html")
	}
	s.mu.RLock()
	a := s.assets[name]
	if a == nil && !dir && s.assets[name+"/index.html"] != nil {
		// A directory with a page of its own, asked for without the slash:
		// the page's relative links only work with it. The redirect is
		// relative as well, so it holds under whatever prefix we are served.
		s.mu.RUnlock()
		loc := path.Base(name) + "/"
		if r.URL.RawQuery != "" {
			loc += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	s.mu.RUnlock()
	if a == nil {
		http.NotFound(w, r)
		return
	}

	h := w.Header()
	if a.compress {
		h.Add("Vary", "Accept-Encoding")
	}
	if v := r.URL.Query().Get("v"); v != "" && v == a.hash {
		h.Set("Cache-Control", immutable)
	} else {
		// Without the hash in the URL the browser has to ask each time
		// whether its copy is current (the ETag makes that a 304).
		h.Set("Cache-Control", "no-cache")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	body, etag := a.body, `"`+a.hash+`"`
	gz := a.gz != nil && AcceptsGzip(r)
	if gz {
		body, etag = a.gz, `"`+a.hash+`-gz"`
	}
	h.Set("ETag", etag)
	if etagMatch(r.Header.Get("If-None-Match"), a.hash) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", a.ctype)
	if gz {
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

// etagMatch reports whether an If-None-Match header names either
// representation (plain or gzipped) of the content with this hash: the
// client's copy is current either way. Weak validators match too (a proxy
// may have weakened ours when it recompressed).
func etagMatch(header, hash string) bool {
	if header == "" {
		return false
	}
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == `"`+hash+`"` || t == `"`+hash+`-gz"` {
			return true
		}
	}
	return false
}

// refresh reloads every file when any was added, removed or changed since the
// last load (live mode). Walking a few dozen files costs next to nothing.
func (s *static) refresh() error {
	sig, err := s.signature()
	if err != nil {
		return err
	}
	s.mu.RLock()
	same := sig == s.sig && s.assets != nil
	s.mu.RUnlock()
	if same {
		return nil
	}
	return s.load()
}

func (s *static) signature() (string, error) {
	var b strings.Builder
	err := fs.WalkDir(s.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b.WriteString(p)
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(info.Size(), 10))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(info.ModTime().UnixNano(), 10))
		b.WriteByte('\n')
		return nil
	})
	return b.String(), err
}

// load reads every file: the others first, then the HTML pages, which are
// rewritten with the others' hashes.
func (s *static) load() error {
	sig, err := s.signature()
	if err != nil {
		return err
	}
	assets := map[string]*asset{}
	var pages []string
	err = fs.WalkDir(s.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		body, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			return err
		}
		a := &asset{body: body, modTime: info.ModTime(), size: info.Size(), ctype: contentType(p, body)}
		assets[p] = a
		if strings.HasSuffix(p, ".html") {
			a.page = true
			pages = append(pages, p)
			return nil
		}
		a.finish()
		if strings.HasSuffix(p, ".js") {
			a.imports = moduleImports(p, body)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range pages {
		a := assets[p]
		a.body = rewritePage(p, a.body, assets)
		a.finish()
	}
	s.mu.Lock()
	s.assets, s.sig = assets, sig
	s.mu.Unlock()
	return nil
}

// finish hashes the content and compresses it when that is worthwhile.
func (a *asset) finish() {
	sum := sha256.Sum256(a.body)
	a.hash = hex.EncodeToString(sum[:8])
	a.compress = compressible(a.ctype)
	a.gz = nil
	if a.compress && len(a.body) >= minGzipSize {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(a.body)
		zw.Close()
		if buf.Len() < len(a.body)*9/10 {
			a.gz = buf.Bytes()
		}
	}
}

func contentType(name string, body []byte) string {
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return http.DetectContentType(body)
}

// A static import or re-export: `import x from './a.js'`, `import './a.js'`,
// `export { y } from '../b.js'` (the import list may span lines).
var importRE = regexp.MustCompile(`(?m)^\s*(?:import|export)\s*(?:[^'";]*?\sfrom\s*)?['"]([^'"\n]+)['"]`)

// moduleImports lists the files (asset names) an ES module imports statically.
func moduleImports(name string, body []byte) []string {
	var out []string
	for _, m := range importRE.FindAllSubmatch(body, -1) {
		if p, ok := resolve(path.Dir(name), string(m[1]), true); ok {
			out = append(out, p)
		}
	}
	return out
}

// resolve turns a reference found in the file system's directory dir into
// the name of the file it means: "./a.js", "../b.js" and, in a page, plain
// "css/app.css" are relative to dir; "/css/app.css" is from the root (which
// only works while the program is served at /, but is understood). Anything
// else is not one of ours: a URL with a scheme or a host, a bare module
// specifier (module is set: in a script "a.js" is not "./a.js"), or a path
// that climbs out of the root.
func resolve(dir, ref string, module bool) (string, bool) {
	var p string
	switch {
	case strings.HasPrefix(ref, "//"):
		return "", false
	case strings.HasPrefix(ref, "/"):
		p = path.Clean(ref)[1:]
	case strings.HasPrefix(ref, "./"), strings.HasPrefix(ref, "../"):
		p = path.Join(dir, ref)
	case module, schemeRE.MatchString(ref):
		return "", false
	default:
		p = path.Join(dir, ref)
	}
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

// relative is the URL of the file named target as written in a page in the
// directory dir ("." for the root): "./js/app.js", "../css/app.css". Always
// with a leading "./" or "../", which is what makes an import map take it
// for a URL and not for a bare specifier.
func relative(dir, target string) string {
	var from []string
	if dir != "." && dir != "" {
		from = strings.Split(dir, "/")
	}
	to := strings.Split(target, "/")
	for len(from) > 0 && len(to) > 1 && from[0] == to[0] {
		from, to = from[1:], to[1:]
	}
	if len(from) == 0 {
		return "./" + strings.Join(to, "/")
	}
	return strings.Repeat("../", len(from)) + strings.Join(to, "/")
}

var (
	// href="css/app.css", src="js/app.js": possibly a link to one of our files.
	assetRefRE = regexp.MustCompile(`\b(href|src)="([^"?#]+)"`)
	// <script type="module" src="js/app.js">: a module entry point.
	moduleScriptRE = regexp.MustCompile(`<script\b[^>]*\btype="module"[^>]*\bsrc="([^"?#]+)"|<script\b[^>]*\bsrc="([^"?#]+)"[^>]*\btype="module"`)
	firstTagRE     = regexp.MustCompile(`(?i)<(?:link|script)\b|</head>`)
	// "https:", "data:", "mailto:": the reference is a URL in its own right.
	schemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// rewritePage puts the files' hashes into an HTML page's links to them, and
// adds an import map (every module's URL with its hash) and modulepreload
// links (what the page's module scripts import, all the way down) before the
// page's first link or script. name is the page's own, which its relative
// links are resolved against and the added ones are written relative to.
// Links to other pages are left alone: a page is asked for afresh each time.
func rewritePage(name string, page []byte, assets map[string]*asset) []byte {
	dir := path.Dir(name)
	find := func(ref string) (string, *asset) {
		p, ok := resolve(dir, ref, false)
		if !ok {
			return "", nil
		}
		if a := assets[p]; a != nil && !a.page {
			return p, a
		}
		return "", nil
	}
	var entries []string
	for _, m := range moduleScriptRE.FindAllSubmatch(page, -1) {
		if e, a := find(string(m[1]) + string(m[2])); a != nil {
			entries = append(entries, e)
		}
	}
	page = assetRefRE.ReplaceAllFunc(page, func(m []byte) []byte {
		sub := assetRefRE.FindSubmatch(m)
		_, a := find(string(sub[2]))
		if a == nil {
			return m
		}
		return []byte(string(sub[1]) + `="` + string(sub[2]) + "?v=" + a.hash + `"`)
	})

	imports := map[string]string{}
	for p, a := range assets {
		if strings.HasSuffix(p, ".js") {
			url := relative(dir, p)
			imports[url] = url + "?v=" + a.hash
		}
	}
	if len(imports) == 0 {
		return page
	}
	mapJSON, _ := json.Marshal(map[string]any{"imports": imports})
	var head bytes.Buffer
	head.WriteString(`<script type="importmap">`)
	head.Write(mapJSON)
	head.WriteString("</script>\n")
	for _, p := range closure(entries, assets) {
		head.WriteString(`<link rel="modulepreload" href="` + relative(dir, p) + "?v=" + assets[p].hash + "\">\n")
	}

	loc := firstTagRE.FindIndex(page)
	if loc == nil {
		return page
	}
	var out bytes.Buffer
	out.Write(page[:loc[0]])
	out.Write(head.Bytes())
	out.Write(page[loc[0]:])
	return out.Bytes()
}

// closure lists the modules the entry points import, directly or not
// (the entry points themselves excluded), sorted.
func closure(entries []string, assets map[string]*asset) []string {
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e] = true
	}
	var out []string
	stack := append([]string(nil), entries...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		a := assets[n]
		if a == nil {
			continue
		}
		for _, d := range a.imports {
			if !seen[d] && assets[d] != nil {
				seen[d] = true
				out = append(out, d)
				stack = append(stack, d)
			}
		}
	}
	sort.Strings(out)
	return out
}
