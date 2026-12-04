// Command factory serves the Software Factory console: the web UI, the session API and the browser terminal
// bridge to Agent Substrate actors. It also suspends idle sessions.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/factory"
	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func main() {
	idle, _ := strconv.Atoi(env("IDLE_SECONDS", "30"))
	workers, _ := strconv.Atoi(env("WORKERS", "4"))
	cfg := factory.Config{
		Atespace:            env("ATESPACE", "sf-factory"),
		TemplateClaude:      os.Getenv("TEMPLATE_CLAUDE"),
		TemplateAntigravity: os.Getenv("TEMPLATE_ANTIGRAVITY"),
		GatewayHost:         env("GATEWAY_HOST", "model-gateway.sf-system.svc.cluster.local"),
		GatewayAdminURL:     os.Getenv("GATEWAY_ADMIN_URL"),
		Audience:            env("AUDIENCE", "sf-model-gateway"),
		IdleSeconds:         idle,
		Workers:             workers,
		ClaudeModelLabel:    os.Getenv("CLAUDE_MODEL_LABEL"),
		GeminiModelLabel:    os.Getenv("GEMINI_MODEL_LABEL"),
	}
	sub, err := substrate.NewGRPCClient(env("ATE_API_ENDPOINT", "dns:///api.ate-system.svc:443"), env("ATE_API_SERVER_NAME", "api.ate-system.svc"),
		env("ATE_API_TOKEN_FILE", "/var/run/ate-api/token"), env("ATE_API_CA_FILE", "/var/run/ate-api/ca.crt"))
	if err != nil {
		log.Fatalf("ate-api client: %v", err)
	}
	router := substrate.NewRouter(env("ROUTER_ADDR", "atenet-router.ate-system.svc:443"), env("ROUTER_SERVER_NAME", "atenet-router.ate-system.svc"),
		env("ROUTER_CA_FILE", "/var/run/router-client/router-ca.pem"), env("ROUTER_CLIENT_BUNDLE", "/var/run/router-client/credential-bundle.pem"))
	f := factory.New(cfg, sub, router)
	go f.Run(context.Background(), 2*time.Second)
	addr := ":" + env("PORT", "8080")
	log.Printf("factory on %s atespace=%s claude=%q antigravity=%q idle=%ds", addr, cfg.Atespace, cfg.TemplateClaude, cfg.TemplateAntigravity, f.IdleSeconds())
	log.Fatal(http.ListenAndServe(addr, f.Handler()))
}
