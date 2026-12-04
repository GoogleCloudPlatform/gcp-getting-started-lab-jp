package substrate

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type testPKI struct {
	ca     *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caFile string
	dir    string
}

func newPKI(t *testing.T) *testPKI {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	return &testPKI{ca: ca, caKey: key, caFile: caFile, dir: dir}
}

// leaf issues a certificate; server certs get a DNS SAN, client certs a SPIFFE URI SAN.
func (p *testPKI) leaf(t *testing.T, serial int64, dns string, spiffe string) (certPEM, keyPEM []byte, c tls.Certificate) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature}
	if dns != "" {
		tmpl.DNSNames = []string{dns}
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if spiffe != "" {
		u, _ := url.Parse(spiffe)
		tmpl.URIs = []*url.URL{u}
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.ca, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalPKCS8PrivateKey(key)
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder})
	c, _ = tls.X509KeyPair(certPEM, keyPEM)
	return
}

type seen struct {
	mu     sync.Mutex
	target string
	uri    string
	serial int64
}

func (p *testPKI) server(t *testing.T, h http.Handler) (*httptest.Server, *seen) {
	t.Helper()
	_, _, serverCert := p.leaf(t, 100, "atenet-router.ate-system.svc", "")
	pool := x509.NewCertPool()
	pool.AddCert(p.ca)
	s := &seen{}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.target = r.Header.Get("ate-target-actor")
		if pc := r.TLS.PeerCertificates; len(pc) > 0 {
			s.serial = pc[0].SerialNumber.Int64()
			if len(pc[0].URIs) > 0 {
				s.uri = pc[0].URIs[0].String()
			}
		}
		s.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts, s
}

func (p *testPKI) bundle(t *testing.T, serial int64) string {
	t.Helper()
	certPEM, keyPEM, _ := p.leaf(t, serial, "", "spiffe://cluster.local/ns/sf-system/sa/factory")
	f := filepath.Join(p.dir, "credential-bundle.pem")
	if err := os.WriteFile(f, append(keyPEM, certPEM...), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRouterSetsTargetHeaderAndClientCert(t *testing.T) {
	p := newPKI(t)
	ts, s := p.server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }))
	r := NewRouter(strings.TrimPrefix(ts.URL, "https://"), "atenet-router.ate-system.svc", p.caFile, p.bundle(t, 7))
	resp, err := r.Get(context.Background(), "sf-factory", "s-cc-abc123", "/status")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "ok" || s.target != "sf-factory/s-cc-abc123" || s.uri != "spiffe://cluster.local/ns/sf-system/sa/factory" {
		t.Fatalf("body=%q target=%q uri=%q", b, s.target, s.uri)
	}
}

// Breaks if the client certificate is read once at startup (pod certificates rotate).
func TestRouterReloadsClientCert(t *testing.T) {
	p := newPKI(t)
	ts, s := p.server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	r := NewRouter(strings.TrimPrefix(ts.URL, "https://"), "atenet-router.ate-system.svc", p.caFile, p.bundle(t, 11))
	for i, serial := range []int64{11, 12} {
		if i == 1 {
			p.bundle(t, 12)
			r.CloseIdle()
		}
		resp, err := r.Get(context.Background(), "a", "b", "/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if s.serial != serial {
			t.Fatalf("request %d used cert serial %d, want %d", i, s.serial, serial)
		}
	}
}

func TestRouterDialWS(t *testing.T) {
	p := newPKI(t)
	ts, s := p.server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, b, err := c.Read(r.Context())
		if err == nil {
			c.Write(r.Context(), typ, b)
		}
	}))
	r := NewRouter(strings.TrimPrefix(ts.URL, "https://"), "atenet-router.ate-system.svc", p.caFile, p.bundle(t, 21))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := r.DialWS(ctx, "sf-factory", "s-ag-zzz999", "/tty")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.Write(ctx, websocket.MessageBinary, []byte("hi"))
	_, b, err := c.Read(ctx)
	if err != nil || string(b) != "hi" || s.target != "sf-factory/s-ag-zzz999" {
		t.Fatalf("echo=%q err=%v target=%q", b, err, s.target)
	}
}

// Breaks if the custom peer verification stops checking the server name or the CA.
func TestRouterRejectsUntrustedServer(t *testing.T) {
	p := newPKI(t)
	ts, _ := p.server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	addr := strings.TrimPrefix(ts.URL, "https://")
	if _, err := NewRouter(addr, "someone-else.svc", p.caFile, p.bundle(t, 31)).Get(context.Background(), "a", "b", "/"); err == nil {
		t.Fatal("wrong server name accepted")
	}
	other := newPKI(t)
	if _, err := NewRouter(addr, "atenet-router.ate-system.svc", other.caFile, p.bundle(t, 32)).Get(context.Background(), "a", "b", "/"); err == nil {
		t.Fatal("server cert from an unknown CA accepted")
	}
}
