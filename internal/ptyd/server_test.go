package ptyd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeTmux struct {
	mu      sync.Mutex
	started bool
	sent    []string
	screen  string
	attach  func() *exec.Cmd
}

func (f *fakeTmux) Ensure() error    { f.mu.Lock(); defer f.mu.Unlock(); f.started = true; return nil }
func (f *fakeTmux) HasSession() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.started }
func (f *fakeTmux) SendLiteral(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "lit:"+s)
	return nil
}
func (f *fakeTmux) SendKey(k string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "key:"+k)
	return nil
}
func (f *fakeTmux) Capture() (string, error) { f.mu.Lock(); defer f.mu.Unlock(); return f.screen, nil }
func (f *fakeTmux) AttachCmd() *exec.Cmd     { return f.attach() }
func (f *fakeTmux) sentLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.sent, "|")
}

func newTestServer(t *testing.T, tm *fakeTmux, clk *fakeClock) *httptest.Server {
	t.Helper()
	s := &Server{Tmux: tm, Idle: NewIdleTracker(tm, clk.now), Harness: "claude", Now: clk.now,
		BootID: func() string { return "boot-1" }, EnterDelay: time.Millisecond}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// Breaks if a status field is renamed or dropped (factory's idle detector reads these keys).
func TestStatusJSONShape(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tm := &fakeTmux{started: true, screen: "x"}
	ts := newTestServer(t, tm, clk)
	clk.advance(4 * time.Second)
	resp, err := http.Get(ts.URL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := "bootID,harness,inputIdleSec,now,pid,screenStableSec,started"
	if got := strings.Join(keys, ","); got != want {
		t.Fatalf("keys=%s, want %s", got, want)
	}
	if m["started"] != true || m["harness"] != "claude" || m["inputIdleSec"] != float64(4) || m["bootID"] != "boot-1" {
		t.Fatalf("unexpected values: %v", m)
	}
}

// Breaks if malformed input reaches tmux.
func TestKeysRejectsBadJSON(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tm := &fakeTmux{}
	ts := newTestServer(t, tm, clk)
	resp, err := http.Post(ts.URL+"/keys", "application/json", strings.NewReader("{not json"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", resp.StatusCode)
	}
	if got := tm.sentLog(); got != "" {
		t.Fatalf("tmux received %q, want nothing", got)
	}
}

// Breaks if keys are sent in the wrong order, Enter is skipped, or input does not reset idle.
func TestKeysSendsTextThenEnterAndNotesInput(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tm := &fakeTmux{}
	ts := newTestServer(t, tm, clk)
	clk.advance(30 * time.Second)
	resp, err := http.Post(ts.URL+"/keys", "application/json", strings.NewReader(`{"text":"hi","enter":true,"keys":["Escape"]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status=%d, want 204", resp.StatusCode)
	}
	if got := tm.sentLog(); got != "lit:hi|key:Escape|key:Enter" {
		t.Fatalf("sent=%s", got)
	}
	st := getStatus(t, ts.URL)
	if st.InputIdleSec != 0 {
		t.Fatalf("inputIdleSec=%d, want 0 after /keys", st.InputIdleSec)
	}
}

// Breaks if the WebSocket <-> PTY pump drops input or output.
func TestTTYPumpsBytesBothWays(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tm := &fakeTmux{attach: func() *exec.Cmd { return exec.Command("cat") }}
	ts := newTestServer(t, tm, clk)
	clk.advance(30 * time.Second) // so only a NoteInput from /tty can bring inputIdleSec back to 0
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(ts.URL, "http", "ws", 1)+"/tty", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ping-123\n")); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for !strings.Contains(got.String(), "ping-123") {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v (got %q)", err, got.String())
		}
		got.Write(b)
	}
	if st := getStatus(t, ts.URL); st.InputIdleSec != 0 {
		t.Fatalf("inputIdleSec=%d, want 0 after tty input", st.InputIdleSec)
	}
}

// Breaks if resize control messages are written to the PTY as input instead of resizing it.
func TestTTYResizeApplies(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tm := &fakeTmux{attach: func() *exec.Cmd { return exec.Command("sh", "-c", "sleep 0.5; stty size") }}
	ts := newTestServer(t, tm, clk)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(ts.URL, "http", "ws", 1)+"/tty", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":100,"rows":30}`)); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for !strings.Contains(got.String(), "30 100") {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v (got %q)", err, got.String())
		}
		got.Write(b)
	}
}

func getStatus(t *testing.T, base string) Status {
	t.Helper()
	resp, err := http.Get(base + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	return st
}
