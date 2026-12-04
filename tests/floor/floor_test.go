//go:build floor

// Floor run: presses 「まとめて依頼」 and measures ten agents working at once until every one of them has been
// auto-suspended. Run with tests/floor/floor.sh (port-forwards the factory to FACTORY_URL).
package floor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"testing"
	"time"
)

var (
	base    = envOr("FACTORY_URL", "http://localhost:18080")
	outFile = envOr("RESULTS_FILE", "floor-results.json")
	// pytest's own summary, or the agent's Japanese answer (the terminal may wrap between the number and 「件」).
	passed = regexp.MustCompile(`\b\d+ passed\b|\d+\s*件\s*(すべて|全て)\s*(通|成功|合格|パス)`)
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func getJSON(t *testing.T, path string, v any) {
	t.Helper()
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

type taskRun struct {
	Running  bool `json:"running"`
	Sessions []struct{ ID, Title, State string }
}

type floorView struct {
	Running, Suspended, Workers int
	Tiles                       []struct{ ID, Harness, State, Screen string }
}

type result struct {
	Date        string       `json:"date"`
	WallSeconds int          `json:"wallSeconds"`
	MaxRunning  int          `json:"maxRunning"`
	Sessions    int          `json:"sessions"`
	Typed       int          `json:"typed"`
	Passed      int          `json:"passed"`
	Calls       int          `json:"modelCalls"`
	PerSession  []perSession `json:"perSession"`
}

type perSession struct {
	ID, Title, Harness string
	Passed             bool
	Calls              int
}

func TestFloorRun(t *testing.T) {
	start := time.Now()
	resp, err := http.Post(base+"/api/floor/tasks", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start tasks: %v %v", err, resp)
	}
	resp.Body.Close()

	r := result{Date: time.Now().Format(time.RFC3339)}
	ids := map[string]string{} // id → title
	deadline := start.Add(25 * time.Minute)
	for time.Now().Before(deadline) {
		var run taskRun
		getJSON(t, "/api/floor/tasks", &run)
		var fl floorView
		getJSON(t, "/api/floor", &fl)
		r.MaxRunning = max(r.MaxRunning, fl.Running)
		r.Typed = 0
		for _, s := range run.Sessions {
			if s.ID != "" {
				ids[s.ID] = s.Title
			}
			if s.State == "typed" {
				r.Typed++
			}
		}
		// Done when the run has finished typing and every task session has been suspended again.
		var sessions []struct{ ID, State string }
		getJSON(t, "/api/sessions", &sessions)
		asleep := 0
		for _, s := range sessions {
			if _, ok := ids[s.ID]; ok && s.State == "suspended" {
				asleep++
			}
		}
		if !run.Running && len(ids) == len(run.Sessions) && asleep == len(ids) && len(ids) > 0 {
			break
		}
		time.Sleep(5 * time.Second)
	}
	r.WallSeconds = int(time.Since(start).Seconds())
	r.Sessions = len(ids)
	if r.Sessions == 0 {
		t.Fatal("no task sessions started")
	}

	var fl floorView
	getJSON(t, "/api/floor", &fl)
	var calls struct {
		Calls []struct {
			Actor  string
			Status int
		}
	}
	getJSON(t, "/api/calls?since=0", &calls)
	perCall := map[string]int{}
	for _, c := range calls.Calls {
		if _, ok := ids[c.Actor]; ok {
			perCall[c.Actor]++
			r.Calls++
		}
	}
	for _, tile := range fl.Tiles {
		title, ok := ids[tile.ID]
		if !ok {
			continue
		}
		p := passed.MatchString(tile.Screen)
		if p {
			r.Passed++
		}
		r.PerSession = append(r.PerSession, perSession{ID: tile.ID, Title: title, Harness: tile.Harness, Passed: p, Calls: perCall[tile.ID]})
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	_ = os.WriteFile(outFile, b, 0o644)
	t.Logf("floor run:\n%s", b)
	if r.MaxRunning < 2 {
		t.Fatalf("agents never worked at the same time (max running %d)", r.MaxRunning)
	}
	fmt.Printf("floor: %d sessions, %d passed, %d s, max %d running at once\n", r.Sessions, r.Passed, r.WallSeconds, r.MaxRunning)
}
