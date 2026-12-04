// Package gateway is the model gateway: the only workload that can call the Agent Platform. Actors reach it
// with a placeholder credential that Agent Substrate egress replaces with an actor JWT.
package gateway

import (
	"errors"
	"regexp"
	"slices"
)

var (
	ErrUnknownPath = errors.New("unknown model path")
	anthropicPath  = regexp.MustCompile(`^/v1/projects/[^/]+/locations/[^/]+/publishers/anthropic/models/([^/:]+):([A-Za-z]+)$`)
	geminiPath     = regexp.MustCompile(`^/v1beta/models/([^/:]+):([A-Za-z]+)$`)
)

// Policy is the factory-wide model policy every agent gets.
type Policy struct {
	Project                      string
	ClaudeAllowed, GeminiAllowed []string
	DefaultClaude, DefaultGemini string
}

// Decision says where a request goes. Routed is true when the policy replaced the requested model.
type Decision struct {
	Kind             string // "claude" | "gemini"
	Requested, Model string
	Routed           bool
	UpstreamPath     string
}

// Route maps a harness request path (Claude Code on Vertex, or Antigravity in Gemini API mode) to the
// project's global Agent Platform endpoint, applying the model allowlist.
func Route(path string, p Policy) (Decision, error) {
	if m := anthropicPath.FindStringSubmatch(path); m != nil {
		d := Decision{Kind: "claude", Requested: m[1], Model: m[1]}
		if !slices.Contains(p.ClaudeAllowed, d.Model) {
			d.Model, d.Routed = p.DefaultClaude, true
		}
		d.UpstreamPath = "/v1/projects/" + p.Project + "/locations/global/publishers/anthropic/models/" + d.Model + ":" + m[2]
		return d, nil
	}
	if m := geminiPath.FindStringSubmatch(path); m != nil {
		d := Decision{Kind: "gemini", Requested: m[1], Model: m[1]}
		if !slices.Contains(p.GeminiAllowed, d.Model) {
			d.Model, d.Routed = p.DefaultGemini, true
		}
		d.UpstreamPath = "/v1/projects/" + p.Project + "/locations/global/publishers/google/models/" + d.Model + ":" + m[2]
		return d, nil
	}
	return Decision{}, ErrUnknownPath
}
