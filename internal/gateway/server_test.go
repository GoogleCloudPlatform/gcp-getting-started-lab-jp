package gateway

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

type upstreamRec struct {
	mu    sync.Mutex
	calls int32
	path  string
	auth  string
	key   string
	body  string
}

func newGateway(t *testing.T, is *testIssuer, upstream http.Handler) (*Gateway, *httptest.Server, *upstreamRec) {
	t.Helper()
	rec := &upstreamRec{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&rec.calls, 1)
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.path, rec.auth, rec.key, rec.body = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Goog-Api-Key"), string(b)
		rec.mu.Unlock()
		if upstream != nil {
			upstream.ServeHTTP(w, r)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	g := &Gateway{
		Policy:     testPolicy,
		Verifier:   &Verifier{JWKSURL: is.srv.URL, Audience: "sf-model-gateway", HTTP: is.srv.Client()},
		RequireJWT: true,
		Upstream:   u,
		Token:      oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "upstream-token"}),
		Calls:      NewCallLog(500),
	}
	srv := httptest.NewServer(g.Handler())
	t.Cleanup(srv.Close)
	return g, srv, rec
}

func post(t *testing.T, url, header, value, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if header != "" {
		req.Header.Set(header, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

const claudePath = "/v1/projects/x/locations/global/publishers/anthropic/models/claude-haiku-4-5@20251001:rawPredict"

// Breaks if the actor's credential leaks upstream, the upstream token is missing, or the call isn't logged.
func TestProxiesWithUpstreamTokenAndLogsCall(t *testing.T) {
	is := newTestIssuer(t)
	g, srv, rec := newGateway(t, is, nil)
	tok := is.token(t, "actor/sf-factory/s-cc-abc123", "sf-model-gateway", time.Now().Add(time.Hour), is.key, is.kid)
	resp := post(t, srv.URL+claudePath, "Authorization", "Bearer "+tok, `{"messages":[]}`)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if rec.auth != "Bearer upstream-token" || rec.path != "/v1/projects/proj-1/locations/global/publishers/anthropic/models/claude-sonnet-5-5:rawPredict" {
		t.Fatalf("upstream saw auth=%q path=%q", rec.auth, rec.path)
	}
	calls := waitForCalls(t, g, 1)
	if len(calls) != 1 || calls[0].Actor != "s-cc-abc123" || calls[0].Kind != "claude" || !calls[0].Routed ||
		calls[0].Requested != "claude-haiku-4-5@20251001" || calls[0].Model != "claude-sonnet-5-5" || calls[0].Status != 200 || calls[0].Blocked {
		t.Fatalf("calls=%+v", calls)
	}
}

// Breaks if requests without a valid actor JWT reach the model or go unrecorded (Review Focus 4).
func TestRejectsMissingOrForeignJWT(t *testing.T) {
	is := newTestIssuer(t)
	g, srv, rec := newGateway(t, is, nil)
	for name, hv := range map[string][2]string{
		"missing":     {"", ""},
		"placeholder": {"Authorization", "Bearer placeholder-not-a-secret"},
		"api key":     {"X-Goog-Api-Key", "placeholder-not-a-secret"},
		"expired":     {"Authorization", "Bearer " + is.token(t, "actor/sf-factory/a", "sf-model-gateway", time.Now().Add(-time.Minute), is.key, is.kid)},
	} {
		resp := post(t, srv.URL+claudePath, hv[0], hv[1], `{}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status=%d, want 401", name, resp.StatusCode)
		}
	}
	if n := atomic.LoadInt32(&rec.calls); n != 0 {
		t.Fatalf("upstream called %d times, want 0", n)
	}
	calls, _ := g.Calls.Since(0)
	blocked := 0
	for _, c := range calls {
		if c.Blocked && c.Status == http.StatusUnauthorized {
			blocked++
		}
	}
	if blocked != 4 {
		t.Fatalf("blocked calls=%d, want 4 (%+v)", blocked, calls)
	}
}

// Breaks if Gemini traffic loses its key header injection rewrite or the thinkingBudget fix isn't wired.
func TestGeminiKeyHeaderAndBodyRewrite(t *testing.T) {
	is := newTestIssuer(t)
	_, srv, rec := newGateway(t, is, nil)
	tok := is.token(t, "actor/sf-factory/s-ag-zz9", "sf-model-gateway", time.Now().Add(time.Hour), is.key, is.kid)
	resp := post(t, srv.URL+"/v1beta/models/gemini-4-neon:streamGenerateContent?alt=sse", "X-Goog-Api-Key", tok,
		`{"generationConfig":{"thinkingConfig":{"thinkingBudget":512}}}`)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if rec.key != "" || rec.auth != "Bearer upstream-token" || strings.Contains(rec.body, "thinkingBudget") {
		t.Fatalf("upstream saw key=%q auth=%q body=%s", rec.key, rec.auth, rec.body)
	}
}

// Breaks if the proxy buffers streamed responses (harness UIs would freeze until the turn ends).
func TestStreamingIsFlushed(t *testing.T) {
	is := newTestIssuer(t)
	gotFirst := make(chan struct{})
	upstream := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: one\n\n"))
		w.(http.Flusher).Flush()
		select {
		case <-gotFirst:
		case <-time.After(3 * time.Second):
		}
		w.Write([]byte("data: two\n\n"))
	})
	_, srv, _ := newGateway(t, is, upstream)
	tok := is.token(t, "actor/sf-factory/s-cc-abc123", "sf-model-gateway", time.Now().Add(time.Hour), is.key, is.kid)
	start := time.Now()
	resp := post(t, srv.URL+"/v1/projects/x/locations/global/publishers/anthropic/models/claude-sonnet-5-5:streamRawPredict", "Authorization", "Bearer "+tok, `{}`)
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: one\n" {
		t.Fatalf("first line=%q err=%v", line, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("first event took %v; response was buffered", time.Since(start))
	}
	close(gotFirst)
}

// waitForCalls polls the log: a proxied call is recorded when the response finishes, which can be just
// after the client has read it.
func waitForCalls(t *testing.T, g *Gateway, n int) []Call {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		calls, _ := g.Calls.Since(0)
		if len(calls) >= n || time.Now().After(deadline) {
			return calls
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAdminCallsSince(t *testing.T) {
	l := NewCallLog(500)
	for _, a := range []string{"a", "b", "c"} {
		l.Add(Call{Actor: a})
	}
	srv := httptest.NewServer((&Gateway{Calls: l}).AdminHandler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/admin/calls?since=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Calls []Call `json:"calls"`
		Next  int64  `json:"next"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if len(out.Calls) != 2 || out.Calls[0].Actor != "b" || out.Calls[1].Actor != "c" || out.Next != 3 {
		t.Fatalf("got %+v", out)
	}
}

func TestCallLogKeepsLast(t *testing.T) {
	l := NewCallLog(3)
	for i := 0; i < 5; i++ {
		l.Add(Call{})
	}
	calls, next := l.Since(0)
	if len(calls) != 3 || calls[0].Seq != 3 || next != 5 {
		t.Fatalf("calls=%+v next=%d", calls, next)
	}
}
