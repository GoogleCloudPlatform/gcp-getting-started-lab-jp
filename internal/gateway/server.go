package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

// TokenVerifier checks the actor credential the egress gateway injected.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (Claims, error)
}

type Gateway struct {
	Policy     Policy
	Verifier   TokenVerifier
	RequireJWT bool
	Upstream   *url.URL
	Token      oauth2.TokenSource
	Calls      *CallLog
	OnCall     func(Call) // optional: structured logging
	Transport  http.RoundTripper

	once  sync.Once
	proxy *httputil.ReverseProxy
}

type routeKey struct{}

func (g *Gateway) init() {
	g.proxy = &httputil.ReverseProxy{
		FlushInterval: -1, // stream SSE events as they arrive
		Transport:     g.Transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			d := r.In.Context().Value(routeKey{}).(Decision)
			r.SetURL(g.Upstream)
			r.Out.URL.Path, r.Out.URL.RawPath = d.UpstreamPath, ""
			r.Out.Host = g.Upstream.Host
			r.Out.Header.Del("X-Goog-Api-Key")
			r.Out.Header.Del("Authorization")
			r.Out.Header.Set("Authorization", r.In.Header.Get("X-Sf-Upstream-Auth"))
			r.Out.Header.Del("X-Sf-Upstream-Auth")
		},
	}
}

func (g *Gateway) record(c Call) {
	c = g.Calls.Add(c)
	if g.OnCall != nil {
		g.OnCall(c)
	}
}

// Handler serves actor traffic (Service port 80).
func (g *Gateway) Handler() http.Handler {
	g.once.Do(g.init)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.URL.Path == "/healthz" {
			w.Write([]byte("ok"))
			return
		}
		d, err := Route(r.URL.Path, g.Policy)
		if err != nil {
			g.record(Call{Blocked: true, Status: http.StatusNotFound, Requested: r.URL.Path})
			jsonError(w, http.StatusNotFound, "unknown model path")
			return
		}
		var claims Claims
		if g.RequireJWT {
			cred := r.Header.Get("X-Goog-Api-Key")
			if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
				cred = strings.TrimPrefix(a, "Bearer ")
			}
			if claims, err = g.Verifier.Verify(r.Context(), cred); err != nil {
				g.record(Call{Kind: d.Kind, Requested: d.Requested, Model: d.Model, Blocked: true,
					Status: http.StatusUnauthorized, LatencyMs: time.Since(start).Milliseconds()})
				jsonError(w, http.StatusUnauthorized, "missing or invalid actor credential")
				return
			}
		}
		if d.Kind == "gemini" && strings.HasPrefix(d.Model, "gemini-4") && r.Body != nil {
			b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
			if err != nil {
				jsonError(w, http.StatusBadRequest, "unreadable body")
				return
			}
			b, _ = DropThinkingBudget(b)
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
			r.Header.Set("Content-Length", strconv.Itoa(len(b)))
		}
		tok, err := g.Token.Token()
		if err != nil {
			g.record(Call{Actor: claims.Actor, Kind: d.Kind, Requested: d.Requested, Model: d.Model, Routed: d.Routed,
				Status: http.StatusBadGateway, LatencyMs: time.Since(start).Milliseconds()})
			jsonError(w, http.StatusBadGateway, "gateway has no upstream credential")
			return
		}
		r.Header.Set("X-Sf-Upstream-Auth", "Bearer "+tok.AccessToken)
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		g.proxy.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), routeKey{}, d)))
		g.record(Call{Actor: claims.Actor, Kind: d.Kind, Requested: d.Requested, Model: d.Model, Routed: d.Routed,
			Status: rec.code, LatencyMs: time.Since(start).Milliseconds()})
	})
}

// AdminHandler serves the call log to the factory (admin port; not reachable from actors).
func (g *Gateway) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /admin/calls", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		calls, next := g.Calls.Since(since)
		if calls == nil {
			calls = []Call{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"calls": calls, "next": next})
	})
	return mux
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

type statusRecorder struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(c int) {
	if !s.wroteHeader {
		s.code, s.wroteHeader = c, true
	}
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
