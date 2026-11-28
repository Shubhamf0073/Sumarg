package ingest

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// certReloader serves the MQTT listener's certificate and picks up a renewed one without a restart: certbot
// replaces the files under /certs (symlinks into /archive, docs/06 §2) every 60–90 days, and units pin ISRG Root X1,
// not the leaf, so a new leaf is accepted as soon as it is served.
//
// reload is cheap when nothing changed (two stats). A change that does not parse (certbot writes the certificate and
// the key one after the other) keeps the old certificate and is retried on the next call.
type certReloader struct {
	certFile, keyFile string

	mu    sync.RWMutex
	cert  *tls.Certificate
	stamp string // size and mtime of both files when cert was loaded
}

func newCertReloader(certFile, keyFile string) (*certReloader, error) {
	r := &certReloader{certFile: certFile, keyFile: keyFile}
	if _, err := r.reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// getCertificate is tls.Config.GetCertificate.
func (r *certReloader) getCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cert, nil
}

// notAfter is the served certificate's expiry.
func (r *certReloader) notAfter() time.Time {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cert.Leaf.NotAfter
}

// reload loads the files again if they changed since the last load. It reports whether a new certificate is served.
func (r *certReloader) reload() (bool, error) {
	stamp, err := fileStamp(r.certFile, r.keyFile)
	if err != nil {
		return false, err
	}
	r.mu.RLock()
	same := stamp == r.stamp
	r.mu.RUnlock()
	if same {
		return false, nil
	}
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return false, fmt.Errorf("mqtt certificate: %w", err) // names the files' problem, never their contents
	}
	if cert.Leaf == nil {
		if cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return false, fmt.Errorf("mqtt certificate: %w", err)
		}
	}
	r.mu.Lock()
	r.cert, r.stamp = &cert, stamp
	r.mu.Unlock()
	return true, nil
}

func fileStamp(files ...string) (string, error) {
	s := ""
	for _, f := range files {
		fi, err := os.Stat(f) // follows the live/ symlinks to the archive file certbot wrote
		if err != nil {
			return "", fmt.Errorf("mqtt certificate: %w", err)
		}
		if fi.IsDir() {
			return "", errors.New("mqtt certificate: " + f + " is a directory")
		}
		s += fmt.Sprintf("%d:%d;", fi.Size(), fi.ModTime().UnixNano())
	}
	return s, nil
}
