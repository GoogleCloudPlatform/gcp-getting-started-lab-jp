package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/ptyd"
	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

// fakeSub is an in-memory Agent Substrate control plane.
type fakeSub struct {
	mu         sync.Mutex
	actors     map[string]*substrate.Actor
	log        []string
	workers    []substrate.Worker
	createErr  error
	suspendErr error
	inflight   int // sessions created and not yet suspended
	maxFlight  int
}

func newFakeSub() *fakeSub { return &fakeSub{actors: map[string]*substrate.Actor{}} }

func (f *fakeSub) record(s string) { f.log = append(f.log, s) }

func (f *fakeSub) CreateActor(_ context.Context, atespace, name, template string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	f.record("create:" + atespace + "/" + name + ":" + template)
	f.inflight++
	f.maxFlight = max(f.maxFlight, f.inflight)
	f.actors[name] = &substrate.Actor{Name: name, Template: template, State: "suspended", Created: time.Now(), Generation: 1}
	return nil
}
func (f *fakeSub) DeleteActor(_ context.Context, atespace, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("delete:" + name)
	delete(f.actors, name)
	return nil
}
func (f *fakeSub) SuspendActor(_ context.Context, atespace, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("suspend:" + name)
	f.inflight--
	if f.suspendErr != nil {
		return f.suspendErr
	}
	if a := f.actors[name]; a != nil {
		a.State, a.WorkerPod = "suspended", ""
		a.Generation++
	}
	return nil
}
func (f *fakeSub) ListActors(context.Context, string) ([]substrate.Actor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []substrate.Actor
	for _, a := range f.actors {
		out = append(out, *a)
	}
	return out, nil
}
func (f *fakeSub) CreateEgressPolicy(_ context.Context, atespace, actor string, p substrate.EgressPolicy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("egress:" + actor + ":" + p.GatewayHost + ":" + p.Audience)
	return nil
}
func (f *fakeSub) ListWorkers(context.Context) ([]substrate.Worker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.workers, nil
}

// suspendedBefore marks an actor as suspended at least once (a resume, not a first start). Substrate gives a new
// actor generation 1 (its template's golden snapshot); its first suspend makes it 2.
func (f *fakeSub) suspendedBefore(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actors[name].Generation = 2
}
func (f *fakeSub) setState(name, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actors[name].State = state
}
func (f *fakeSub) calls() string { f.mu.Lock(); defer f.mu.Unlock(); return strings.Join(f.log, "|") }

// fakeActors stands in for atenet-router + ptyd inside each actor.
type fakeActors struct {
	mu          sync.Mutex
	status      map[string]ptyd.Status
	screen      map[string]string
	statusCalls []string
	dialErrs    []error
	dialDelay   time.Duration // how long a dial takes (a resume restoring a snapshot)
	dials       int
	arrivals    map[string]time.Time // when each message reached the actor
	conns       map[string][]*websocket.Conn
	hang        map[string]bool     // Get on these actors blocks until the caller gives up
	hangAll     bool                // every Get blocks until the caller gives up
	busy        bool                // every dial is parked and answered 503
	posts       map[string][]string // POST bodies per actor+path ("actor /keys")
	seen        []string            // actors in the order their screen was first read
	changing    int                 // the first N actors seen show a screen that changes on every read
	screenCalls []string            // actors whose /screen was read, in order
	srv         *httptest.Server
	received    chan string
	closed      chan string
}

func newFakeActors(t *testing.T) *fakeActors {
	t.Helper()
	fa := &fakeActors{status: map[string]ptyd.Status{}, screen: map[string]string{}, received: make(chan string, 64),
		closed: make(chan string, 64), arrivals: map[string]time.Time{}, conns: map[string][]*websocket.Conn{},
		hang: map[string]bool{}, posts: map[string][]string{}}
	fa.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor := r.URL.Query().Get("actor")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		fa.mu.Lock()
		fa.conns[actor] = append(fa.conns[actor], c)
		fa.mu.Unlock()
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				fa.closed <- actor
				return
			}
			fa.mu.Lock()
			fa.arrivals[actor+":"+string(b)] = time.Now()
			fa.mu.Unlock()
			fa.received <- actor + ":" + string(b)
		}
	}))
	t.Cleanup(fa.srv.Close)
	return fa
}

func (f *fakeActors) Get(ctx context.Context, _, actor, path string) (*http.Response, error) {
	f.mu.Lock()
	if f.hang[actor] || f.hangAll {
		f.mu.Unlock()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer f.mu.Unlock()
	var body []byte
	switch path {
	case "/status":
		f.statusCalls = append(f.statusCalls, actor)
		body, _ = json.Marshal(f.status[actor])
	case "/screen":
		f.screenCalls = append(f.screenCalls, actor)
		idx := slices.Index(f.seen, actor)
		if idx < 0 {
			f.seen = append(f.seen, actor)
			idx = len(f.seen) - 1
		}
		body = []byte(f.screen[actor])
		if idx < f.changing {
			body = []byte(time.Now().String()) // never settles
		}
	default:
		return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func (f *fakeActors) Post(_ context.Context, _, actor, path string, body io.Reader) (*http.Response, error) {
	b, _ := io.ReadAll(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts[actor+" "+path] = append(f.posts[actor+" "+path], string(b))
	return &http.Response{StatusCode: 204, Body: io.NopCloser(bytes.NewReader(nil))}, nil
}

func (f *fakeActors) postsTo(path string) map[string][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string][]string{}
	for k, v := range f.posts {
		if actor, p, _ := strings.Cut(k, " "); p == path {
			out[actor] = append([]string(nil), v...)
		}
	}
	return out
}

func (f *fakeActors) DialWS(ctx context.Context, _, actor, path string) (*websocket.Conn, error) {
	f.mu.Lock()
	f.dials++
	delay := f.dialDelay
	if f.busy {
		f.mu.Unlock()
		return nil, &substrate.DialError{Status: http.StatusServiceUnavailable, Err: context.DeadlineExceeded}
	}
	if len(f.dialErrs) > 0 {
		err := f.dialErrs[0]
		f.dialErrs = f.dialErrs[1:]
		f.mu.Unlock()
		return nil, err
	}
	f.mu.Unlock()
	time.Sleep(delay)
	c, _, err := websocket.Dial(ctx, strings.Replace(f.srv.URL, "http", "ws", 1)+path+"?actor="+actor, nil)
	if err == nil {
		c.SetReadLimit(4 << 20) // as substrate.Router.DialWS does
	}
	return c, err
}

func (f *fakeActors) polled() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.statusCalls...)
}
func (f *fakeActors) dialCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.dials }
func (f *fakeActors) setBusy(b bool) { f.mu.Lock(); f.busy = b; f.mu.Unlock() }

// output writes terminal output from the actor to every connection open to it (one per browser tab).
func (f *fakeActors) output(t *testing.T, actor, data string) {
	t.Helper()
	f.mu.Lock()
	conns := append([]*websocket.Conn(nil), f.conns[actor]...)
	f.mu.Unlock()
	for _, c := range conns {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.Write(ctx, websocket.MessageBinary, []byte(data))
		cancel()
	}
}

func (f *fakeActors) arrivedAt(msg string) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.arrivals[msg]
}

func testConfig() Config {
	return Config{Atespace: "sf-factory", TemplateClaude: "claude-code-1234abcd", TemplateAntigravity: "antigravity-1234abcd",
		GatewayHost: "model-gateway.sf-system.svc.cluster.local", Audience: "sf-model-gateway", IdleSeconds: 30}
}

func newTestFactory(t *testing.T) (*Factory, *fakeSub, *fakeActors) {
	t.Helper()
	sub, fa := newFakeSub(), newFakeActors(t)
	f := New(testConfig(), sub, fa)
	f.RetryDelay = time.Millisecond
	return f, sub, fa
}

// expectEvent waits for the next hub event whose JSON contains every substring.
func expectEvent(t *testing.T, ch <-chan []byte, subs ...string) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case b := <-ch:
			ok := true
			for _, s := range subs {
				ok = ok && strings.Contains(string(b), s)
			}
			if ok {
				return
			}
		case <-timeout:
			t.Fatalf("no event containing %v", subs)
		}
	}
}
