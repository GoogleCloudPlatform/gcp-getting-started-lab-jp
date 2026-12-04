package substrate

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"sync"
	"time"
)

// caSource re-reads a projected trust bundle when the file changes (bundles rotate).
type caSource struct {
	path string
	mu   sync.Mutex
	mod  time.Time
	p    *x509.CertPool
}

func (c *caSource) pool() (*x509.CertPool, error) {
	fi, err := os.Stat(c.path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.p != nil && fi.ModTime().Equal(c.mod) {
		return c.p, nil
	}
	b, err := os.ReadFile(c.path)
	if err != nil {
		return nil, err
	}
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM(b) {
		return nil, errors.New("trust bundle has no certificates: " + c.path)
	}
	c.p, c.mod = p, fi.ModTime()
	return p, nil
}

// verifyPeer checks the server chain against the current bundle and the expected DNS name.
func verifyPeer(ca *caSource, serverName string) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("no server certificate")
		}
		roots, err := ca.pool()
		if err != nil {
			return err
		}
		inter := x509.NewCertPool()
		for _, c := range cs.PeerCertificates[1:] {
			inter.AddCert(c)
		}
		_, err = cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: serverName, Roots: roots, Intermediates: inter,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
		return err
	}
}

// bundleSource reads a projected podCertificate credential bundle (private key + chain) on every handshake.
type bundleSource struct{ path string }

func (b bundleSource) get() (*tls.Certificate, error) {
	data, err := os.ReadFile(b.path)
	if err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair(data, data) // skips non-certificate / non-key blocks respectively
	if err != nil {
		return nil, err
	}
	return &c, nil
}
