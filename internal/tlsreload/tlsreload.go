// Package tlsreload serves a certificate from files that are renewed in
// place (Let's Encrypt and the like).
package tlsreload

import (
	"crypto/tls"
	"fmt"
	"os"
	"sync"
	"time"
)

// certCheck is how often the certificate files are looked at.
var certCheck = time.Minute

// Config serves the certificate in certFile and keyFile, reading the
// files again when they change (checked at most once a minute), so a
// renewed certificate is used without a restart.
func Config(certFile, keyFile string) (*tls.Config, error) {
	r := &certReloader{certFile: certFile, keyFile: keyFile}
	if err := r.load(); err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: r.get}, nil
}

type certReloader struct {
	certFile, keyFile string

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time
	checked time.Time
}

func (r *certReloader) stamp() (time.Time, error) {
	var latest time.Time
	for _, f := range []string{r.certFile, r.keyFile} {
		st, err := os.Stat(f)
		if err != nil {
			return time.Time{}, err
		}
		if st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}
	return latest, nil
}

func (r *certReloader) load() error {
	mod, err := r.stamp()
	if err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	r.cert, r.modTime, r.checked = &cert, mod, time.Now()
	return nil
}

func (r *certReloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.checked) >= certCheck {
		r.checked = time.Now()
		if mod, err := r.stamp(); err == nil && !mod.Equal(r.modTime) {
			// A half-written pair fails to load: keep the old one and try
			// again at the next check.
			_ = r.load()
		}
	}
	return r.cert, nil
}
