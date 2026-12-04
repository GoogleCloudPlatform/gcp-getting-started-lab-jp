// Package factory is the console backend: sessions are Agent Substrate actors running a coding-agent
// harness; idle sessions are suspended; browsers reach a session's terminal through atenet-router.
package factory

import (
	"crypto/rand"
	"regexp"
)

type Harness string

const (
	ClaudeCode  Harness = "claude-code"
	Antigravity Harness = "antigravity"
)

type Config struct {
	Atespace                               string
	TemplateClaude, TemplateAntigravity    string // empty template = harness hidden
	GatewayHost, GatewayAdminURL, Audience string
	IdleSeconds                            int
	Workers                                int // worker pool size: how many sessions may start at once
	ClaudeModelLabel, GeminiModelLabel     string
}

func (c Config) template(h Harness) string {
	switch h {
	case ClaudeCode:
		return c.TemplateClaude
	case Antigravity:
		return c.TemplateAntigravity
	}
	return ""
}

var sessionID = regexp.MustCompile(`^s-(cc|ag)-[a-z2-7]{6}$`)

const idAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

// NewSessionID returns s-cc-xxxxxx (Claude Code) or s-ag-xxxxxx (Antigravity).
func NewSessionID(h Harness) string {
	prefix := "s-cc-"
	if h == Antigravity {
		prefix = "s-ag-"
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return prefix + string(b)
}

// HarnessOf validates a session id and returns its harness.
func HarnessOf(id string) (Harness, bool) {
	if !sessionID.MatchString(id) {
		return "", false
	}
	if id[2:4] == "cc" {
		return ClaudeCode, true
	}
	return Antigravity, true
}
