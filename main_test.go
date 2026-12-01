package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRedirectToHTTPS(t *testing.T) {
	cases := []struct{ httpsAddr, host, url, want string }{
		{":443", "burrow.lan", "/squirrel/?a=1", "https://burrow.lan/squirrel/?a=1"},
		{"0.0.0.0:443", "burrow.lan:80", "/", "https://burrow.lan/"},
		{"127.0.0.1:8443", "127.0.0.1:8080", "/x", "https://127.0.0.1:8443/x"},
		{":8443", "[::1]:8080", "/x", "https://[::1]:8443/x"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "http://"+c.host+c.url, nil)
		rec := httptest.NewRecorder()
		redirectToHTTPS(c.httpsAddr).ServeHTTP(rec, req)
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != c.want {
			t.Errorf("%s via %s: %d %q, want %q", c.host+c.url, c.httpsAddr, rec.Code, rec.Header().Get("Location"), c.want)
		}
	}
}

func TestQuoteIdent(t *testing.T) {
	for in, want := range map[string]string{"core": `"core"`, "Core": `"core"`, `we"ird`: `"we""ird"`} {
		if got := quoteIdent(in); got != want {
			t.Errorf("quoteIdent(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestStateDir(t *testing.T) {
	t.Setenv("STATE_DIRECTORY", "")
	if got := stateDir("tls"); got != "tls" {
		t.Errorf("a plain run: %q", got)
	}
	// systemd lists every state directory of the unit; none of them is "the" one.
	t.Setenv("STATE_DIRECTORY", "/var/lib/burrow/tls:/var/lib/burrow/backups:/var/lib/burrow/update/requests")
	if got := stateDir("backups"); got != "/var/lib/burrow/backups" {
		t.Errorf("as a service: %q", got)
	}
}
