package gateway

import (
	"errors"
	"testing"
)

var testPolicy = Policy{
	Project:       "proj-1",
	ClaudeAllowed: []string{"claude-sonnet-5-5", "claude-opus-5-5"},
	GeminiAllowed: []string{"gemini-4-neon", "gemini-4-hydrogen", "gemini-3.8-flash"},
	DefaultClaude: "claude-sonnet-5-5",
	DefaultGemini: "gemini-4-neon",
}

func TestRouteClaude(t *testing.T) {
	d, err := Route("/v1/projects/x/locations/global/publishers/anthropic/models/claude-sonnet-5-5:streamRawPredict", testPolicy)
	if err != nil {
		t.Fatal(err)
	}
	want := Decision{Kind: "claude", Requested: "claude-sonnet-5-5", Model: "claude-sonnet-5-5",
		UpstreamPath: "/v1/projects/proj-1/locations/global/publishers/anthropic/models/claude-sonnet-5-5:streamRawPredict"}
	if d != want {
		t.Fatalf("got %+v\nwant %+v", d, want)
	}
}

func TestRouteUnknownClaudeToDefault(t *testing.T) {
	d, err := Route("/v1/projects/x/locations/us-east5/publishers/anthropic/models/claude-haiku-4-5@20251001:rawPredict", testPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if d.Model != "claude-sonnet-5-5" || !d.Routed || d.Requested != "claude-haiku-4-5@20251001" ||
		d.UpstreamPath != "/v1/projects/proj-1/locations/global/publishers/anthropic/models/claude-sonnet-5-5:rawPredict" {
		t.Fatalf("got %+v", d)
	}
}

func TestRouteGemini(t *testing.T) {
	d, err := Route("/v1beta/models/gemini-4-neon:streamGenerateContent", testPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "gemini" || d.Routed || d.UpstreamPath != "/v1/projects/proj-1/locations/global/publishers/google/models/gemini-4-neon:streamGenerateContent" {
		t.Fatalf("got %+v", d)
	}
}

func TestRouteUnknownGeminiToDefault(t *testing.T) {
	d, err := Route("/v1beta/models/gemini-3.1-pro-preview:streamGenerateContent", testPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if d.Model != "gemini-4-neon" || !d.Routed {
		t.Fatalf("got %+v", d)
	}
}

func TestRouteUnknownPath404(t *testing.T) {
	for _, p := range []string{"/", "/v1/models", "/v1beta/models/x", "/v1/projects/p/locations/l/publishers/meta/models/llama:predict", "/admin/calls"} {
		if _, err := Route(p, testPolicy); !errors.Is(err, ErrUnknownPath) {
			t.Errorf("Route(%q) err=%v, want ErrUnknownPath", p, err)
		}
	}
}
