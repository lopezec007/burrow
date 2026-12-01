package tlsserve

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"sync"
	"time"
)

// Reloader serves a certificate from files that are replaced while the
// service runs (a Let's Encrypt certificate renewed every couple of months,
// see deploy/burrow-cert.sh): its GetCertificate, the tls.Config hook,
// looks at the files' modification times at most once per Interval and
// loads them again when either changed. A pair that does not load (caught
// half-written, or a key that does not match) is logged and the certificate
// in use is kept, to be tried again on the next look.
type Reloader struct {
	CertFile, KeyFile string
	Interval          time.Duration // how often the files are looked at; 0 = every minute

	mu        sync.Mutex
	cert      *tls.Certificate
	certMod   time.Time
	keyMod    time.Time
	lastCheck time.Time
	now       func() time.Time // for tests
}

// NewReloader loads the pair once (an error here stops the service, as a
// bad certificate at startup always has) and returns the Reloader serving it.
func NewReloader(certFile, keyFile string) (*Reloader, error) {
	r := &Reloader{CertFile: certFile, KeyFile: keyFile}
	cm, km, err := r.mtimes()
	if err != nil {
		return nil, err
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	r.cert, r.certMod, r.keyMod, r.lastCheck = &cert, cm, km, r.clock()
	return r, nil
}

// Current is the certificate being served.
func (r *Reloader) Current() tls.Certificate {
	r.mu.Lock()
	defer r.mu.Unlock()
	return *r.cert
}

// GetCertificate is for tls.Config.GetCertificate.
func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	interval := r.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	if now := r.clock(); now.Sub(r.lastCheck) >= interval {
		r.lastCheck = now
		r.reload()
	}
	return r.cert, nil
}

func (r *Reloader) reload() {
	cm, km, err := r.mtimes()
	if err != nil {
		log.Printf("TLS certificate: %v (still serving the one loaded before)", err)
		return
	}
	if cm.Equal(r.certMod) && km.Equal(r.keyMod) {
		return
	}
	cert, err := tls.LoadX509KeyPair(r.CertFile, r.KeyFile)
	if err != nil {
		// Not recorded as seen: tried again on the next look, by when the
		// writer has usually finished.
		log.Printf("TLS certificate %s changed but does not load: %v (still serving the one loaded before)", r.CertFile, err)
		return
	}
	r.cert, r.certMod, r.keyMod = &cert, cm, km
	log.Printf("TLS certificate reloaded from %s: %s", r.CertFile, Describe(cert))
}

func (r *Reloader) mtimes() (cert, key time.Time, err error) {
	ci, err := os.Stat(r.CertFile)
	if err != nil {
		return cert, key, err
	}
	ki, err := os.Stat(r.KeyFile)
	if err != nil {
		return cert, key, err
	}
	return ci.ModTime(), ki.ModTime(), nil
}

func (r *Reloader) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// Describe names a certificate for the log: its names, issuer and expiry.
func Describe(cert tls.Certificate) string {
	if len(cert.Certificate) == 0 {
		return "(empty)"
	}
	c, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return "(unparseable)"
	}
	names := c.DNSNames
	if len(names) == 0 {
		names = []string{c.Subject.CommonName}
	}
	return fmt.Sprintf("%v, issued by %q, valid until %s", names, c.Issuer.CommonName, c.NotAfter.UTC().Format("2006-01-02"))
}
