package gateway

import (
	"sync"
	"time"
)

// Call is one model request seen by the gateway (shown in the console's governance view).
type Call struct {
	Seq       int64     `json:"seq"`
	Time      time.Time `json:"time"`
	Actor     string    `json:"actor"`
	Kind      string    `json:"kind"`
	Requested string    `json:"requested"`
	Model     string    `json:"model"`
	Routed    bool      `json:"routed"`
	Blocked   bool      `json:"blocked"`
	Status    int       `json:"status"`
	LatencyMs int64     `json:"latencyMs"`
}

// CallLog keeps the most recent calls in memory.
type CallLog struct {
	mu    sync.Mutex
	max   int
	seq   int64
	calls []Call
}

func NewCallLog(max int) *CallLog { return &CallLog{max: max} }

// Add assigns the next sequence number (and the time if unset) and stores the call.
func (l *CallLog) Add(c Call) Call {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	c.Seq = l.seq
	if c.Time.IsZero() {
		c.Time = time.Now()
	}
	l.calls = append(l.calls, c)
	if len(l.calls) > l.max {
		l.calls = l.calls[len(l.calls)-l.max:]
	}
	return c
}

// Since returns the stored calls with Seq > seq and the latest sequence number.
func (l *CallLog) Since(seq int64) ([]Call, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Call
	for _, c := range l.calls {
		if c.Seq > seq {
			out = append(out, c)
		}
	}
	return out, l.seq
}
