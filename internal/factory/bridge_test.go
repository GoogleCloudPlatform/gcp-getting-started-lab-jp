package factory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

type frame struct {
	typ  websocket.MessageType
	data []byte
}

// browser is a test terminal. Frames are read in the background (a read with a deadline would close the
// connection), so helpers can wait for a message or sample what arrives in a time window.
type browser struct {
	t      *testing.T
	c      *websocket.Conn
	frames chan frame
}

// dialTTY opens a terminal WebSocket to a session and never reads from it unless the caller does.
func dialTTY(t *testing.T, f *Factory, id string) *websocket.Conn {
	t.Helper()
	srv := httptest.NewServer(f.Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(srv.URL, "http", "ws", 1)+"/api/sessions/"+id+"/tty", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func openBrowser(t *testing.T, f *Factory, id string) *browser {
	t.Helper()
	b := &browser{t: t, c: dialTTY(t, f, id), frames: make(chan frame, 4096)}
	go func() {
		defer close(b.frames)
		for {
			typ, data, err := b.c.Read(context.Background())
			if err != nil {
				return
			}
			b.frames <- frame{typ, data}
		}
	}()
	return b
}

// next returns the next frame, or false when none arrives before the deadline or the connection closed.
func (b *browser) next(deadline <-chan time.Time) (frame, bool) {
	select {
	case fr, ok := <-b.frames:
		return fr, ok
	case <-deadline:
		return frame{}, false
	}
}

func (b *browser) send(typ websocket.MessageType, s string) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.c.Write(ctx, typ, []byte(s)); err != nil {
		b.t.Fatal(err)
	}
}

// control reads frames until a control message of the wanted type arrives; it returns the message and the
// types of all control messages seen on the way.
func (b *browser) control(want string) (map[string]any, []string) {
	b.t.Helper()
	deadline := time.After(5 * time.Second)
	var seen []string
	for {
		fr, ok := b.next(deadline)
		if !ok {
			b.t.Fatalf("waiting for %q: none arrived (seen %v)", want, seen)
		}
		var m map[string]any
		if fr.typ != websocket.MessageText || json.Unmarshal(fr.data, &m) != nil {
			continue
		}
		seen = append(seen, m["type"].(string))
		if m["type"] == want {
			return m, seen
		}
	}
}

// stateMsg reads control messages until a state message with the wanted state arrives.
func (b *browser) stateMsg(want string) map[string]any {
	b.t.Helper()
	for {
		if m, _ := b.control("state"); m["state"] == want {
			return m
		}
	}
}

func receive(t *testing.T, fa *fakeActors, want string) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case got := <-fa.received:
			if got == want {
				return
			}
		case <-timeout:
			t.Fatalf("upstream never received %q", want)
		}
	}
}

// Review Focus 1: a suspended session shows its last screen, does not wake on open, and resumes on the first key.
func TestBridgeResumesOnFirstKeystroke(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ previous screen")
	b := openBrowser(t, f, "s-cc-aaaaaa")
	m, _ := b.control("state")
	if m["state"] != "suspended" || m["screen"] != "❯ previous screen" {
		t.Fatalf("state message=%v", m)
	}
	if fa.dialCount() != 0 {
		t.Fatalf("opening a suspended session dialed the actor (%d)", fa.dialCount())
	}
	b.send(websocket.MessageBinary, "x")
	r, _ := b.control("resumed")
	if ms, ok := r["ms"].(float64); !ok || ms < 0 {
		t.Fatalf("resumed message=%v", r)
	}
	receive(t, fa, "s-cc-aaaaaa:x")
	if f.LastResumeMs("s-cc-aaaaaa") < 0 {
		t.Fatal("resume time not recorded")
	}
}

// Breaks if a session nobody has opened yet is shown as suspended: CreateActor leaves a new actor SUSPENDED on
// its template's golden snapshot, so the factory has no cached screen for it. Opening it must start it at once
// (the harness is ready when the user types) and report a start time, not a resume time.
func TestBridgeStartsNewSessionOnOpen(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now())
	sub.mu.Lock()
	sub.actors["s-cc-aaaaaa"].Generation = 1 // as Substrate reports a new actor: generation 1 is the golden snapshot
	sub.mu.Unlock()
	b := openBrowser(t, f, "s-cc-aaaaaa")
	m, seen := b.control("started")
	if ms, ok := m["ms"].(float64); !ok || ms < 0 {
		t.Fatalf("started message=%v", m)
	}
	for _, s := range seen {
		if s == "state" || s == "resumed" {
			t.Fatalf("a new session got %q before it started (seen %v)", s, seen)
		}
	}
	if fa.dialCount() != 1 {
		t.Fatalf("dials=%d before any key, want 1", fa.dialCount())
	}
	b.send(websocket.MessageBinary, "x")
	receive(t, fa, "s-cc-aaaaaa:x")
	if got := f.LastResumeMs("s-cc-aaaaaa"); got != -1 {
		t.Fatalf("a first start was recorded as a resume (%d ms)", got)
	}
}

// Review Focus 3: two tabs on one session both get the suspend notice and both upstreams close.
func TestSuspendClosesAllBridges(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "running", time.Now().Add(-time.Hour))
	fa.screen["s-cc-aaaaaa"] = "❯ idle"
	b1, b2 := openBrowser(t, f, "s-cc-aaaaaa"), openBrowser(t, f, "s-cc-aaaaaa")
	b1.send(websocket.MessageBinary, "one")
	receive(t, fa, "s-cc-aaaaaa:one")
	b2.send(websocket.MessageBinary, "two")
	receive(t, fa, "s-cc-aaaaaa:two")
	if err := f.Suspend(context.Background(), "s-cc-aaaaaa"); err != nil {
		t.Fatal(err)
	}
	for _, b := range []*browser{b1, b2} {
		if m := b.stateMsg("suspended"); m["screen"] != "❯ idle" {
			t.Fatalf("state message=%v", m)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-fa.closed:
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d of 2 upstreams closed", i)
		}
	}
	if !strings.Contains(sub.calls(), "suspend:s-cc-aaaaaa") {
		t.Fatalf("calls=%s", sub.calls())
	}
}

// Review Focus 5: router request parking returns 503 when every worker is busy.
func TestDialRetriesOnParking503(t *testing.T) {
	park := func() error {
		return &substrate.DialError{Status: http.StatusServiceUnavailable, Err: context.DeadlineExceeded}
	}
	t.Run("recovers", func(t *testing.T) {
		f, sub, fa := newTestFactory(t)
		addActor(sub, "s-ag-bbbbbb", "suspended", time.Now().Add(-time.Hour))
		sub.suspendedBefore("s-ag-bbbbbb")
		f.setCachedScreen("s-ag-bbbbbb", "> idle")
		fa.dialErrs = []error{park(), park()}
		b := openBrowser(t, f, "s-ag-bbbbbb")
		b.control("state")
		b.send(websocket.MessageBinary, "y")
		_, seen := b.control("resumed")
		waiting := 0
		for _, s := range seen {
			if s == "waiting" {
				waiting++
			}
		}
		if waiting != 1 {
			t.Fatalf("control messages %v, want exactly one waiting", seen)
		}
		receive(t, fa, "s-ag-bbbbbb:y")
	})
	t.Run("keeps retrying for the wait budget, then gives up", func(t *testing.T) {
		f, sub, fa := newTestFactory(t)
		f.RetryDelay = 10 * time.Millisecond
		f.WaitBudget = 300 * time.Millisecond
		addActor(sub, "s-ag-bbbbbb", "suspended", time.Now().Add(-time.Hour))
		sub.suspendedBefore("s-ag-bbbbbb")
		f.setCachedScreen("s-ag-bbbbbb", "> idle")
		fa.setBusy(true)
		b := openBrowser(t, f, "s-ag-bbbbbb")
		b.control("state")
		b.send(websocket.MessageBinary, "y")
		if m, _ := b.control("error"); !strings.Contains(m["message"].(string), "ワーカー") {
			t.Fatalf("error=%v", m)
		}
		if fa.dialCount() < 10 {
			t.Fatalf("dials=%d, want retries for the whole 300 ms budget", fa.dialCount())
		}
	})
}

// Breaks if keys typed while a session resumes reach the harness in one burst. Claude Code then reads the Enter
// as part of a paste and leaves the prompt unsent (seen in the live e2e after a 1.4 s resume from Cloud Storage).
func TestBridgeKeepsTypingRhythmDuringResume(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ idle")
	fa.dialDelay = 700 * time.Millisecond
	b := openBrowser(t, f, "s-cc-aaaaaa")
	b.control("state")
	b.send(websocket.MessageBinary, "hello")
	time.Sleep(300 * time.Millisecond)
	b.send(websocket.MessageBinary, "\r")
	receive(t, fa, "s-cc-aaaaaa:hello")
	receive(t, fa, "s-cc-aaaaaa:\r")
	gap := fa.arrivedAt("s-cc-aaaaaa:\r").Sub(fa.arrivedAt("s-cc-aaaaaa:hello"))
	if gap < 250*time.Millisecond {
		t.Fatalf("keys typed 300 ms apart reached the actor %v apart", gap)
	}
}

// Breaks if a resize sent while suspended is lost, leaving the resumed TUI at the default size.
func TestBridgeReplaysResizeOnDial(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ idle")
	b := openBrowser(t, f, "s-cc-aaaaaa")
	b.control("state")
	b.send(websocket.MessageText, `{"type":"resize","cols":99,"rows":33}`)
	b.send(websocket.MessageBinary, "k")
	receive(t, fa, `s-cc-aaaaaa:{"type":"resize","cols":99,"rows":33}`)
	receive(t, fa, "s-cc-aaaaaa:k")
}

// binary reads frames until a binary frame with the wanted payload arrives.
func (b *browser) binary(want string) {
	b.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		fr, ok := b.next(deadline)
		if !ok {
			b.t.Fatalf("waiting for output %q: none arrived", want)
		}
		if fr.typ == websocket.MessageBinary && string(fr.data) == want {
			return
		}
	}
}

// controls collects the control messages that arrive within d, as "type" or "type:state".
func (b *browser) controls(d time.Duration) []string {
	deadline := time.After(d)
	var seen []string
	for {
		fr, ok := b.next(deadline)
		if !ok {
			return seen
		}
		var m map[string]any
		if fr.typ != websocket.MessageText || json.Unmarshal(fr.data, &m) != nil {
			continue
		}
		k, _ := m["type"].(string)
		if st, ok := m["state"].(string); ok {
			k += ":" + st
		}
		seen = append(seen, k)
	}
}

func waitConns(t *testing.T, fa *fakeActors, actor string, n int) {
	t.Helper()
	for i := 0; i < 300; i++ {
		fa.mu.Lock()
		got := len(fa.conns[actor])
		fa.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fewer than %d connections to %s", n, actor)
}

// Breaks if a session that has been suspended before wakes up as soon as its terminal opens because the factory
// lost its cached screen (every deploy restarts the factory). It must show the suspended overlay and resume on a key.
func TestBridgeShowsSuspendedAfterFactoryRestart(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	b := openBrowser(t, f, "s-cc-aaaaaa")
	if m, _ := b.control("state"); m["state"] != "suspended" {
		t.Fatalf("state message=%v", m)
	}
	if fa.dialCount() != 0 {
		t.Fatalf("opening a suspended session dialed it (%d)", fa.dialCount())
	}
	b.send(websocket.MessageBinary, "x")
	if _, seen := b.control("resumed"); strings.Contains(strings.Join(seen, ","), "started") {
		t.Fatalf("a resume was reported as a first start: %v", seen)
	}
	receive(t, fa, "s-cc-aaaaaa:x")
}

// Review Focus 3: after one tab resumes the session, a tab left on the suspended overlay is re-attached: it sees
// the session running and the actor's output, its keys reach the actor, and they are not recorded as a resume.
func TestSecondTabFollowsResume(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ idle")
	a, b := openBrowser(t, f, "s-cc-aaaaaa"), openBrowser(t, f, "s-cc-aaaaaa")
	a.control("state")
	b.control("state")
	b.send(websocket.MessageBinary, "x")
	b.control("resumed")
	receive(t, fa, "s-cc-aaaaaa:x")
	resume := f.LastResumeMs("s-cc-aaaaaa")
	if m, _ := a.control("state"); m["state"] != "running" {
		t.Fatalf("other tab got %v, want state running", m)
	}
	waitConns(t, fa, "s-cc-aaaaaa", 2)
	fa.output(t, "s-cc-aaaaaa", "hello")
	a.binary("hello")
	b.binary("hello")
	a.send(websocket.MessageBinary, "y")
	receive(t, fa, "s-cc-aaaaaa:y")
	if got := f.LastResumeMs("s-cc-aaaaaa"); got != resume {
		t.Fatalf("the other tab's key changed the recorded resume time %d → %d", resume, got)
	}
}

// Breaks if browsers are told a session is suspended before Substrate has suspended it: when SuspendActor fails,
// the session keeps running, so the terminal must stay attached and usable.
func TestFailedSuspendKeepsSessionAttached(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "running", time.Now().Add(-time.Hour))
	fa.screen["s-cc-aaaaaa"] = "❯ idle"
	b := openBrowser(t, f, "s-cc-aaaaaa")
	b.send(websocket.MessageBinary, "one")
	receive(t, fa, "s-cc-aaaaaa:one")
	sub.mu.Lock()
	sub.suspendErr = errors.New("ABORTED: snapshot generation conflict")
	sub.mu.Unlock()
	if err := f.Suspend(context.Background(), "s-cc-aaaaaa"); err == nil {
		t.Fatal("Suspend returned nil after SuspendActor failed")
	}
	if seen := b.controls(300 * time.Millisecond); strings.Contains(strings.Join(seen, ","), "state:suspended") {
		t.Fatalf("browser was told the session is suspended: %v", seen)
	}
	b.send(websocket.MessageBinary, "two")
	receive(t, fa, "s-cc-aaaaaa:two")
}

// Breaks if a browser that stops reading (a laptop asleep during a long turn) holds up the suspend of its session.
func TestSuspendNotBlockedByStalledBrowser(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-aaaaaa", "running", time.Now().Add(-time.Hour))
	fa.screen["s-cc-aaaaaa"] = "❯ idle"
	_ = dialTTY(t, f, "s-cc-aaaaaa") // never read from
	waitConns(t, fa, "s-cc-aaaaaa", 1)
	chunk := strings.Repeat("x", 64<<10)
	stop, full := make(chan struct{}), make(chan struct{})
	defer close(stop)
	go func() {
		var once sync.Once
		for i := 0; i < 4000; i++ {
			select {
			case <-stop:
				return
			default:
			}
			t0 := time.Now()
			fa.output(t, "s-cc-aaaaaa", chunk)
			if time.Since(t0) > 500*time.Millisecond { // backpressure reached the actor: every buffer is full
				once.Do(func() { close(full) })
			}
		}
	}()
	select {
	case <-full:
	case <-time.After(30 * time.Second):
		t.Fatal("the flood never filled the buffers")
	}
	done := make(chan error, 1)
	go func() { done <- f.Suspend(context.Background(), "s-cc-aaaaaa") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Suspend blocked behind a browser that stopped reading")
	}
	if !strings.Contains(sub.calls(), "suspend:s-cc-aaaaaa") {
		t.Fatalf("calls=%s", sub.calls())
	}
}

// Review Focus 5: when no worker frees up in time, the keys typed during the wait are dropped together with the
// error, so a half-typed prompt is never sent once a worker frees up.
func TestFailedResumeDropsQueuedKeys(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	f.RetryDelay = 100 * time.Millisecond
	f.WaitBudget = 300 * time.Millisecond
	addActor(sub, "s-cc-aaaaaa", "suspended", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ idle")
	fa.setBusy(true)
	b := openBrowser(t, f, "s-cc-aaaaaa")
	b.control("state")
	b.send(websocket.MessageBinary, "h")
	b.send(websocket.MessageBinary, "i")
	b.send(websocket.MessageBinary, "\r")
	b.control("error")
	fa.setBusy(false)
	time.Sleep(300 * time.Millisecond)
	b.send(websocket.MessageBinary, "x")
	receive(t, fa, "s-cc-aaaaaa:x")
	for _, k := range []string{"h", "i", "\r"} {
		if !fa.arrivedAt("s-cc-aaaaaa:" + k).IsZero() {
			t.Fatalf("key %q typed during the failed wait reached the actor", k)
		}
	}
}

// Breaks if a crashed session is reported as "no free worker": the router answers 503 for it too.
func TestDialFailureOnCrashedActorSaysSo(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	f.WaitBudget = 50 * time.Millisecond
	addActor(sub, "s-cc-aaaaaa", "crashed", time.Now().Add(-time.Hour))
	sub.suspendedBefore("s-cc-aaaaaa")
	f.setCachedScreen("s-cc-aaaaaa", "❯ idle")
	fa.setBusy(true)
	b := openBrowser(t, f, "s-cc-aaaaaa")
	b.control("state")
	b.send(websocket.MessageBinary, "y")
	if m, _ := b.control("error"); !strings.Contains(m["message"].(string), "異常終了") {
		t.Fatalf("error=%v", m)
	}
}
