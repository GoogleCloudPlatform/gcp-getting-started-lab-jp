package factory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

// ActorTransport reaches a session's ptyd through atenet-router (*substrate.Router).
type ActorTransport interface {
	Get(ctx context.Context, atespace, actor, path string) (*http.Response, error)
	Post(ctx context.Context, atespace, actor, path string, body io.Reader) (*http.Response, error)
	DialWS(ctx context.Context, atespace, actor, path string) (*websocket.Conn, error)
}

var ErrHarnessDisabled = errors.New("harness not available")

type Factory struct {
	Cfg              Config
	Sub              substrate.Client
	Actors           ActorTransport
	Events           *Hub
	HTTP             *http.Client
	Now              func() time.Time
	RetryDelay       time.Duration // between attempts while router request parking returns 503
	WaitBudget       time.Duration // how long a resume may wait for a free worker (0: IDLE_SECONDS + 15 s)
	CallTimeout      time.Duration // per-session timeout for the idle detector's calls to an actor
	WriteTimeout     time.Duration // a browser that does not take terminal output for this long is disconnected
	TaskReadyTimeout time.Duration // how long 「まとめて依頼」 waits for a harness to settle before typing its task
	tasks            taskRunner
	BulkPoll         time.Duration // screen poll interval during bulk create

	mu          sync.Mutex
	idle        int
	bridges     map[string]map[*bridge]struct{}
	screens     map[string]string
	suspendedAt map[string]time.Time // when the factory last suspended each session (orders the floor)
	resumeMs    map[string]int64
	activity    map[string]time.Time
}

func New(cfg Config, sub substrate.Client, actors ActorTransport) *Factory {
	if cfg.IdleSeconds == 0 {
		cfg.IdleSeconds = 30
	}
	if cfg.ClaudeModelLabel == "" {
		cfg.ClaudeModelLabel = "Claude Sonnet 5.5"
	}
	if cfg.GeminiModelLabel == "" {
		cfg.GeminiModelLabel = "Gemini 4 Neon"
	}
	return &Factory{Cfg: cfg, Sub: sub, Actors: actors, Events: NewHub(), HTTP: &http.Client{Timeout: 10 * time.Second},
		Now: time.Now, RetryDelay: time.Second, CallTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second,
		TaskReadyTimeout: 90 * time.Second,
		BulkPoll:         time.Second, idle: cfg.IdleSeconds,
		bridges: map[string]map[*bridge]struct{}{}, screens: map[string]string{}, resumeMs: map[string]int64{},
		suspendedAt: map[string]time.Time{},
		activity:    map[string]time.Time{}}
}

func (f *Factory) IdleSeconds() int { f.mu.Lock(); defer f.mu.Unlock(); return f.idle }

func (f *Factory) SetIdleSeconds(n int) error {
	if n < 5 || n > 3600 {
		return fmt.Errorf("idleSeconds must be between 5 and 3600")
	}
	f.mu.Lock()
	f.idle = n
	f.mu.Unlock()
	return nil
}

// Touch records user activity (keystrokes, resumes) so the idle detector leaves the session alone.
func (f *Factory) Touch(id string) { f.mu.Lock(); f.activity[id] = f.Now(); f.mu.Unlock() }

func (f *Factory) recentlyActive(id string, d time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.activity[id]
	return ok && f.Now().Sub(t) < d
}

func (f *Factory) CachedScreen(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.screens[id]
}

func (f *Factory) setCachedScreen(id, s string) { f.mu.Lock(); f.screens[id] = s; f.mu.Unlock() }

// LastResumeMs returns the last measured resume time, or -1.
func (f *Factory) LastResumeMs(id string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.resumeMs[id]; ok {
		return v
	}
	return -1
}

func (f *Factory) setResume(id string, ms int64) { f.mu.Lock(); f.resumeMs[id] = ms; f.mu.Unlock() }

func (f *Factory) CreateSession(ctx context.Context, h Harness) (string, error) {
	tpl := f.Cfg.template(h)
	if tpl == "" {
		return "", ErrHarnessDisabled
	}
	id := NewSessionID(h)
	if err := f.Sub.CreateActor(ctx, f.Cfg.Atespace, id, tpl); err != nil {
		return "", err
	}
	p := substrate.EgressPolicy{GatewayHost: f.Cfg.GatewayHost, Audience: f.Cfg.Audience}
	if err := f.Sub.CreateEgressPolicy(ctx, f.Cfg.Atespace, id, p); err != nil {
		_ = f.Sub.DeleteActor(ctx, f.Cfg.Atespace, id)
		return "", err
	}
	f.Touch(id)
	f.Events.Publish(sessionEvent{Type: "session", ID: id, State: "running"})
	return id, nil
}

func (f *Factory) fetchScreen(ctx context.Context, id string) (string, error) {
	resp, err := f.Actors.Get(ctx, f.Cfg.Atespace, id, "/screen")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("screen: status %d: %v", resp.StatusCode, err)
	}
	return string(b), nil
}

func (f *Factory) sessionBridges(id string) []*bridge {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*bridge
	for b := range f.bridges[id] {
		out = append(out, b)
	}
	return out
}

// Suspend caches the screen, detaches every browser's upstream (browsers stay open) and suspends the actor.
// Browsers are told only after Substrate has suspended it; if that fails they are attached again. Telling them
// never waits on a browser that has stopped reading.
func (f *Factory) Suspend(ctx context.Context, id string) error {
	sctx, cancel := context.WithTimeout(ctx, f.CallTimeout)
	if s, err := f.fetchScreen(sctx, id); err == nil {
		f.setCachedScreen(id, s)
	}
	cancel()
	screen := f.CachedScreen(id)
	bridges := f.sessionBridges(id)
	for _, b := range bridges {
		b.closeUpstream()
	}
	if err := f.Sub.SuspendActor(ctx, f.Cfg.Atespace, id); err != nil {
		for _, b := range bridges {
			go func(b *bridge) { _ = b.dial(b.ctx, attach) }(b)
		}
		return err
	}
	f.markSuspended(id, f.Now())
	for _, b := range bridges {
		go b.sendControl(map[string]any{"type": "state", "state": "suspended", "screen": screen})
	}
	f.Events.Publish(sessionEvent{Type: "session", ID: id, State: "suspended"})
	return nil
}

func (f *Factory) Delete(ctx context.Context, id string) error {
	for _, b := range f.sessionBridges(id) {
		b.sendControl(map[string]any{"type": "error", "message": "セッションは削除されました"})
		b.closeUpstream()
	}
	if err := f.Sub.DeleteActor(ctx, f.Cfg.Atespace, id); err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.screens, id)
	delete(f.suspendedAt, id)
	delete(f.resumeMs, id)
	delete(f.activity, id)
	f.mu.Unlock()
	f.Events.Publish(sessionEvent{Type: "session", ID: id, State: "deleted"})
	return nil
}
