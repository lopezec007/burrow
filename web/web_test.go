package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var bigJS = "// " + strings.Repeat("a module long enough to be worth compressing. ", 60) + "\n"

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><title>t</title>
<link rel="stylesheet" href="css/app.css">
<link rel="stylesheet" href="./_ui/css/base.css">
<link rel="icon" href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'/>">
<link rel="help" href="https://example.com/css/app.css">
<link rel="alternate" href="//example.com/css/app.css">
</head><body><a href="#/ledger">x</a><a href="sub/">sub</a><a href="sub/index.html">sub</a><img src="/img/receipt.png">
<script type="module" src="js/app.js"></script></body></html>`)},
		"css/app.css":         {Data: []byte("body { color: red; }\n")},
		"js/app.js":           {Data: []byte("import { a } from './state.js';\nimport {\n  b,\n} from './util.js';\nimport 'bare';\nimport { x } from 'https://example.com/x.js';\nimport { up } from '../../outside.js';\nconst p = () => import('./pages/one.js');\n" + bigJS)},
		"js/state.js":         {Data: []byte("import { c } from './util.js';\nexport const a = 1;\n")},
		"js/util.js":          {Data: []byte("export * from '../_ui/js/util.js';\nexport const b = 1, c = 2;\n")},
		"js/pages/one.js":     {Data: []byte("import { a } from '../state.js';\nimport { d } from '../lazy.js';\nimport { el } from '../../_ui/js/util.js';\n")},
		"js/lazy.js":          {Data: []byte("export const d = 1;\n")},
		"_ui/css/base.css":    {Data: []byte("body { margin: 0; }\n")},
		"_ui/js/util.js":      {Data: []byte("import { deep } from './deep/more.js';\nexport const el = 1;\n")},
		"_ui/js/deep/more.js": {Data: []byte("export const deep = 1;\n")},
		"img/receipt.png":     {Data: bytes.Repeat([]byte{0x89, 'P', 'N', 'G'}, 600)},
		"sub/dir/notes.txt":   {Data: []byte("hello")},
		"sub/index.html": {Data: []byte(`<!doctype html><html><head>
<link rel="stylesheet" href="../css/app.css">
<link rel="stylesheet" href="local.css">
</head><body><script src="../js/app.js" type="module"></script><script type="module" src="./sub.js"></script></body></html>`)},
		"sub/local.css": {Data: []byte("p { color: blue; }\n")},
		"sub/sub.js":    {Data: []byte("import { d } from '../js/lazy.js';\n")},
	}
}

func get(t *testing.T, h http.Handler, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(out)
}

func TestStaticETagAndNotModified(t *testing.T) {
	h := Static(testFS(), false)
	w := get(t, h, "GET", "/css/app.css", nil)
	if w.Code != 200 || w.Body.String() != "body { color: red; }\n" {
		t.Fatalf("GET = %d %q", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"`) || len(etag) < 10 {
		t.Fatalf("ETag = %q, want a strong validator", etag)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/css") {
		t.Errorf("Content-Type = %q", got)
	}
	w = get(t, h, "GET", "/css/app.css", map[string]string{"If-None-Match": etag})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("revalidation = %d with %d bytes, want 304 and none", w.Code, w.Body.Len())
	}
	w = get(t, h, "GET", "/css/app.css", map[string]string{"If-None-Match": `"other", W/` + etag})
	if w.Code != http.StatusNotModified {
		t.Errorf("list with a weak match = %d, want 304", w.Code)
	}
	w = get(t, h, "GET", "/css/app.css", map[string]string{"If-None-Match": `"stale"`})
	if w.Code != 200 {
		t.Errorf("stale validator = %d, want 200", w.Code)
	}
}

func TestStaticGzip(t *testing.T) {
	h := Static(testFS(), false)
	plain := get(t, h, "GET", "/js/app.js", nil)
	if plain.Header().Get("Content-Encoding") != "" {
		t.Fatal("compressed for a client that did not ask")
	}
	if plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("Vary = %q", plain.Header().Get("Vary"))
	}
	gz := get(t, h, "GET", "/js/app.js", map[string]string{"Accept-Encoding": "br, gzip"})
	if gz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("not compressed")
	}
	if gz.Body.Len() >= plain.Body.Len() {
		t.Errorf("gzip %d bytes, plain %d", gz.Body.Len(), plain.Body.Len())
	}
	if gunzip(t, gz.Body.Bytes()) != plain.Body.String() {
		t.Error("gzip body differs from the file")
	}
	if gz.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Error("both encodings share one strong ETag")
	}
	if gz.Header().Get("Content-Length") != strconv.Itoa(gz.Body.Len()) {
		t.Errorf("Content-Length = %s, body %d", gz.Header().Get("Content-Length"), gz.Body.Len())
	}
	// Either validator revalidates either encoding.
	w := get(t, h, "GET", "/js/app.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": plain.Header().Get("ETag")})
	if w.Code != http.StatusNotModified {
		t.Errorf("plain validator on a gzip request = %d", w.Code)
	}
	// q=0 refuses gzip.
	if w := get(t, h, "GET", "/js/app.js", map[string]string{"Accept-Encoding": "gzip;q=0"}); w.Header().Get("Content-Encoding") != "" {
		t.Error("compressed although gzip;q=0")
	}
	// Small files and binary files are sent as they are.
	if w := get(t, h, "GET", "/css/app.css", map[string]string{"Accept-Encoding": "gzip"}); w.Header().Get("Content-Encoding") != "" {
		t.Error("compressed a tiny file")
	}
	if w := get(t, h, "GET", "/img/receipt.png", map[string]string{"Accept-Encoding": "gzip"}); w.Header().Get("Content-Encoding") != "" || w.Header().Get("Vary") != "" {
		t.Error("compressed an image")
	}
}

func TestStaticHeadMethodsAndMissing(t *testing.T) {
	h := Static(testFS(), false)
	w := get(t, h, "HEAD", "/js/util.js", nil)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "0" {
		t.Errorf("HEAD = %d, %d bytes, length %q", w.Code, w.Body.Len(), w.Header().Get("Content-Length"))
	}
	if w := get(t, h, "POST", "/js/util.js", nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", w.Code)
	}
	for _, p := range []string{"/nope.js", "/js", "/js/", "/sub/dir", "/../index.html.bak"} {
		if w := get(t, h, "GET", p, nil); w.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, w.Code)
		}
	}
	if w := get(t, h, "GET", "/sub/dir/../dir/notes.txt", nil); w.Code != 200 || w.Body.String() != "hello" {
		t.Errorf("cleaned path = %d %q", w.Code, w.Body.String())
	}
}

func TestStaticVersionedURLs(t *testing.T) {
	h := Static(testFS(), false)
	page := get(t, h, "GET", "/", nil)
	if page.Code != 200 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET / = %d %s", page.Code, page.Header().Get("Content-Type"))
	}
	html := page.Body.String()
	hash := func(p string) string {
		etag := get(t, h, "GET", p, nil).Header().Get("ETag")
		return strings.Trim(etag, `"`)
	}
	for _, want := range []string{
		`href="css/app.css?v=` + hash("/css/app.css") + `"`,
		`href="./_ui/css/base.css?v=` + hash("/_ui/css/base.css") + `"`,
		`src="js/app.js?v=` + hash("/js/app.js") + `"`,
		`"./js/lazy.js":"./js/lazy.js?v=` + hash("/js/lazy.js") + `"`,
		`"./js/pages/one.js":"./js/pages/one.js?v=` + hash("/js/pages/one.js") + `"`,
		`"./_ui/js/deep/more.js":"./_ui/js/deep/more.js?v=` + hash("/_ui/js/deep/more.js") + `"`,
		`<link rel="modulepreload" href="./js/state.js?v=` + hash("/js/state.js") + `">`,
		`<link rel="modulepreload" href="./js/util.js?v=` + hash("/js/util.js") + `">`,
		// What a module reaches through another directory is preloaded too.
		`<link rel="modulepreload" href="./_ui/js/util.js?v=` + hash("/_ui/js/util.js") + `">`,
		`<link rel="modulepreload" href="./_ui/js/deep/more.js?v=` + hash("/_ui/js/deep/more.js") + `">`,
		// A link from the root still gets its hash (it works while we are served at /).
		`src="/img/receipt.png?v=` + hash("/img/receipt.png") + `"`,
		// Not ours, or not a file: as they were.
		`href="#/ledger"`,
		`href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'/>"`,
		`href="https://example.com/css/app.css"`,
		`href="//example.com/css/app.css"`,
		// Other pages are asked for afresh each time.
		`href="sub/"`,
		`href="sub/index.html"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %s:\n%s", want, html)
		}
	}
	// Nothing written into the page says where we are served from.
	for _, bad := range []string{`"/js/`, `href="/js/`, `href="/css/`, `href="/_ui/`} {
		if strings.Contains(html, bad) {
			t.Errorf("page has the absolute %s:\n%s", bad, html)
		}
	}
	// Only static imports are preloaded: the page loaded with import() is not.
	if strings.Contains(html, `modulepreload" href="./js/pages/one.js`) || strings.Contains(html, `modulepreload" href="./js/lazy.js`) {
		t.Errorf("preloads a dynamically imported module:\n%s", html)
	}
	// Nor is the entry point itself, nor anything that is not a file of ours.
	if strings.Contains(html, `modulepreload" href="./js/app.js`) || strings.Contains(html, "outside.js") || strings.Contains(html, `"bare"`) {
		t.Errorf("preloads or maps what it should not:\n%s", html)
	}
	// The import map comes before the first link or script.
	if im, link := strings.Index(html, `<script type="importmap">`), strings.Index(html, `<link rel="stylesheet"`); im < 0 || im > link {
		t.Errorf("import map at %d, first stylesheet at %d", im, link)
	}

	v := hash("/js/state.js")
	if w := get(t, h, "GET", "/js/state.js?v="+v, nil); w.Header().Get("Cache-Control") != immutable {
		t.Errorf("current hash: Cache-Control = %q", w.Header().Get("Cache-Control"))
	}
	if w := get(t, h, "GET", "/js/state.js?v=0123456789abcdef", nil); w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("another hash: %d, Cache-Control = %q", w.Code, w.Header().Get("Cache-Control"))
	}
}

// A page in a directory of its own: what is written into it is relative to
// that directory, and the directory answers for the page.
func TestStaticPageInDirectory(t *testing.T) {
	h := Static(testFS(), false)
	hash := func(p string) string {
		return strings.Trim(get(t, h, "GET", p, nil).Header().Get("ETag"), `"`)
	}
	page := get(t, h, "GET", "/sub/", nil)
	if page.Code != 200 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /sub/ = %d %s", page.Code, page.Header().Get("Content-Type"))
	}
	html := page.Body.String()
	if same := get(t, h, "GET", "/sub/index.html", nil); same.Body.String() != html {
		t.Error("/sub/index.html differs from /sub/")
	}
	for _, want := range []string{
		`href="../css/app.css?v=` + hash("/css/app.css") + `"`,
		`href="local.css?v=` + hash("/sub/local.css") + `"`,
		`src="../js/app.js?v=` + hash("/js/app.js") + `"`,
		`src="./sub.js?v=` + hash("/sub/sub.js") + `"`,
		`"../js/lazy.js":"../js/lazy.js?v=` + hash("/js/lazy.js") + `"`,
		`"./sub.js":"./sub.js?v=` + hash("/sub/sub.js") + `"`,
		`"../_ui/js/util.js":"../_ui/js/util.js?v=` + hash("/_ui/js/util.js") + `"`,
		// Both scripts' imports, whichever order their attributes are in.
		`<link rel="modulepreload" href="../js/state.js?v=` + hash("/js/state.js") + `">`,
		`<link rel="modulepreload" href="../js/lazy.js?v=` + hash("/js/lazy.js") + `">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %s:\n%s", want, html)
		}
	}

	// Without the slash the page's links would lead elsewhere: a redirect,
	// relative, so it holds under any prefix.
	w := get(t, h, "GET", "/sub?x=1", nil)
	if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "sub/?x=1" {
		t.Errorf("GET /sub = %d to %q, want 308 to sub/?x=1", w.Code, w.Header().Get("Location"))
	}
	// A directory without a page is not found, with or without the slash.
	for _, p := range []string{"/js", "/js/", "/sub/dir", "/sub/dir/", "/css/app.css/"} {
		if w := get(t, h, "GET", p, nil); w.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, w.Code)
		}
	}
}

func TestRelative(t *testing.T) {
	for _, c := range []struct{ dir, target, want string }{
		{".", "js/app.js", "./js/app.js"},
		{".", "app.js", "./app.js"},
		{"sub", "js/app.js", "../js/app.js"},
		{"sub", "sub/sub.js", "./sub.js"},
		{"sub", "sub/deep/x.js", "./deep/x.js"},
		{"a/b", "a/c/x.js", "../c/x.js"},
		{"a/b", "x.js", "../../x.js"},
		{"a", "a", "../a"}, // a file named like the directory
	} {
		if got := relative(c.dir, c.target); got != c.want {
			t.Errorf("relative(%q, %q) = %q, want %q", c.dir, c.target, got, c.want)
		}
	}
}

// The shared front end mounted into an app's files is served, hashed and
// preloaded like the app's own.
func TestMount(t *testing.T) {
	app := testFS()
	shared := fstest.MapFS{}
	for name, f := range app {
		if rest, ok := strings.CutPrefix(name, "_ui/"); ok {
			shared[rest] = f
			delete(app, name)
		}
	}
	app["_ui/hidden.txt"] = &fstest.MapFile{Data: []byte("the mount hides this")}
	vendor := fstest.MapFS{"lib.js": {Data: []byte("export const lib = 1;\n")}}
	fsys := Mount(app, map[string]fs.FS{"_ui": shared, "vendor/deep": vendor})

	if err := fstest.TestFS(fsys, "index.html", "js/app.js", "_ui/css/base.css", "_ui/js/deep/more.js", "vendor/deep/lib.js", "sub/dir/notes.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(fsys, "_ui/hidden.txt"); err == nil {
		t.Error("a file of the base under the mount point shows through")
	}

	whole, mounted := Static(testFS(), false), Static(fsys, false)
	// The page is the plain tree's, with the second mount's module in its import map.
	page := get(t, mounted, "GET", "/", nil).Body.String()
	if !strings.Contains(page, `"./vendor/deep/lib.js":"./vendor/deep/lib.js?v=`) || !strings.Contains(page, `<link rel="modulepreload" href="./_ui/js/deep/more.js?v=`) ||
		!strings.Contains(page, `href="./_ui/css/base.css?v=`) {
		t.Errorf("the page over a mount:\n%s", page)
	}
	for _, p := range []string{"/_ui/css/base.css", "/_ui/js/util.js", "/_ui/js/deep/more.js"} {
		a, b := get(t, whole, "GET", p, nil), get(t, mounted, "GET", p, nil)
		if b.Code != 200 || a.Body.String() != b.Body.String() || a.Header().Get("ETag") != b.Header().Get("ETag") {
			t.Errorf("GET %s over a mount = %d %q (ETag %s), want what the plain tree gives (ETag %s)", p, b.Code, b.Body.String(), b.Header().Get("ETag"), a.Header().Get("ETag"))
		}
	}
	if w := get(t, mounted, "GET", "/vendor/deep/lib.js", nil); w.Code != 200 || w.Body.String() != "export const lib = 1;\n" {
		t.Errorf("a mount two levels down = %d %q", w.Code, w.Body.String())
	}
	if w := get(t, mounted, "GET", "/_ui/hidden.txt", nil); w.Code != 404 {
		t.Errorf("a hidden file = %d", w.Code)
	}

	for _, bad := range []string{".", "/_ui", "_ui/", "a/../b", ""} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Mount accepted the mount point %q", bad)
				}
			}()
			Mount(app, map[string]fs.FS{bad: shared})
		}()
	}
}

func TestStaticLive(t *testing.T) {
	fsys := testFS()
	h := Static(fsys, true)
	before := get(t, h, "GET", "/", nil).Body.String()
	etag := get(t, h, "GET", "/js/util.js", nil).Header().Get("ETag")

	fsys["js/util.js"] = &fstest.MapFile{Data: []byte("export const b = 2, c = 3;\n"), ModTime: time.Now()}
	w := get(t, h, "GET", "/js/util.js", map[string]string{"If-None-Match": etag})
	if w.Code != 200 || w.Body.String() != "export const b = 2, c = 3;\n" {
		t.Fatalf("after an edit = %d %q", w.Code, w.Body.String())
	}
	if after := get(t, h, "GET", "/", nil).Body.String(); after == before {
		t.Error("the page still names the old version")
	}
	fsys["js/new.js"] = &fstest.MapFile{Data: []byte("export {};\n")}
	if w := get(t, h, "GET", "/js/new.js", nil); w.Code != 200 {
		t.Errorf("a new file = %d", w.Code)
	}
}

// ---------------------------------------------------------------- Gzip

var bigJSON = `{"rows":[` + strings.TrimSuffix(strings.Repeat(`{"id":1,"description":"Groceries at the store"},`, 100), ",") + `]}`

func jsonHandler(body string, code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, body)
	})
}

func TestGzipJSON(t *testing.T) {
	h := Gzip(jsonHandler(bigJSON, 200))
	w := get(t, h, "GET", "/api/ledger", map[string]string{"Accept-Encoding": "gzip, deflate"})
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("= %d, Content-Encoding %q", w.Code, w.Header().Get("Content-Encoding"))
	}
	if w.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("Vary = %q", w.Header().Get("Vary"))
	}
	if w.Header().Get("Content-Length") != "" {
		t.Error("kept the uncompressed Content-Length")
	}
	if got := gunzip(t, w.Body.Bytes()); got != bigJSON {
		t.Errorf("round trip differs: %q", got)
	}
	if w.Body.Len() > len(bigJSON)/4 {
		t.Errorf("%d bytes from %d", w.Body.Len(), len(bigJSON))
	}

	// Written in small pieces, it is the same.
	pieces := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for i := 0; i < len(bigJSON); i += 7 {
			io.WriteString(w, bigJSON[i:min(i+7, len(bigJSON))])
		}
	}))
	w = get(t, pieces, "GET", "/", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "gzip" || gunzip(t, w.Body.Bytes()) != bigJSON {
		t.Error("piecewise writes")
	}
}

func TestGzipPassesThrough(t *testing.T) {
	cases := []struct {
		name   string
		h      http.Handler
		method string
		hdr    map[string]string
	}{
		{"no Accept-Encoding", jsonHandler(bigJSON, 200), "GET", nil},
		{"gzip refused", jsonHandler(bigJSON, 200), "GET", map[string]string{"Accept-Encoding": "gzip;q=0, identity"}},
		{"small body", jsonHandler(`{"ok":true}`, 200), "GET", map[string]string{"Accept-Encoding": "gzip"}},
		{"HEAD", jsonHandler(bigJSON, 200), "HEAD", map[string]string{"Accept-Encoding": "gzip"}},
		{"image", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(bytes.Repeat([]byte{0xff, 0xd8}, 2000))
		}), "GET", map[string]string{"Accept-Encoding": "gzip"}},
		{"pdf", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(bytes.Repeat([]byte("%PDF-1.7 "), 500))
		}), "GET", map[string]string{"Accept-Encoding": "gzip"}},
		{"already encoded", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "br")
			io.WriteString(w, bigJSON)
		}), "GET", map[string]string{"Accept-Encoding": "gzip"}},
	}
	for _, c := range cases {
		w := get(t, Gzip(c.h), c.method, "/api/x", c.hdr)
		if enc := w.Header().Get("Content-Encoding"); enc == "gzip" {
			t.Errorf("%s: compressed", c.name)
		}
	}
	// The receipt download: http.ServeContent, with and without a range.
	data := bytes.Repeat([]byte("receipt text "), 400)
	serve := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	w := get(t, serve, "GET", "/api/receipts/1", map[string]string{"Accept-Encoding": "gzip"})
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Length") != strconv.Itoa(len(data)) {
		t.Errorf("receipt: %d, encoding %q, %d bytes", w.Code, w.Header().Get("Content-Encoding"), w.Body.Len())
	}
	w = get(t, serve, "GET", "/api/receipts/1", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-9"})
	if w.Code != http.StatusPartialContent || w.Body.String() != string(data[:10]) {
		t.Errorf("range: %d %q", w.Code, w.Body.String())
	}
	// A text receipt (plain text is compressible) still downloads intact.
	text := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	w = get(t, text, "GET", "/api/receipts/2", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "gzip" || gunzip(t, w.Body.Bytes()) != string(data) {
		t.Error("text receipt")
	}
}

func TestGzipNoBody(t *testing.T) {
	for _, code := range []int{http.StatusNoContent, http.StatusNotModified} {
		h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
		}))
		w := get(t, h, "GET", "/", map[string]string{"Accept-Encoding": "gzip"})
		if w.Code != code || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%d: got %d, %d bytes, encoding %q", code, w.Code, w.Body.Len(), w.Header().Get("Content-Encoding"))
		}
	}
	// A handler that only sets a status.
	h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) }))
	if w := get(t, h, "GET", "/", map[string]string{"Accept-Encoding": "gzip"}); w.Code != http.StatusCreated {
		t.Errorf("status only: %d", w.Code)
	}
	// Error responses are compressed like any other.
	h = Gzip(jsonHandler(bigJSON, http.StatusBadRequest))
	if w := get(t, h, "GET", "/", map[string]string{"Accept-Encoding": "gzip"}); w.Code != 400 || gunzip(t, w.Body.Bytes()) != bigJSON {
		t.Errorf("400: %d", w.Code)
	}
}

func TestGzipFlushAndController(t *testing.T) {
	h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: one\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush through the controller: %v", err)
		}
		io.WriteString(w, "data: two\n\n")
	}))
	w := get(t, h, "GET", "/", map[string]string{"Accept-Encoding": "gzip"})
	if !w.Flushed {
		t.Error("never flushed")
	}
	if w.Header().Get("Content-Encoding") != "gzip" || gunzip(t, w.Body.Bytes()) != "data: one\n\ndata: two\n\n" {
		t.Errorf("stream: %q", w.Body.String())
	}

	// Over a real server (HTTP/1.1, chunked): the client sees the first event
	// before the handler finishes.
	release := make(chan struct{})
	srv := httptest.NewServer(Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "second\n")
	})))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := io.ReadFull(zr, buf); err != nil || string(buf) != "first\n" {
		t.Fatalf("first chunk: %q %v", buf, err)
	}
	close(release)
	rest, _ := io.ReadAll(zr)
	if string(rest) != "second\n" {
		t.Errorf("rest: %q", rest)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for hdr, want := range map[string]bool{
		"":                       false,
		"gzip":                   true,
		"GZIP":                   true,
		"deflate, gzip;q=0.5":    true,
		"gzip;q=0":               false,
		"gzip; q=0.0, br":        false,
		"*":                      true,
		"identity":               false,
		"br;q=1.0, gzip;q=0.001": true,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", hdr)
		if got := AcceptsGzip(r); got != want {
			t.Errorf("AcceptsGzip(%q) = %v", hdr, got)
		}
	}
}
