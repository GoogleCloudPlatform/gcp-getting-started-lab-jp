package factory

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

const (
	maxReplayGap = time.Second // longest pause kept when replaying keys typed during a resume
	msgNoWorker  = "ワーカーの空きがありません。しばらくしてから入力し直してください"
	msgCrashed   = "セッションが異常終了しました。削除して、新しいセッションを作成してください"
)

// input is one browser message and when it arrived.
type input struct {
	typ  websocket.MessageType
	data []byte
	at   time.Time
}

// dialMode says why the bridge connects to the actor, which decides what the browser is told.
type dialMode int

const (
	attach dialMode = iota // the actor is already running
	start                  // first open of a new session: the actor restores its template's golden snapshot
	resume                 // a session that has been suspended: the actor restores its own snapshot
)

// bridge connects one browser terminal to a session's ptyd /tty. The upstream is nil while suspended.
type bridge struct {
	f       *Factory
	id      string
	browser *websocket.Conn
	ctx     context.Context
	writeMu sync.Mutex

	mu     sync.Mutex
	up     *websocket.Conn
	resize []byte
}

func (f *Factory) addBridge(b *bridge) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bridges[b.id] == nil {
		f.bridges[b.id] = map[*bridge]struct{}{}
	}
	f.bridges[b.id][b] = struct{}{}
}

func (f *Factory) removeBridge(b *bridge) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.bridges[b.id], b)
}

// actor looks a session up in Agent Substrate, the source of truth for its state.
func (f *Factory) actor(ctx context.Context, id string) (substrate.Actor, bool, error) {
	actors, err := f.Sub.ListActors(ctx, f.Cfg.Atespace)
	if err != nil {
		return substrate.Actor{}, false, err
	}
	for _, a := range actors {
		if a.Name == id {
			return a, true, nil
		}
	}
	return substrate.Actor{}, false, nil
}

func running(a substrate.Actor) bool { return a.State == "running" || a.State == "resuming" }

// neverSuspended reports whether a session has not been suspended yet: Substrate gives a new actor generation 1
// (its template's golden snapshot), or 0 if it cold-boots, and each suspend adds one.
func neverSuspended(a substrate.Actor) bool { return a.Generation <= 1 }

// ServeTTY is GET /api/sessions/{id}/tty. Same-origin WebSockets only (the library's default origin check),
// so a web page in the user's browser cannot type into an agent through localhost.
func (f *Factory) ServeTTY(w http.ResponseWriter, r *http.Request, id string) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx := r.Context()
	b := &bridge{f: f, id: id, browser: c, ctx: ctx}
	f.addBridge(b)
	defer f.removeBridge(b)
	defer b.closeUpstream()

	// Messages are read as they arrive, so keys typed while a dial (resume) is in progress keep their timing.
	in := make(chan input, 256)
	go func() {
		defer close(in)
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			in <- input{typ: typ, data: data, at: time.Now()}
		}
	}()

	a, found, err := f.actor(ctx, id)
	switch {
	case err == nil && !found:
		b.sendControl(map[string]any{"type": "error", "message": "セッションが見つかりません"})
		return
	case err == nil && running(a):
		if err := b.dial(ctx, attach); err != nil {
			b.sendControl(map[string]any{"type": "error", "message": "セッションに接続できませんでした"})
			return
		}
	case err == nil && neverSuspended(a):
		// Nobody has used this session yet. Start it now, so the harness is ready when the user types.
		if err := b.dial(ctx, start); err != nil {
			b.dialFailed(ctx, err)
		}
	default:
		b.sendControl(map[string]any{"type": "state", "state": "suspended", "screen": f.CachedScreen(id)})
	}

	var lastAt, lastWrite time.Time
	var pending *input
	for {
		var m input
		if pending != nil {
			m, pending = *pending, nil
		} else {
			var ok bool
			if m, ok = <-in; !ok {
				return
			}
		}
		if b.keepResize(ctx, m) {
			continue
		}
		f.Touch(id)
		up := b.upstream()
		if up == nil {
			if err := b.dial(ctx, b.wakeMode(ctx)); err != nil {
				b.dialFailed(ctx, err)
				// Keys typed during the failed wait go with it: sending them once a worker frees up would submit
				// a half-typed prompt.
				pending = b.dropQueued(ctx, in, time.Now())
				continue
			}
			up = b.upstream()
		}
		if up != nil {
			// Replay keys queued during a resume with the gaps they were typed with: in one burst, a harness
			// such as Claude Code reads the Enter as part of a paste and does not send the prompt.
			if !lastAt.IsZero() {
				if wait := min(m.at.Sub(lastAt), maxReplayGap) - time.Since(lastWrite); wait > 0 {
					time.Sleep(wait)
				}
			}
			_ = up.Write(ctx, m.typ, m.data)
			lastAt, lastWrite = m.at, time.Now()
		}
	}
}

// keepResize stores a terminal resize (replayed after the next dial) and forwards it if connected. It reports
// whether m was a resize.
func (b *bridge) keepResize(ctx context.Context, m input) bool {
	if m.typ != websocket.MessageText || !isResize(m.data) {
		return false
	}
	b.mu.Lock()
	b.resize = append([]byte(nil), m.data...)
	up := b.up
	b.mu.Unlock()
	if up != nil {
		_ = up.Write(ctx, websocket.MessageText, m.data)
	}
	return true
}

// dropQueued discards the input that arrived before t, keeping resizes, and returns the first newer message.
func (b *bridge) dropQueued(ctx context.Context, in <-chan input, t time.Time) *input {
	for {
		select {
		case m, ok := <-in:
			if !ok {
				return nil
			}
			if b.keepResize(ctx, m) {
				continue
			}
			if m.at.After(t) {
				return &m
			}
		default:
			return nil
		}
	}
}

func isResize(data []byte) bool {
	if len(data) == 0 || data[0] != '{' {
		return false
	}
	var m struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &m) == nil && m.Type == "resize"
}

func (b *bridge) upstream() *websocket.Conn { b.mu.Lock(); defer b.mu.Unlock(); return b.up }

// wakeMode decides how a bridge without an upstream connects, from the actor's state in Substrate: attach to a
// running actor (another tab woke it), start a session that has never been suspended, or resume one.
func (b *bridge) wakeMode(ctx context.Context) dialMode {
	a, found, err := b.f.actor(ctx, b.id)
	switch {
	case err == nil && found && running(a):
		return attach
	case err == nil && found && neverSuspended(a):
		return start
	default:
		return resume
	}
}

// dialFailed tells the browser why the session could not be reached: the router answers 503 both while every
// worker is busy and for a crashed actor.
func (b *bridge) dialFailed(ctx context.Context, err error) {
	log.Printf("session %s: connecting to the actor failed: %v", b.id, err)
	msg := msgNoWorker
	if a, found, err := b.f.actor(ctx, b.id); err == nil && found && a.State == "crashed" {
		msg = msgCrashed
	}
	b.sendControl(map[string]any{"type": "error", "message": msg})
}

func (f *Factory) waitBudget() time.Duration {
	if f.WaitBudget > 0 {
		return f.WaitBudget
	}
	return time.Duration(f.IdleSeconds()+15) * time.Second // long enough for an idle session to free a worker
}

// dial connects to the actor through the router. While every worker is busy the router parks the request and
// may answer 503; the dial is retried until the wait budget runs out and the browser is told once to wait.
func (b *bridge) dial(ctx context.Context, mode dialMode) error {
	began := b.f.Now()
	deadline := time.Now().Add(b.f.waitBudget())
	waiting := false
	var conn *websocket.Conn
	for {
		c, err := b.f.Actors.DialWS(ctx, b.f.Cfg.Atespace, b.id, "/tty")
		if err == nil {
			conn = c
			break
		}
		var de *substrate.DialError
		if !errors.As(err, &de) || de.Status != http.StatusServiceUnavailable || time.Now().Add(b.f.RetryDelay).After(deadline) {
			return err
		}
		if !waiting {
			b.sendControl(map[string]any{"type": "waiting"})
			waiting = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(b.f.RetryDelay):
		}
	}
	b.mu.Lock()
	if b.up != nil { // another dial for this tab won the race
		b.mu.Unlock()
		_ = conn.CloseNow()
		return nil
	}
	b.up = conn
	rs := b.resize
	b.mu.Unlock()
	if rs != nil {
		_ = conn.Write(ctx, websocket.MessageText, rs)
	}
	go b.pump(conn)
	ms := b.f.Now().Sub(began).Milliseconds()
	switch mode {
	case attach:
		b.sendControl(map[string]any{"type": "state", "state": "running"})
	case start:
		b.f.Touch(b.id)
		b.sendControl(map[string]any{"type": "started", "ms": ms})
		b.f.Events.Publish(sessionEvent{Type: "session", ID: b.id, State: "running"})
		b.reattachOthers()
	case resume:
		b.f.setResume(b.id, ms)
		b.f.Touch(b.id)
		b.sendControl(map[string]any{"type": "resumed", "ms": ms})
		b.f.Events.Publish(sessionEvent{Type: "session", ID: b.id, State: "running", ResumeMs: &ms})
		b.reattachOthers()
	}
	return nil
}

// reattachOthers connects the session's other tabs, left on the suspended overlay, once this tab woke it.
func (b *bridge) reattachOthers() {
	for _, o := range b.f.sessionBridges(b.id) {
		if o != b && o.upstream() == nil {
			go func(o *bridge) { _ = o.dial(o.ctx, attach) }(o)
		}
	}
}

// pump copies terminal output to the browser until the upstream closes (suspend, crash, browser gone). A browser
// that stops reading is cut off after WriteTimeout instead of holding the bridge forever.
func (b *bridge) pump(conn *websocket.Conn) {
	for {
		_, data, err := conn.Read(b.ctx)
		if err != nil {
			b.mu.Lock()
			if b.up == conn {
				b.up = nil
			}
			b.mu.Unlock()
			return
		}
		wctx, cancel := context.WithTimeout(b.ctx, b.f.WriteTimeout)
		b.writeMu.Lock()
		err = b.browser.Write(wctx, websocket.MessageBinary, data)
		b.writeMu.Unlock()
		cancel()
		if err != nil {
			return
		}
	}
}

func (b *bridge) sendControl(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	_ = b.browser.Write(ctx, websocket.MessageText, data)
}

func (b *bridge) closeUpstream() {
	b.mu.Lock()
	up := b.up
	b.up = nil
	b.mu.Unlock()
	if up != nil {
		_ = up.CloseNow()
	}
}
