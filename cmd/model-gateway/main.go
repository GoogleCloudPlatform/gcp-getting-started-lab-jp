// Command model-gateway is the only workload allowed to call the Agent Platform. Agents send a placeholder
// credential; Agent Substrate egress replaces it with an actor JWT; this gateway verifies the JWT, applies the
// factory model policy and calls the global Agent Platform endpoint with its own Workload Identity token.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/gateway"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func list(k, d string) []string { return strings.Split(env(k, d), ",") }

func main() {
	project := os.Getenv("PROJECT_ID")
	if project == "" {
		log.Fatal("PROJECT_ID is required")
	}
	upstream, err := url.Parse(env("UPSTREAM", "https://aiplatform.googleapis.com"))
	if err != nil {
		log.Fatal(err)
	}
	var ts oauth2.TokenSource
	if t := os.Getenv("STATIC_TOKEN"); t != "" { // local testing only
		ts = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: t})
	} else if ts, err = google.DefaultTokenSource(context.Background(), "https://www.googleapis.com/auth/cloud-platform"); err != nil {
		log.Fatalf("token source: %v", err)
	}
	jwksClient := &http.Client{Timeout: 10 * time.Second}
	if ca := os.Getenv("JWKS_CA_FILE"); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			log.Fatalf("JWKS_CA_FILE: %v", err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pem)
		jwksClient.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	}
	g := &gateway.Gateway{
		Policy: gateway.Policy{
			Project:       project,
			ClaudeAllowed: list("CLAUDE_ALLOWED", "claude-sonnet-5-5,claude-opus-5-5"),
			GeminiAllowed: list("GEMINI_ALLOWED", "gemini-4-neon,gemini-4-hydrogen,gemini-3.8-flash"),
			DefaultClaude: env("DEFAULT_CLAUDE", "claude-sonnet-5-5"),
			DefaultGemini: env("DEFAULT_GEMINI", "gemini-4-neon"),
		},
		Verifier:   &gateway.Verifier{JWKSURL: env("JWKS_URL", "https://idp.ate-system.svc/openid/v1/jwks"), Audience: env("AUDIENCE", "sf-model-gateway"), HTTP: jwksClient},
		RequireJWT: env("REQUIRE_JWT", "true") != "false",
		Upstream:   upstream,
		Token:      oauth2.ReuseTokenSource(nil, ts),
		Calls:      gateway.NewCallLog(500),
		OnCall: func(c gateway.Call) {
			b, _ := json.Marshal(map[string]any{"severity": "INFO", "message": "model_call", "call": c})
			log.Print(string(b))
		},
	}
	go func() {
		addr := ":" + env("ADMIN_PORT", "9090")
		log.Printf("admin on %s", addr)
		log.Fatal(http.ListenAndServe(addr, g.AdminHandler()))
	}()
	addr := ":" + env("PORT", "8080")
	log.Printf("model-gateway on %s project=%s requireJWT=%v", addr, project, g.RequireJWT)
	log.Fatal(http.ListenAndServe(addr, g.Handler()))
}
