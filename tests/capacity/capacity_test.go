//go:build capacity

// Density and burst-resume measurement on the deployed stack (tests/capacity/capacity.sh).
// Creates COUNT sessions with POST /api/bulk (each starts its harness, then is suspended), wakes them one at a
// time, then in concurrent bursts. Every woken session is suspended right after it reports its resume time, so
// later wakers in a burst wait in router request parking until a worker frees up.
package capacity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var (
	base    = envOr("FACTORY_URL", "http://localhost:18080")
	harness = envOr("HARNESS", "claude-code")
	count   = atoi(envOr("COUNT", "100"))
	outFile = envOr("RESULTS_FILE", "capacity-results.json")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

type session struct{ ID, State string }

type wake struct {
	ms      int64
	waited  bool
	errored bool
}

type phase struct {
	Name        string `json:"name"`
	Wakes       int    `json:"wakes"`
	P50Ms       int64  `json:"p50Ms"`
	P95Ms       int64  `json:"p95Ms"`
	MaxMs       int64  `json:"maxMs"`
	WaitedCount int    `json:"waitedCount"`
	ErrorCount  int    `json:"errorCount"`
}

func TestCapacity(t *testing.T) {
	before := sessionsByState(t)
	start := time.Now()
	post(t, "/api/bulk", fmt.Sprintf(`{"harness":%q,"count":%d}`, harness, count))
	var ids []string
	for time.Since(start) < 30*time.Minute {
		ids = ids[:0]
		for _, s := range listSessions(t) {
			if _, old := before[s.ID]; !old && s.State == "suspended" {
				ids = append(ids, s.ID)
			}
		}
		if len(ids) >= count {
			break
		}
		time.Sleep(5 * time.Second)
	}
	if len(ids) < count {
		t.Fatalf("only %d of %d bulk sessions suspended", len(ids), count)
	}
	t.Logf("%d sessions created and suspended in %s", len(ids), time.Since(start).Round(time.Second))
	var workers struct {
		Workers []struct{ Pod string } `json:"workers"`
	}
	getJSON(t, "/api/workers", &workers)

	var phases []phase
	var seq []wake
	for _, id := range ids {
		seq = append(seq, wakeOnce(t, id))
	}
	phases = append(phases, summarize("one at a time", seq))
	for _, n := range []int{10, 20, 30} {
		var all []wake
		for i := 0; i+n <= len(ids) && i < n; i += n { // one burst of n (30 short wakes on 10 workers)
			var mu sync.Mutex
			var wg sync.WaitGroup
			for _, id := range ids[i : i+n] {
				wg.Add(1)
				go func(id string) {
					defer wg.Done()
					w := wakeOnce(t, id)
					mu.Lock()
					all = append(all, w)
					mu.Unlock()
				}(id)
			}
			wg.Wait()
		}
		phases = append(phases, summarize(fmt.Sprintf("bursts of %d", n), all))
	}
	report := map[string]any{"harness": harness, "sessions": len(ids), "workers": len(workers.Workers),
		"sessionsPerWorker": float64(len(ids)) / float64(len(workers.Workers)), "phases": phases, "date": time.Now().Format(time.RFC3339)}
	b, _ := json.MarshalIndent(report, "", "  ")
	_ = os.WriteFile(outFile, b, 0o644)
	t.Logf("report:\n%s", b)
	for _, id := range ids {
		req, _ := http.NewRequest(http.MethodDelete, base+"/api/sessions/"+id, nil)
		_, _ = http.DefaultClient.Do(req)
	}
}

// wakeOnce opens the session's terminal, presses a key (then erases it), records the resume time the factory
// reports, and suspends the session again.
func wakeOnce(t *testing.T, id string) wake {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(base, "http", "ws", 1)+"/api/sessions/"+id+"/tty", nil)
	if err != nil {
		return wake{errored: true}
	}
	defer c.CloseNow()
	var w wake
	_ = c.Write(ctx, websocket.MessageBinary, []byte("x"))
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			w.errored = true
			break
		}
		if typ != websocket.MessageText {
			continue
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m["type"] == "waiting" {
			w.waited = true
		}
		if m["type"] == "error" {
			w.errored = true
			break
		}
		if m["type"] == "resumed" {
			w.ms = int64(m["ms"].(float64))
			break
		}
	}
	_ = c.Write(ctx, websocket.MessageBinary, []byte("\x7f"))
	time.Sleep(200 * time.Millisecond)
	post(t, "/api/sessions/"+id+"/suspend", "")
	return w
}

func summarize(name string, ws []wake) phase {
	var ms []int64
	p := phase{Name: name, Wakes: len(ws)}
	for _, w := range ws {
		if w.waited {
			p.WaitedCount++
		}
		if w.errored {
			p.ErrorCount++
			continue
		}
		ms = append(ms, w.ms)
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i] < ms[j] })
	if len(ms) > 0 {
		p.P50Ms = ms[len(ms)/2]
		p.P95Ms = ms[(len(ms)*95+99)/100-1]
		p.MaxMs = ms[len(ms)-1]
	}
	return p
}

func listSessions(t *testing.T) []session {
	var s []session
	getJSON(t, "/api/sessions", &s)
	return s
}

func sessionsByState(t *testing.T) map[string]string {
	m := map[string]string{}
	for _, s := range listSessions(t) {
		m[s.ID] = s.State
	}
	return m
}

func getJSON(t *testing.T, path string, v any) {
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func post(t *testing.T, path, body string) {
	resp, err := http.Post(base+path, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}
