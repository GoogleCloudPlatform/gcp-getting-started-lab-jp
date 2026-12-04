package factory

import (
	"context"
	"regexp"
	"testing"
)

func TestSessionIDs(t *testing.T) {
	re := regexp.MustCompile(`^s-(cc|ag)-[a-z2-7]{6}$`)
	seen := map[string]bool{}
	for _, h := range []Harness{ClaudeCode, Antigravity} {
		for i := 0; i < 50; i++ {
			id := NewSessionID(h)
			if !re.MatchString(id) || len(id) != 11 {
				t.Fatalf("bad id %q", id)
			}
			if got, ok := HarnessOf(id); !ok || got != h {
				t.Fatalf("HarnessOf(%q)=%v,%v want %v", id, got, ok, h)
			}
			seen[id] = true
		}
	}
	if len(seen) < 95 {
		t.Fatalf("ids not random enough: %d unique of 100", len(seen))
	}
	for _, bad := range []string{"", "s-xx-abcdef", "s-cc-ABCDEF", "s-cc-abc", "../../x", "s-cc-abcdef/extra"} {
		if _, ok := HarnessOf(bad); ok {
			t.Errorf("HarnessOf(%q) accepted", bad)
		}
	}
}

// Breaks if a session is created from the wrong template, in the wrong atespace, or without the egress policy.
func TestCreateSessionCreatesActorAndPolicy(t *testing.T) {
	f, sub, _ := newTestFactory(t)
	id, err := f.CreateSession(context.Background(), Antigravity)
	if err != nil {
		t.Fatal(err)
	}
	want := "create:sf-factory/" + id + ":antigravity-1234abcd|egress:" + id + ":model-gateway.sf-system.svc.cluster.local:sf-model-gateway"
	if got := sub.calls(); got != want {
		t.Fatalf("calls=%s\nwant %s", got, want)
	}
}

func TestCreateSessionDisabledHarness(t *testing.T) {
	f, sub, _ := newTestFactory(t)
	f.Cfg.TemplateAntigravity = ""
	if _, err := f.CreateSession(context.Background(), Antigravity); err == nil {
		t.Fatal("created a session for a harness without a template")
	}
	if sub.calls() != "" {
		t.Fatalf("substrate called: %s", sub.calls())
	}
}
