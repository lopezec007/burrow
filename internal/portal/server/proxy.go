package server

// The reverse proxy: /<app>/... goes to the app over its unix socket with
// the prefix removed and with who is asking added.
//
// Who is asking is one of:
//   - a logged-in browser (the session cookie): X-Burrow-Auth: session,
//     X-Burrow-User: <id>;
//   - an app on a signed-in phone, with the token its device minted for
//     this app ("Authorization: Bearer ba_...", store/devices.go), on any
//     path of the app: the device's user, told to the app exactly as a
//     browser's session is (X-Burrow-Auth: session, X-Burrow-User: <id>),
//     and the Authorization header is not passed on;
//   - a program with an API token ("Authorization: Bearer <token>") issued
//     for this app, on one of the paths the app says take a token
//     (TOKEN_PATHS): X-Burrow-Auth: token, X-Burrow-Token: <name>, and the
//     Authorization header is not passed on;
//   - nobody: a page is redirected to the portal's login (303 to
//     /?next=...), anything else gets 401.
//
// The app believes those headers because only the portal can reach its
// socket, so nothing the client sent may survive into them: every
// X-Burrow-* header of the incoming request is dropped, as is the session
// cookie (an app has no use for it, and should not be able to keep it).
//
// Responses are passed on as they arrive (server-sent events work) and
// request bodies as they come (uploads are the app's to limit).

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/lopezec007/burrow/internal/portal/registry"
	"github.com/lopezec007/burrow/internal/portal/store"
)

// identity is who the proxied request is made for.
type identity struct {
	auth   string // "session" or "token"
	userID int64
	token  string // the API token's name
}

// proxied is what the proxy's rewrite step needs to know about a request.
type proxied struct {
	app   registry.App
	who   identity
	strip bool // drop the Authorization header: the portal used it up
}

// bearer returns the token of an "Authorization: Bearer ..." header.
func bearer(r *http.Request) (string, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(tok), ok
}

func takesToken(app registry.App, rest string) bool {
	for _, p := range app.TokenPaths {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	return false
}

// wantsPage reports whether the request is a browser navigating to a page
// of the app (which can be sent to log in) rather than a call from one.
func wantsPage(r *http.Request, rest string) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if rest == "/api" || strings.HasPrefix(rest, "/api/") {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// serveApp answers /<app> and /<app>/...
func (s *Server) serveApp(w http.ResponseWriter, r *http.Request, app registry.App) {
	prefix := "/" + app.Name
	if r.URL.Path == prefix {
		// The app's page links to its files relatively: it must be asked
		// for with the slash.
		target := prefix + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	// The path is passed on as it came, and what the portal decides from it
	// (is this a token path?) must be what the app will see in it. So a path
	// that says one thing here and could say another there is not passed on
	// at all.
	if !plainPath(r.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad path: no . or .. segments, doubled slashes or encoded slashes"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	p := proxied{app: app}

	tok, hasBearer := bearer(r)
	// A phone's tokens are known by how they begin. An API token carried
	// over from elsewhere could begin the same way, so on a token path it is
	// looked up as one first, and only then judged as a phone's.
	fromPhone := hasBearer && (strings.HasPrefix(tok, store.AppTokenPrefix) || strings.HasPrefix(tok, store.DeviceTokenPrefix))
	if hasBearer && takesToken(app, rest) {
		// A program with a token: no session, no cookie, no cross-site question.
		name, err := s.St.TokenName(r.Context(), app.Name, tok)
		switch {
		case err == nil:
			p.who, p.strip = identity{auth: "token", token: name}, true
		case !errors.Is(err, store.ErrNotFound):
			writeErr(w, err)
			return
		case !fromPhone:
			unauthorizedToken(w, "wrong API token")
			return
		}
	}
	if p.who.auth == "" && fromPhone {
		// An app on a signed-in phone: its device's user, on every path of
		// this app. Like a program's token it comes with no cookie and no
		// cross-site question, and it is never left to fall back on a
		// cookie: a token that is no longer good says the phone is signed
		// out, whoever else might be logged in. The device's own token
		// (bd_...) opens no app at all, so it matches nothing here.
		userID, err := s.St.AppTokenUser(r.Context(), app.Name, tok)
		if errors.Is(err, store.ErrNotFound) {
			unauthorizedToken(w, "not signed in")
			return
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		p.who, p.strip = identity{auth: "session", userID: userID}, true
	}
	if p.who.auth == "" {
		if crossSite(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request refused"})
			return
		}
		r2, err := s.withSession(w, r)
		if err != nil {
			writeErr(w, err)
			return
		}
		r = r2
		u := currentUser(r)
		switch {
		case u != nil:
			p.who = identity{auth: "session", userID: u.ID}
		case wantsPage(r, rest):
			// The browser carries the fragment (#/ledger?...) over to the
			// login page by itself, and the login page hands it back.
			http.Redirect(w, r, "/?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		case takesToken(app, rest):
			unauthorizedToken(w, "log in, or send an API token (Authorization: Bearer ...)")
			return
		default:
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
			return
		}
	}
	s.conn(app).proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxIdentity, p)))
}

// plainPath reports whether a URL's path means the same to everyone who
// reads it: already clean (no "." or ".." segments, no doubled slashes; a
// trailing slash is fine), and with no slash, backslash or dot segment
// hidden in percent-encoding, which one reader decodes and another does not
// ("/api/v1/%2e%2e/ledger" is under /api/v1/ to one and is /api/ledger to
// the other).
func plainPath(u *url.URL) bool {
	p := u.Path
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") && clean != "/" {
		clean += "/"
	}
	if clean != p || strings.Contains(p, `\`) {
		return false
	}
	raw := strings.ToLower(u.EscapedPath())
	if strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c") {
		return false
	}
	if strings.Contains(raw, "%2e") {
		for _, seg := range strings.Split(strings.ReplaceAll(raw, "%2e", "."), "/") {
			if seg == "." || seg == ".." {
				return false
			}
		}
	}
	return true
}

func unauthorizedToken(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="burrow"`)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msg})
}

func (s *Server) newProxy(name string, tr http.RoundTripper) *httputil.ReverseProxy {
	prefix := "/" + name
	return &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1, // pass everything on at once: event streams, progress
		ErrorLog:      log.New(quiet{}, "", 0),
		Rewrite: func(pr *httputil.ProxyRequest) {
			in, out := pr.In, pr.Out
			p, _ := in.Context().Value(ctxIdentity).(proxied)

			out.URL.Scheme, out.URL.Host = "http", name
			out.URL.Path = strings.TrimPrefix(in.URL.Path, prefix)
			out.URL.RawPath = ""
			if raw, ok := strings.CutPrefix(in.URL.RawPath, prefix); ok {
				out.URL.RawPath = raw
			}
			out.Host = in.Host

			// Rewrite starts from a request without the client's X-Forwarded-*.
			pr.SetXForwarded()
			out.Header.Set("X-Forwarded-Prefix", prefix)

			for k := range out.Header {
				if strings.HasPrefix(http.CanonicalHeaderKey(k), "X-Burrow-") {
					out.Header.Del(k)
				}
			}
			out.Header.Set("X-Burrow-Auth", p.who.auth)
			switch p.who.auth {
			case "session":
				out.Header.Set("X-Burrow-User", strconv.FormatInt(p.who.userID, 10))
			case "token":
				out.Header.Set("X-Burrow-Token", p.who.token)
			}
			if p.strip {
				out.Header.Del("Authorization")
			}

			// Every cookie but the portal's own.
			cookies := in.Cookies()
			out.Header.Del("Cookie")
			for _, c := range cookies {
				if c.Name != SessionCookie {
					out.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
				}
			}
		},
		// The portal has set these on the response already (Server.headers);
		// an app that sets them too would have them sent twice.
		ModifyResponse: func(res *http.Response) error {
			for _, h := range []string{"X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Strict-Transport-Security"} {
				res.Header.Del(h)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return // the browser went away
			}
			p, _ := r.Context().Value(ctxIdentity).(proxied)
			title := p.app.Title
			if title == "" {
				title = name
			}
			// r is the request as it was sent on: its path is the app's already.
			log.Printf("proxy %s %s%s: %v", r.Method, prefix, r.URL.Path, err)
			msg := title + " is not running"
			if wantsPage(r, r.URL.Path) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprintf(w, downPage, html.EscapeString(msg), html.EscapeString(msg), html.EscapeString(p.app.Unit))
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		},
	}
}

// quiet drops the proxy's own log lines: its ErrorHandler says what matters.
type quiet struct{}

func (quiet) Write(p []byte) (int, error) { return len(p), nil }

// downPage is what a browser gets for an app that does not answer, in the
// shared look (the portal serves the shared front end under /_ui/).
const downPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <title>%s · Burrow</title>
  <link rel="stylesheet" href="/_ui/css/tokens.css">
  <link rel="stylesheet" href="/_ui/css/base.css">
  <style>.down { max-width: 34rem; margin: 15vh auto; padding: 0 16px; text-align: center; } .down p { color: var(--fg-muted); }</style>
</head>
<body>
  <main class="down">
    <h1>%s</h1>
    <p>Burrow could not reach it. On the server, <code>systemctl status %s</code> says why.</p>
    <p><a href="/">Burrow home</a> · <a href="">Try again</a></p>
  </main>
</body>
</html>
`
