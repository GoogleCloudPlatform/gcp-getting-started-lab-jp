package factory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "localhost:8080" // the console is reached through kubectl port-forward
	h.ServeHTTP(rr, r)
	return rr
}

// Breaks if the console answers a request addressed to another host name (a DNS-rebinding page) or accepts a
// write from another site's page. It is meant to be reached only through kubectl port-forward on localhost; the
// health check stays open for the kubelet.
func TestConsoleOnlyAnswersLocalhost(t *testing.T) {
	f, sub, _ := newTestFactory(t)
	h := f.Handler()
	call := func(method, path, host, origin, body string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Code
	}
	for _, host := range []string{"evil.example", "evil.example:8080", "10.8.0.12:8080"} {
		if c := call("GET", "/api/config", host, "", ""); c != http.StatusForbidden {
			t.Fatalf("Host %s: %d, want 403", host, c)
		}
	}
	for _, host := range []string{"localhost:8080", "127.0.0.1:37541", "[::1]:8080", "localhost"} {
		if c := call("GET", "/api/config", host, "", ""); c != http.StatusOK {
			t.Fatalf("Host %s: %d, want 200", host, c)
		}
	}
	if c := call("POST", "/api/sessions", "localhost:8080", "https://evil.example", `{"harness":"claude-code"}`); c != http.StatusForbidden {
		t.Fatalf("cross-site write: %d, want 403", c)
	}
	if strings.Contains(sub.calls(), "create") {
		t.Fatalf("a cross-site write reached Substrate: %s", sub.calls())
	}
	if c := call("POST", "/api/sessions", "localhost:8080", "http://localhost:8080", `{"harness":"claude-code"}`); c != http.StatusCreated {
		t.Fatalf("same-origin write: %d, want 201", c)
	}
	if c := call("GET", "/healthz", "10.8.0.12:8080", "", ""); c != http.StatusOK {
		t.Fatalf("health check from the kubelet: %d, want 200", c)
	}
}

func TestAPIRejectsUnknownHarness(t *testing.T) {
	f, _, _ := newTestFactory(t)
	if rr := do(t, f.Handler(), "POST", "/api/sessions", `{"harness":"codex"}`); rr.Code != 400 {
		t.Fatalf("unknown harness: %d", rr.Code)
	}
	f.Cfg.TemplateAntigravity = ""
	if rr := do(t, f.Handler(), "POST", "/api/sessions", `{"harness":"antigravity"}`); rr.Code != 400 {
		t.Fatalf("disabled harness: %d", rr.Code)
	}
	rr := do(t, f.Handler(), "POST", "/api/sessions", `{"harness":"claude-code"}`)
	var out struct{ ID string }
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if rr.Code != 201 || !regexp.MustCompile(`^s-cc-[a-z2-7]{6}$`).MatchString(out.ID) {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
}

// Breaks if a crafted id can point the router at an arbitrary actor.
func TestAPIUnknownSessionID404(t *testing.T) {
	f, _, _ := newTestFactory(t)
	for _, p := range []string{"/api/sessions/s-xx-abcdef/screen", "/api/sessions/other-actor/screen", "/api/sessions/s-cc-ABCDEF/suspend"} {
		method := "GET"
		if strings.HasSuffix(p, "suspend") {
			method = "POST"
		}
		if rr := do(t, f.Handler(), method, p, ""); rr.Code != 404 {
			t.Errorf("%s %s → %d, want 404", method, p, rr.Code)
		}
	}
}

func TestBulkAcceptsUpTo100(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	f.BulkPoll = time.Millisecond
	for _, n := range []string{"0", "101"} {
		if rr := do(t, f.Handler(), "POST", "/api/bulk", `{"harness":"claude-code","count":`+n+`}`); rr.Code != 400 {
			t.Fatalf("count %s: %d", n, rr.Code)
		}
	}
	fa.mu.Lock()
	fa.screen = map[string]string{} // every session shows a stable (empty) screen
	fa.mu.Unlock()
	if rr := do(t, f.Handler(), "POST", "/api/bulk", `{"harness":"claude-code","count":2}`); rr.Code != 202 {
		t.Fatalf("count 2: %d", rr.Code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(sub.calls(), "suspend:") < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("bulk did not create and suspend 2 sessions: %s", sub.calls())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSettingsAPI(t *testing.T) {
	f, _, _ := newTestFactory(t)
	if rr := do(t, f.Handler(), "PUT", "/api/settings", `{"idleSeconds":3}`); rr.Code != 400 {
		t.Fatalf("idleSeconds 3: %d", rr.Code)
	}
	if rr := do(t, f.Handler(), "PUT", "/api/settings", `{"idleSeconds":15}`); rr.Code != 204 {
		t.Fatalf("idleSeconds 15: %d", rr.Code)
	}
	var cfg struct {
		IdleSeconds int `json:"idleSeconds"`
		Harnesses   []struct{ ID, Label, Model string }
	}
	_ = json.Unmarshal(do(t, f.Handler(), "GET", "/api/config", "").Body.Bytes(), &cfg)
	if cfg.IdleSeconds != 15 || len(cfg.Harnesses) != 2 || cfg.Harnesses[0].ID != "claude-code" {
		t.Fatalf("config=%+v", cfg)
	}
}

func TestWorkersCounts(t *testing.T) {
	f, sub, _ := newTestFactory(t)
	old := time.Now().Add(-time.Hour)
	addActor(sub, "s-cc-aaaaaa", "running", old)
	addActor(sub, "s-cc-bbbbbb", "suspended", old)
	addActor(sub, "s-ag-cccccc", "suspended", old)
	sub.workers = []substrate.Worker{{Pod: "w-1", State: "active", Actor: "s-cc-aaaaaa"}, {Pod: "w-2", State: "active"}}
	var out struct {
		Workers     []struct{ Pod, State, Session string }
		Counts      struct{ Sessions, Running, Suspended, IdleWorkers int }
		PodPerAgent int
	}
	_ = json.Unmarshal(do(t, f.Handler(), "GET", "/api/workers", "").Body.Bytes(), &out)
	if out.Counts.Sessions != 3 || out.Counts.Running != 1 || out.Counts.Suspended != 2 || out.Counts.IdleWorkers != 1 ||
		out.PodPerAgent != 3 || len(out.Workers) != 2 || out.Workers[0].Session != "s-cc-aaaaaa" {
		t.Fatalf("workers=%+v", out)
	}
}

// Breaks if bulk creation runs one session at a time (100 sessions would take about 12 minutes) or starts more
// harnesses at once than there are workers.
func TestBulkRunsInParallelUpToWorkers(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	f.Cfg.Workers = 3
	f.BulkPoll = 20 * time.Millisecond
	fa.mu.Lock()
	fa.screen = map[string]string{}
	fa.mu.Unlock()
	f.bulk(context.Background(), ClaudeCode, 6)
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.maxFlight != 3 {
		t.Fatalf("at most %d sessions were starting at once, want 3 (the worker count)", sub.maxFlight)
	}
	if strings.Count(strings.Join(sub.log, "|"), "suspend:") != 6 {
		t.Fatalf("calls=%v", sub.log)
	}
}
