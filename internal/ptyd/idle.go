// Package ptyd is the terminal server that runs inside each Agent Substrate actor.
package ptyd

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

// Capturer returns the current terminal screen as text.
type Capturer interface {
	Capture() (string, error)
}

// IdleTracker decides idleness from what a person would see: the screen content (not raw output bytes,
// because some harnesses repaint an unchanged screen continuously) and the time since the last input.
type IdleTracker struct {
	mu         sync.Mutex
	c          Capturer
	now        func() time.Time
	sampled    bool
	hash       [32]byte
	lastChange time.Time
	lastInput  time.Time
}

func NewIdleTracker(c Capturer, now func() time.Time) *IdleTracker {
	t := now()
	return &IdleTracker{c: c, now: now, lastChange: t, lastInput: t}
}

// Sample captures the screen once and records the time if it changed.
func (t *IdleTracker) Sample() {
	s, err := t.c.Capture()
	if err != nil {
		return
	}
	h := sha256.Sum256([]byte(s))
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.sampled || h != t.hash {
		t.sampled, t.hash, t.lastChange = true, h, t.now()
	}
}

// NoteInput records user input (keystrokes over /tty or /keys).
func (t *IdleTracker) NoteInput() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastInput = t.now()
}

func (t *IdleTracker) ScreenStable() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now().Sub(t.lastChange)
}

func (t *IdleTracker) InputIdle() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now().Sub(t.lastInput)
}

// Run samples every interval while active() reports a running session, until ctx ends.
func (t *IdleTracker) Run(ctx context.Context, every time.Duration, active func() bool) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if active() {
				t.Sample()
			}
		}
	}
}
