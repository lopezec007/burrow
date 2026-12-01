// Package tlsserve gives the service its HTTPS: the certificate (one the
// administrator supplies, or a self-signed one made on first start and kept,
// so a browser's exception for it lasts), and a listener that serves TLS
// and answers a plain-HTTP request on the same port with a redirect to
// https://.
package tlsserve

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Certificate loads certFile and keyFile when given (both or neither), or
// else the self-signed certificate kept in dir (cert.pem, key.pem), making
// it when there is none yet. made is true when it was just made.
func Certificate(certFile, keyFile, dir string) (cert tls.Certificate, made bool, err error) {
	if (certFile == "") != (keyFile == "") {
		return cert, false, errors.New("give both a certificate and its key, or neither")
	}
	if certFile != "" {
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		return cert, false, err
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if cert, err = tls.LoadX509KeyPair(certFile, keyFile); err == nil {
		return cert, false, nil
	}
	if _, statErr := os.Stat(certFile); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
		return cert, false, fmt.Errorf("%s: %w (delete it and its key to have a new one made)", certFile, err)
	}
	if err := selfSigned(certFile, keyFile); err != nil {
		return cert, false, err
	}
	cert, err = tls.LoadX509KeyPair(certFile, keyFile)
	return cert, err == nil, err
}

// selfSigned writes a new self-signed certificate for this machine's names
// and addresses, valid for ten years.
func selfSigned(certFile, keyFile string) error {
	if err := os.MkdirAll(filepath.Dir(certFile), 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "burrow"
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: host, Organization: []string{"Burrow (self-signed)"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	names := map[string]bool{}
	for _, n := range []string{host, "localhost"} {
		if n != "" && !names[n] {
			names[n] = true
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	tmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ipn.IP)
			}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// The key first, so a certificate on disk always has its key.
	if err := writeFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	return writeFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Fingerprint is the certificate's SHA-256 fingerprint as browsers show it
// (AB:CD:...), to compare before accepting a self-signed certificate.
func Fingerprint(cert tls.Certificate) string {
	if len(cert.Certificate) == 0 {
		return ""
	}
	sum := sha256.Sum256(cert.Certificate[0])
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// Listen wraps a TCP listener: connections that start a TLS handshake are
// returned as *tls.Conn with cfg (so http.Server.Serve speaks HTTPS and
// HTTP/2 over them), and a connection that sends a plain HTTP request
// instead gets a redirect to the same URL over https:// and is closed.
func Listen(inner net.Listener, cfg *tls.Config) net.Listener {
	l := &listener{inner: inner, cfg: cfg, conns: make(chan net.Conn), done: make(chan struct{})}
	go l.acceptLoop()
	return l
}

type listener struct {
	inner net.Listener
	cfg   *tls.Config
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	err   error // set before done is closed
}

func (l *listener) acceptLoop() {
	for {
		c, err := l.inner.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			l.once.Do(func() { l.err = err; close(l.done) })
			return
		}
		go l.sniff(c)
	}
}

// sniff looks at the first byte: a TLS handshake record starts with 0x16.
func (l *listener) sniff(c net.Conn) {
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	if err != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	pc := &peekedConn{Conn: c, r: br}
	if first[0] != 0x16 {
		redirect(pc)
		return
	}
	select {
	case l.conns <- tls.Server(pc, l.cfg):
	case <-l.done:
		c.Close()
	}
}

// redirect answers one plain HTTP request with a permanent redirect to https.
func redirect(c *peekedConn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	req, err := http.ReadRequest(c.r)
	if err != nil {
		return
	}
	host := req.Host
	if host == "" {
		host = c.LocalAddr().String()
	}
	target := "https://" + host + req.URL.RequestURI()
	body := "This server speaks HTTPS: " + target + "\n"
	fmt.Fprintf(c, "HTTP/1.1 308 Permanent Redirect\r\nLocation: %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		target, len(body), body)
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, l.err
	}
}

func (l *listener) Close() error {
	err := l.inner.Close()
	l.once.Do(func() { l.err = net.ErrClosed; close(l.done) })
	return err
}

func (l *listener) Addr() net.Addr { return l.inner.Addr() }

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
