package tlsserve

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSelfSignedIsKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	first, made, err := Certificate("", "", dir)
	if err != nil || !made {
		t.Fatalf("first start: made %v, %v", made, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "key.pem")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	again, made, err := Certificate("", "", dir)
	if err != nil || made || Fingerprint(again) != Fingerprint(first) {
		t.Fatalf("second start should reuse the certificate: made %v, %v", made, err)
	}
	if len(Fingerprint(first)) != 32*3-1 {
		t.Fatalf("fingerprint %q", Fingerprint(first))
	}
	// Given files are used as they are; one without the other is a mistake.
	if _, _, err := Certificate(filepath.Join(dir, "cert.pem"), "", ""); err == nil {
		t.Fatal("a certificate without its key should be refused")
	}
	given, made, err := Certificate(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), "/nonexistent")
	if err != nil || made || Fingerprint(given) != Fingerprint(first) {
		t.Fatalf("given files: %v", err)
	}
	// A damaged certificate is reported rather than silently replaced.
	os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("junk"), 0o644)
	if _, _, err := Certificate("", "", dir); err == nil {
		t.Fatal("a damaged certificate should be an error")
	}
}

func TestListenServesTLSAndRedirectsPlainHTTP(t *testing.T) {
	cert, _, err := Certificate("", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := Listen(raw, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello over "+r.Proto)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	addr := ln.Addr().String()

	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Get("https://" + addr + "/x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(string(body), "hello over HTTP/2") {
		t.Fatalf("https: %d %q", res.StatusCode, body)
	}

	res, err = client.Get("http://" + addr + "/ledger?x=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusPermanentRedirect || res.Header.Get("Location") != "https://"+addr+"/ledger?x=1" {
		t.Fatalf("plain http: %d, Location %q", res.StatusCode, res.Header.Get("Location"))
	}

	// A connection that sends nothing useful is simply closed; serving goes on.
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("garbage\r\n\r\n"))
	io.ReadAll(c)
	c.Close()
	if res, err := client.Get("https://" + addr + "/"); err != nil || res.StatusCode != 200 {
		t.Fatalf("after garbage: %v", err)
	}
}

func TestReloaderPicksUpRenewal(t *testing.T) {
	dir := t.TempDir()
	first, _, err := Certificate("", "", filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Certificate("", "", filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(dir, "a", "cert.pem"), filepath.Join(dir, "a", "key.pem")
	r, err := NewReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r.now = func() time.Time { return now }
	serving := func() string {
		c, err := r.GetCertificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		return Fingerprint(*c)
	}
	if serving() != Fingerprint(first) {
		t.Fatal("should serve the loaded certificate")
	}

	copyFile := func(from, to string, mod time.Time) {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, b, 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(to, mod, mod)
	}
	later := now.Add(time.Hour)

	// Only the certificate replaced so far (its key not yet): it does not load,
	// and the old pair keeps being served.
	copyFile(filepath.Join(dir, "b", "cert.pem"), certFile, later)
	now = now.Add(2 * time.Minute)
	if serving() != Fingerprint(first) {
		t.Fatal("a mismatched pair should leave the old certificate in use")
	}
	// The key follows; the next look (not before the interval) takes the new pair.
	copyFile(filepath.Join(dir, "b", "key.pem"), keyFile, later)
	now = now.Add(10 * time.Second)
	if serving() != Fingerprint(first) {
		t.Fatal("files are looked at no more than once a minute")
	}
	now = now.Add(time.Minute)
	if serving() != Fingerprint(second) {
		t.Fatal("the renewed certificate should be served")
	}
	// Files gone: the certificate in use stays.
	os.Remove(certFile)
	now = now.Add(2 * time.Minute)
	if serving() != Fingerprint(second) {
		t.Fatal("a missing file should leave the certificate in use")
	}
}
