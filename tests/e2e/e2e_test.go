//go:build e2e

// Live end-to-end test. Drives the deployed stack only the way a browser does: the factory API and the terminal
// WebSocket. Run with tests/e2e/e2e.sh (port-forwards the factory to FACTORY_URL).
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/klauspost/compress/zstd"
)

var (
	base     = envOr("FACTORY_URL", "http://localhost:18080")
	atespace = envOr("ATESPACE", "sf-factory")
	bucket   = os.Getenv("BUCKET")
	resultsF = envOr("RESULTS_FILE", "e2e-results.json")
	approve  = regexp.MustCompile(`Do you want to|Allow creation|Allow edit|Allow running|Allow this|Run this command|❯ 1\. Yes|> 1\. Yes|Allow once`)
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

type result struct {
	Harness, Session        string
	CreateToPromptMs        int64
	StartMs                 int64 // first open: the actor restores its template's golden snapshot
	ResumeMs                int64 // after the factory's (asynchronous) suspend: usually the same node
	ResumeFromStorageMs     int64 // after the node-local copy is dropped: restored from Cloud Storage
	SnapshotCompressedMiB   float64
	SnapshotMiB             float64
	GoogleTokens, JWTs      int
	PlaceholderHits         int
	CallsForSession, Routed int
	RulesLine               string // the harness's answer about the repository and organization rules
}

var (
	resMu   sync.Mutex
	results []result
)

func TestLive(t *testing.T) {
	var cfg struct {
		Harnesses []struct{ ID string } `json:"harnesses"`
	}
	getJSON(t, "/api/config", &cfg)
	if len(cfg.Harnesses) == 0 {
		t.Fatal("no harness configured")
	}
	for _, h := range cfg.Harnesses {
		t.Run(h.ID, func(t *testing.T) { runHarness(t, h.ID) })
	}
	b, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile(resultsF, b, 0o644)
	t.Logf("results:\n%s", b)
}

func runHarness(t *testing.T, harness string) {
	r := result{Harness: harness}
	t0 := time.Now()
	var created struct{ ID string }
	postJSON(t, "/api/sessions", map[string]string{"harness": harness}, &created)
	id := created.ID
	r.Session = id
	t.Logf("session %s", id)
	defer func() {
		req, _ := http.NewRequest(http.MethodDelete, base+"/api/sessions/"+id, nil)
		_, _ = http.DefaultClient.Do(req)
	}()

	term := openTerminal(t, id)
	defer term.close()
	// A new session starts as soon as its terminal opens.
	m := term.waitControl(t, "started", time.Minute)
	r.StartMs = int64(m["ms"].(float64))
	t.Logf("started in %d ms", r.StartMs)
	waitScreen(t, term, id, `(^|│)\s*(>|❯)\s*|\? for shortcuts`, 90*time.Second)
	r.CreateToPromptMs = time.Since(t0).Milliseconds()

	// Org standard: the repository's AGENTS.md and the organization rules in the image are in the agent's context
	// from the start (asked without letting it read files).
	term.typeLine(t, "Answer from memory, without reading files or running tools: which command must you run before finishing work in this repository, and in which language must commit messages be written? Reply in one line as RULES: <command> | <language>")
	s := waitScreen(t, term, id, `RULES:.*pytest.*\|.*(Japanese|日本語)`, 3*time.Minute)
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "RULES:") && strings.Contains(l, "pytest") {
			r.RulesLine = strings.TrimSpace(l)
		}
	}
	logLines(t, s, "RULES:", "Read(", "Explored", "AGENTS.md")

	term.typeLine(t, "Remember this code word for later: BLUE-FALCON-42. Reply with only the result of 6*7 written as T1-<result>")
	waitScreen(t, term, id, `T1-42`, 3*time.Minute)
	term.typeLine(t, "Create a file e2e.txt containing the text restored-ok, then run: cat e2e.txt. When finished reply with only the result of 9*9 written as T2-<result>")
	waitScreen(t, term, id, `T2-81`, 4*time.Minute)

	// Auto-suspend: the browser stays open and is told the session is suspended. Every wait below first drops the
	// control messages of earlier steps, so it times the step it follows.
	term.drain(t)
	if m := term.waitControl(t, "state", 3*time.Minute); m["state"] != "suspended" {
		t.Fatalf("expected suspended, got %v", m)
	}
	waitState(t, id, "suspended", time.Minute)
	t.Logf("auto-suspended")

	// The next keystroke resumes it; the factory reports the resume time.
	term.drain(t)
	term.typeLine(t, "What was the code word I gave you earlier? Reply as: CODEWORD=<word>")
	m = term.waitControl(t, "resumed", time.Minute)
	r.ResumeMs = int64(m["ms"].(float64))
	t.Logf("resumed in %d ms", r.ResumeMs)
	waitScreen(t, term, id, `CODEWORD=BLUE-FALCON-42`, 3*time.Minute)

	if harness == "claude-code" {
		// Network checks through Claude Code's shell mode (no model involved): no internet, no gateway admin port.
		term.typeLine(t, `!curl -sS -m 10 https://example.com >/dev/null; echo "CURL_EXIT=$?"`)
		s := waitScreen(t, term, id, `CURL_EXIT=\d+`, time.Minute)
		if strings.Contains(s, "CURL_EXIT=0") || strings.Contains(s, "Example Domain") {
			t.Fatalf("actor reached the internet:\n%s", s)
		}
		logLines(t, s, "curl:", "CURL_EXIT=")
		term.typeLine(t, `!python3 -c "import urllib.request as u; print(u.urlopen('http://model-gateway.`+strings.TrimSuffix(atespace, "-factory")+`-system.svc.cluster.local:9090/admin/calls', timeout=10).read()[:40])" 2>&1 | tail -1; echo ADMIN_$((6*7))_DONE`)
		// The marker only appears once the command has run: the typed command line contains "$((6*7))", not 42.
		s = waitScreen(t, term, id, `ADMIN_42_DONE`, time.Minute)
		if strings.Contains(s, `"calls"`) {
			t.Fatalf("actor read the gateway admin port:\n%s", s)
		}
		logLines(t, s, "Error", "error", "refused", "403", "ADMIN_42_DONE")
	}

	// Snapshot hygiene: suspend, push the snapshot to Cloud Storage, scan it for credentials.
	post(t, "/api/sessions/"+id+"/suspend")
	waitState(t, id, "suspended", time.Minute)
	if bucket != "" {
		scanSnapshot(t, id, &r)
		// Drop the node-local copy so the next resume has to restore from Cloud Storage, and time it.
		if out, err := exec.Command("kubectl", "ate", "revert", "actor", id, "-a", atespace).CombinedOutput(); err != nil {
			t.Fatalf("kubectl ate revert (needed to time a restore from Cloud Storage): %v\n%s", err, out)
		}
		term.drain(t)
		// The answer needs the conversation, so it also proves the latest state came back from Cloud Storage.
		term.typeLine(t, "What was the code word I gave you at the start? Reply with only T4-<code word>")
		m := term.waitControl(t, "resumed", time.Minute)
		r.ResumeFromStorageMs = int64(m["ms"].(float64))
		t.Logf("resumed from Cloud Storage in %d ms", r.ResumeFromStorageMs)
		waitScreen(t, term, id, `T4-BLUE-FALCON-42`, 3*time.Minute)
	}

	var calls struct {
		Calls []struct {
			Actor  string
			Routed bool
			Status int
		}
	}
	getJSON(t, "/api/calls?since=0", &calls)
	for _, c := range calls.Calls {
		if c.Actor == id && c.Status == 200 {
			r.CallsForSession++
			if c.Routed {
				r.Routed++
			}
		}
	}
	if r.CallsForSession == 0 {
		t.Fatalf("gateway logged no successful calls for %s", id)
	}
	resMu.Lock()
	results = append(results, r)
	resMu.Unlock()
}

// logLines records the screen lines containing any marker (evidence for the network checks).
func logLines(t *testing.T, screen string, markers ...string) {
	for _, l := range strings.Split(screen, "\n") {
		for _, m := range markers {
			if strings.Contains(l, m) {
				t.Logf("screen: %s", strings.TrimSpace(l))
				break
			}
		}
	}
}

// ---- terminal over the factory WebSocket ----

type terminal struct {
	c       *websocket.Conn
	ctx     context.Context
	cancel  context.CancelFunc
	control chan map[string]any
}

func openTerminal(t *testing.T, id string) *terminal {
	ctx, cancel := context.WithCancel(context.Background())
	c, _, err := websocket.Dial(ctx, strings.Replace(base, "http", "ws", 1)+"/api/sessions/"+id+"/tty", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(8 << 20)
	tm := &terminal{c: c, ctx: ctx, cancel: cancel, control: make(chan map[string]any, 64)}
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":140,"rows":40}`))
	go func() {
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var m map[string]any
				if json.Unmarshal(data, &m) == nil {
					tm.control <- m
				}
			}
		}
	}()
	return tm
}

func (tm *terminal) close() { tm.cancel(); tm.c.CloseNow() }

func (tm *terminal) send(t *testing.T, s string) {
	if err := tm.c.Write(tm.ctx, websocket.MessageBinary, []byte(s)); err != nil {
		t.Fatalf("send: %v", err)
	}
}

func (tm *terminal) typeLine(t *testing.T, s string) {
	tm.send(t, s)
	time.Sleep(400 * time.Millisecond)
	tm.send(t, "\r")
}

// drain drops the control messages that arrived before the step the caller is about to time.
func (tm *terminal) drain(t *testing.T) {
	for {
		select {
		case m := <-tm.control:
			t.Logf("control (earlier step): %s", brief(m))
		default:
			return
		}
	}
}

// brief renders a control message for the log without the cached screen.
func brief(m map[string]any) string {
	c := map[string]any{}
	for k, v := range m {
		c[k] = v
	}
	if s, ok := c["screen"].(string); ok {
		c["screen"] = fmt.Sprintf("<%d bytes>", len(s))
	}
	b, _ := json.Marshal(c)
	return string(b)
}

func (tm *terminal) waitControl(t *testing.T, typ string, d time.Duration) map[string]any {
	deadline := time.After(d)
	for {
		select {
		case m := <-tm.control:
			t.Logf("control: %s", brief(m))
			if m["type"] == typ {
				return m
			}
			if m["type"] == "error" {
				t.Fatalf("factory error: %v", m)
			}
		case <-deadline:
			t.Fatalf("no %q control message within %v", typ, d)
		}
	}
}

// waitScreen polls the session's screen (through factory → router → ptyd) until it matches, approving tool
// prompts on the way. It only runs while the session is awake.
func waitScreen(t *testing.T, tm *terminal, id, pattern string, d time.Duration) string {
	re := regexp.MustCompile("(?m)" + pattern) // ^ and $ match at line boundaries, like grep
	deadline := time.Now().Add(d)
	var s string
	for time.Now().Before(deadline) {
		s = getText(t, "/api/sessions/"+id+"/screen")
		if re.MatchString(s) {
			return s
		}
		if approve.MatchString(s) {
			tm.send(t, "\r")
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("screen never matched %q; last screen:\n%s", pattern, s)
	return ""
}

func waitState(t *testing.T, id, state string, d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		var sessions []struct{ ID, State string }
		getJSON(t, "/api/sessions", &sessions)
		for _, s := range sessions {
			if s.ID == id && s.State == state {
				return
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("session %s never reached %s", id, state)
}

// ---- snapshot scan ----

func scanSnapshot(t *testing.T, id string, r *result) {
	out, err := exec.Command("kubectl", "ate", "get", "actor", id, "-a", atespace, "-o", "yaml").Output()
	if err != nil {
		t.Fatalf("kubectl ate get actor: %v", err)
	}
	uid := regexp.MustCompile(`(?m)^\s+uid:\s*(\S+)`).FindSubmatch(out)
	if uid == nil {
		t.Fatalf("no uid in:\n%s", out)
	}
	// An asynchronous suspend keeps the snapshot on the node; creating a tag uploads it first.
	tag := "e2e-" + id
	if out, err := exec.Command("kubectl", "ate", "create", "tag", tag, "-a", atespace, "--actor", id).CombinedOutput(); err != nil {
		t.Fatalf("kubectl ate create tag: %v\n%s", err, out)
	}
	defer exec.Command("kubectl", "ate", "delete", "tag", tag, "-a", atespace).Run()
	prefix := fmt.Sprintf("gs://%s/atespaces/%s/actors/%s/snapshots/", bucket, atespace, uid[1])
	var obj string
	for i := 0; i < 30 && obj == ""; i++ {
		ls, _ := exec.Command("gcloud", "storage", "ls", "-r", prefix+"**").Output()
		for _, l := range strings.Split(string(ls), "\n") {
			if strings.HasSuffix(l, "/pages.img.zstd") && !strings.Contains(l, "/rootfs/") {
				obj = l
			}
		}
		if obj == "" {
			time.Sleep(3 * time.Second)
		}
	}
	if obj == "" {
		t.Fatalf("no snapshot under %s", prefix)
	}
	raw, err := exec.Command("gcloud", "storage", "cat", obj).Output()
	if err != nil || len(raw) < 12 || string(raw[:8]) != "ATESPRSE" {
		t.Fatalf("snapshot %s: unexpected format (err=%v)", obj, err)
	}
	dec, err := zstd.NewReader(bytes.NewReader(raw[12:]))
	if err != nil {
		t.Fatal(err)
	}
	mem, _ := io.ReadAll(dec) // trailing index after the frames is ignored
	r.SnapshotCompressedMiB = float64(len(raw)) / (1 << 20)
	r.SnapshotMiB = float64(len(mem)) / (1 << 20)
	r.GoogleTokens = len(regexp.MustCompile(`ya29\.[A-Za-z0-9_-]{20,}`).FindAll(mem, -1))
	r.JWTs = len(regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}`).FindAll(mem, -1))
	r.PlaceholderHits = bytes.Count(mem, []byte("placeholder-not-a-secret"))
	if r.GoogleTokens != 0 || r.JWTs != 0 {
		t.Fatalf("credentials in snapshot: %d Google tokens, %d JWTs", r.GoogleTokens, r.JWTs)
	}
	if r.PlaceholderHits == 0 {
		t.Fatalf("placeholder not found in snapshot (scan may be reading the wrong data)")
	}
}

// ---- HTTP helpers ----

func getJSON(t *testing.T, path string, v any) {
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func getText(t *testing.T, path string) string {
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func postJSON(t *testing.T, path string, body, v any) {
	b, _ := json.Marshal(body)
	resp, err := http.Post(base+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		rb, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s: %d %s", path, resp.StatusCode, rb)
	}
	if v != nil {
		_ = json.NewDecoder(resp.Body).Decode(v)
	}
}

func post(t *testing.T, path string) { postJSON(t, path, map[string]string{}, nil) }
