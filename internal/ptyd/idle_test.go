package ptyd

import (
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type seqCapturer struct {
	screens []string
	i       int
}

func (s *seqCapturer) Capture() (string, error) {
	v := s.screens[s.i]
	if s.i < len(s.screens)-1 {
		s.i++
	}
	return v, nil
}

// Breaks if a changed screen does not reset the stable timer, or an unchanged one does.
func TestScreenStableResetsOnChange(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tr := NewIdleTracker(&seqCapturer{screens: []string{"a", "a", "b", "b", "b"}}, clk.now)
	tr.Sample() // t=0 "a"
	clk.advance(time.Second)
	tr.Sample() // t=1 "a"
	clk.advance(time.Second)
	tr.Sample() // t=2 "b" -> changed
	if got := tr.ScreenStable(); got != 0 {
		t.Fatalf("after change: ScreenStable()=%v, want 0", got)
	}
	clk.advance(time.Second)
	tr.Sample() // t=3 "b"
	clk.advance(time.Second)
	tr.Sample() // t=4 "b"
	if got := tr.ScreenStable(); got != 2*time.Second {
		t.Fatalf("after two identical samples: ScreenStable()=%v, want 2s", got)
	}
}

// Breaks if input does not reset the input-idle timer or the timer does not grow.
func TestNoteInputResetsInputIdle(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	tr := NewIdleTracker(&seqCapturer{screens: []string{"a"}}, clk.now)
	clk.advance(10 * time.Second)
	if got := tr.InputIdle(); got != 10*time.Second {
		t.Fatalf("InputIdle()=%v, want 10s", got)
	}
	tr.NoteInput()
	if got := tr.InputIdle(); got != 0 {
		t.Fatalf("after NoteInput: InputIdle()=%v, want 0", got)
	}
	clk.advance(3 * time.Second)
	if got := tr.InputIdle(); got != 3*time.Second {
		t.Fatalf("InputIdle()=%v, want 3s", got)
	}
}
