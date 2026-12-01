package server

// The registered apps as the portal reaches them: one connection pool per
// app over its unix socket (used by the proxy and by the health check), and
// whether each is up and what it runs, asked for with GET /api/version
// straight over the socket and remembered for a few seconds.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"time"

	"github.com/lopezec007/burrow/internal/portal/registry"
)

// appConn is how the portal talks to one app.
type appConn struct {
	socket string
	tr     *http.Transport
	proxy  *httputil.ReverseProxy
}

// conn returns the app's connection, made on first use and made again when
// the registry gives the app another socket.
func (s *Server) conn(app registry.App) *appConn {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if s.conns == nil {
		s.conns = map[string]*appConn{}
	}
	if c := s.conns[app.Name]; c != nil {
		if c.socket == app.Socket {
			return c
		}
		c.tr.CloseIdleConnections()
	}
	socket := app.Socket
	c := &appConn{socket: socket, tr: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
		// The app's answers go to the browser as they are: no second
		// compression, and none undone, on the way.
		DisableCompression: true,
	}}
	c.proxy = s.newProxy(app.Name, c.tr)
	s.conns[app.Name] = c
	return c
}

// appHealth is whether an app answered, and with what version.
type appHealth struct {
	Up      bool
	Version string
	at      time.Time
	socket  string
}

const (
	healthFor     = 5 * time.Second
	healthTimeout = 700 * time.Millisecond
)

// healthOf asks each app for its version (in parallel, a short wait each),
// or answers from what was learnt in the last few seconds. fresh asks every
// time: the Updates page watches for the moment an app comes back with its
// new version.
func (s *Server) healthOf(ctx context.Context, apps []registry.App, fresh bool) []appHealth {
	out := make([]appHealth, len(apps))
	var wg sync.WaitGroup
	for i, a := range apps {
		s.healthMu.Lock()
		h, ok := s.health[a.Name]
		s.healthMu.Unlock()
		if !fresh && ok && h.socket == a.Socket && time.Since(h.at) < healthFor {
			out[i] = h
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			h := s.askVersion(ctx, a)
			s.healthMu.Lock()
			if s.health == nil {
				s.health = map[string]appHealth{}
			}
			s.health[a.Name] = h
			s.healthMu.Unlock()
			out[i] = h
		}()
	}
	wg.Wait()
	return out
}

func (s *Server) askVersion(ctx context.Context, a registry.App) appHealth {
	h := appHealth{at: time.Now(), socket: a.Socket}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+a.Name+"/api/version", nil)
	if err != nil {
		return h
	}
	res, err := s.conn(a).tr.RoundTrip(req)
	if err != nil {
		return h
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return h
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&v); err != nil {
		return h
	}
	h.Up, h.Version = true, v.Version
	return h
}

// appEntry is an app as the session lists it, for the launcher and for the
// Burrow menu in every app's title bar.
type appEntry struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Href        string `json:"href"`
	Icon        string `json:"icon"` // the SVG's text; "" when the app has none
	Up          bool   `json:"up"`
	Version     string `json:"version"`
	// TakesTokens says whether the app has paths that take an API token
	// (the Tokens page offers only those apps).
	TakesTokens bool `json:"takes_tokens"`
}

func (s *Server) appList(ctx context.Context) []appEntry {
	apps := s.Reg.Apps()
	healths := s.healthOf(ctx, apps, false)
	out := make([]appEntry, len(apps))
	for i, a := range apps {
		out[i] = appEntry{
			Name: a.Name, Title: a.Title, Description: a.Description, Href: "/" + a.Name + "/",
			Icon: a.Icon, Up: healths[i].Up, Version: healths[i].Version, TakesTokens: len(a.TokenPaths) > 0,
		}
	}
	return out
}
