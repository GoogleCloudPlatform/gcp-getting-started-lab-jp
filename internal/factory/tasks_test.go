package factory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// waitPosts waits until n sessions have received their task on /keys.
func waitPosts(t *testing.T, fa *fakeActors, n int) map[string][]string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p := fa.postsTo("/keys")
		if len(p) >= n {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d sessions got their task", len(p), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitTasksDone(t *testing.T, f *Factory) TaskRun {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r := f.Tasks(); !r.Running {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatal("task run never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func testTasksFactory(t *testing.T) (*Factory, *fakeSub, *fakeActors) {
	f, sub, fa := newTestFactory(t)
	f.Cfg.Workers = 10
	f.BulkPoll = time.Millisecond
	fa.mu.Lock()
	fa.screen = map[string]string{} // every harness shows a settled (empty) screen
	fa.mu.Unlock()
	return f, sub, fa
}

// Breaks if 「まとめて依頼」 does not start ten Claude Code sessions and type one prepared task into each, with Enter.
// Antigravity CLI stays out even when enabled: unattended work needs its auto mode, and in the sandbox that mode
// ran a command its deny rules forbid (curl), while Claude Code's auto mode keeps the managed deny rules.
func TestTasksCreateAndSubmit(t *testing.T) {
	f, _, fa := testTasksFactory(t)
	n, err := f.RunTasks(context.Background())
	if err != nil || n != 10 {
		t.Fatalf("RunTasks = %d, %v", n, err)
	}
	posts := waitPosts(t, fa, 10)
	cc, ag := 0, 0
	prompts := map[string]bool{}
	for actor, bodies := range posts {
		if len(bodies) != 1 {
			t.Fatalf("%s got %d posts, want 1", actor, len(bodies))
		}
		var k struct {
			Text  string `json:"text"`
			Enter bool   `json:"enter"`
		}
		if err := json.Unmarshal([]byte(bodies[0]), &k); err != nil || k.Text == "" || !k.Enter {
			t.Fatalf("%s got %q", actor, bodies[0])
		}
		prompts[k.Text] = true
		switch {
		case strings.HasPrefix(actor, "s-cc-"):
			cc++
		case strings.HasPrefix(actor, "s-ag-"):
			ag++
		}
	}
	if cc != 10 || ag != 0 || len(prompts) != 10 {
		t.Fatalf("Claude Code %d, Antigravity %d, distinct prompts %d; want 10, 0, 10", cc, ag, len(prompts))
	}
	if r := waitTasksDone(t, f); len(r.Sessions) != 10 {
		t.Fatalf("run=%+v", r)
	}
}

// Review Focus 3: a second press while a run is in progress must not start ten more sessions.
func TestTasksRefuseConcurrentRuns(t *testing.T) {
	f, sub, fa := testTasksFactory(t)
	fa.mu.Lock()
	fa.changing = 10 // nobody's prompt settles, so the first run stays in progress
	fa.mu.Unlock()
	f.TaskReadyTimeout = time.Second
	if _, err := f.RunTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RunTasks(context.Background()); !errors.Is(err, ErrTasksRunning) {
		t.Fatalf("second run err=%v, want ErrTasksRunning", err)
	}
	if rr := do(t, f.Handler(), "POST", "/api/floor/tasks", ""); rr.Code != 409 {
		t.Fatalf("POST during a run: %d, want 409", rr.Code)
	}
	waitTasksDone(t, f)
	if c := strings.Count(sub.calls(), "create:"); c != 10 {
		t.Fatalf("%d sessions created, want 10", c)
	}
}

// Review Focus 4: with Antigravity CLI disabled the run still has ten tasks, all on Claude Code.
func TestTasksFallBackToClaudeOnly(t *testing.T) {
	f, _, fa := testTasksFactory(t)
	f.Cfg.TemplateAntigravity = ""
	if _, err := f.RunTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	for actor := range waitPosts(t, fa, 10) {
		if !strings.HasPrefix(actor, "s-cc-") {
			t.Fatalf("%s started although Antigravity CLI is disabled", actor)
		}
	}
}

// Review Focus 5: a harness that never settles is reported as failed after the wait; the other nine still get
// their tasks.
func TestTasksTimeoutIsolated(t *testing.T) {
	f, _, fa := testTasksFactory(t)
	fa.mu.Lock()
	fa.changing = 1
	fa.mu.Unlock()
	f.TaskReadyTimeout = 300 * time.Millisecond
	if _, err := f.RunTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := waitTasksDone(t, f)
	failed, typed := 0, 0
	for _, s := range r.Sessions {
		switch s.State {
		case "failed":
			failed++
		case "typed":
			typed++
		}
	}
	if failed != 1 || typed != 9 || len(fa.postsTo("/keys")) != 9 {
		t.Fatalf("failed %d, typed %d, posts %d; want 1, 9, 9 (%+v)", failed, typed, len(fa.postsTo("/keys")), r.Sessions)
	}
}

// Review finding: an actor whose /screen never answers must not keep the run "in progress" forever (every later
// press would get 409 until the factory restarts). Each call is bounded; the task is reported failed after the wait.
func TestTasksHungActorIsReportedFailed(t *testing.T) {
	f, _, fa := testTasksFactory(t)
	fa.mu.Lock()
	fa.hangAll = true
	fa.mu.Unlock()
	f.CallTimeout = 50 * time.Millisecond
	f.TaskReadyTimeout = 300 * time.Millisecond
	if _, err := f.RunTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := waitTasksDone(t, f)
	for _, s := range r.Sessions {
		if s.State != "failed" {
			t.Fatalf("%+v, want every task failed", r.Sessions)
		}
	}
}
