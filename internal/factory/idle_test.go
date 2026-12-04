package factory

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/ptyd"
	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

func addActor(sub *fakeSub, name, state string, created time.Time) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	sub.actors[name] = &substrate.Actor{Name: name, State: state, Created: created}
}

// Breaks if the detector polls a suspended actor (polling through the router would wake it).
func TestIdleDetectorNeverPollsSuspended(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	old := time.Now().Add(-time.Hour)
	addActor(sub, "s-cc-aaaaaa", "running", old)
	addActor(sub, "s-ag-bbbbbb", "suspended", old)
	f.Tick(context.Background())
	if got := fa.polled(); len(got) != 1 || got[0] != "s-cc-aaaaaa" {
		t.Fatalf("polled %v, want only the running session", got)
	}
}

// Breaks if a session is suspended while its screen is still changing, or not suspended once idle (Review Focus 2).
func TestIdleDetectorWaitsForStableScreen(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	events, cancel := f.Events.Subscribe()
	defer cancel()
	addActor(sub, "s-cc-aaaaaa", "running", time.Now().Add(-time.Hour))
	fa.screen["s-cc-aaaaaa"] = "❯ done"
	fa.status["s-cc-aaaaaa"] = ptyd.Status{Started: true, ScreenStableSec: 10, InputIdleSec: 40}
	f.Tick(context.Background())
	if sub.calls() != "" {
		t.Fatalf("suspended while the screen was changing: %s", sub.calls())
	}
	fa.mu.Lock()
	fa.status["s-cc-aaaaaa"] = ptyd.Status{Started: true, ScreenStableSec: 31, InputIdleSec: 31}
	fa.mu.Unlock()
	f.Tick(context.Background())
	if sub.calls() != "suspend:s-cc-aaaaaa" {
		t.Fatalf("calls=%q, want suspend", sub.calls())
	}
	if f.CachedScreen("s-cc-aaaaaa") != "❯ done" {
		t.Fatalf("screen not cached before suspend: %q", f.CachedScreen("s-cc-aaaaaa"))
	}
	expectEvent(t, events, `"id":"s-cc-aaaaaa"`, `"state":"suspended"`)
}

// Breaks if restored-from-golden timestamps (ancient lastInput) suspend a brand-new session, or if a session
// that was just resumed or typed into is suspended before the user's keystroke lands.
func TestIdleDetectorGraceForNewAndActiveSessions(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-newnew", "running", time.Now().Add(-5*time.Second))
	fa.status["s-cc-newnew"] = ptyd.Status{Started: false, ScreenStableSec: 86400, InputIdleSec: 86400}
	addActor(sub, "s-ag-active", "running", time.Now().Add(-time.Hour))
	fa.status["s-ag-active"] = ptyd.Status{Started: true, ScreenStableSec: 900, InputIdleSec: 900}
	f.Touch("s-ag-active")
	f.Tick(context.Background())
	if sub.calls() != "" {
		t.Fatalf("suspended a new or just-active session: %s", sub.calls())
	}
}

func TestSetIdleSecondsBounds(t *testing.T) {
	f, _, _ := newTestFactory(t)
	for _, bad := range []int{0, 4, 3601} {
		if err := f.SetIdleSeconds(bad); err == nil {
			t.Errorf("SetIdleSeconds(%d) accepted", bad)
		}
	}
	if err := f.SetIdleSeconds(15); err != nil || f.IdleSeconds() != 15 {
		t.Fatalf("SetIdleSeconds(15): err=%v now=%d", err, f.IdleSeconds())
	}
}

// Breaks if one session that never answers its status request stops auto-suspend for every other session.
func TestTickNotBlockedByHungSession(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	f.CallTimeout = 100 * time.Millisecond
	old := time.Now().Add(-time.Hour)
	addActor(sub, "s-cc-hunghg", "running", old)
	addActor(sub, "s-cc-idleid", "running", old)
	fa.mu.Lock()
	fa.hang["s-cc-hunghg"] = true
	fa.status["s-cc-idleid"] = ptyd.Status{ScreenStableSec: 60, InputIdleSec: 60}
	fa.mu.Unlock()
	done := make(chan struct{})
	go func() { f.Tick(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Tick blocked on a session that never answers")
	}
	if !strings.Contains(sub.calls(), "suspend:s-cc-idleid") {
		t.Fatalf("idle session not suspended: %s", sub.calls())
	}
}
