package substrate

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// Router sends requests to actors through atenet-router: mTLS with the pod's SPIFFE certificate and the
// ate-target-actor header. A request to a suspended actor makes the router resume it.
type Router struct {
	addr   string
	client *http.Client
	tr     *http.Transport
}

// DialError carries the HTTP status of a failed WebSocket handshake (503 = request parking budget exceeded).
type DialError struct {
	Status int
	Err    error
}

func (e *DialError) Error() string { return fmt.Sprintf("dial actor: status %d: %v", e.Status, e.Err) }
func (e *DialError) Unwrap() error { return e.Err }

func NewRouter(addr, serverName, caFile, clientBundle string) *Router {
	ca := &caSource{path: caFile}
	bundle := bundleSource{path: clientBundle}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: true, // verified below
		VerifyConnection:     verifyPeer(ca, serverName),
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return bundle.get() }}
	tr := &http.Transport{
		TLSClientConfig:     cfg,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
	}
	return &Router{addr: addr, client: &http.Client{Transport: tr}, tr: tr}
}

func target(atespace, actor string) string { return atespace + "/" + actor }

func (r *Router) Get(ctx context.Context, atespace, actor, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+r.addr+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("ate-target-actor", target(atespace, actor))
	return r.client.Do(req)
}

// Post sends a POST with a body to an actor (for example ptyd's /keys).
func (r *Router) Post(ctx context.Context, atespace, actor, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+r.addr+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("ate-target-actor", target(atespace, actor))
	req.Header.Set("Content-Type", "application/json")
	return r.client.Do(req)
}

func (r *Router) DialWS(ctx context.Context, atespace, actor, path string) (*websocket.Conn, error) {
	h := http.Header{}
	h.Set("ate-target-actor", target(atespace, actor))
	c, resp, err := websocket.Dial(ctx, "wss://"+r.addr+path, &websocket.DialOptions{HTTPClient: r.client, HTTPHeader: h})
	if err != nil {
		if resp != nil {
			return nil, &DialError{Status: resp.StatusCode, Err: err}
		}
		return nil, err
	}
	c.SetReadLimit(4 << 20)
	return c, nil
}

// CloseIdle drops idle connections (tests; also useful after a certificate rotation).
func (r *Router) CloseIdle() { r.tr.CloseIdleConnections() }
