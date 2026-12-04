package factory

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// FloorTask is one prepared job for 「まとめて依頼」.
type FloorTask struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

//go:embed floor-tasks.json
var floorTasksJSON []byte

// promptSuffix is appended to every task: the sample repo's rules ask for tests and a passing pytest run.
const promptSuffix = "テストも test_todo.py に追加し、python3 -m pytest -q を実行して、最後に結果を 1 行で教えてください。"

var ErrTasksRunning = errors.New("a task run is already in progress")

// TaskSession is one session of a run: waiting for its harness, task typed, or failed.
type TaskSession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"` // waiting | typed | failed
}

// TaskRun is the state of the latest 「まとめて依頼」 run.
type TaskRun struct {
	Running  bool          `json:"running"`
	Sessions []TaskSession `json:"sessions"`
}

type taskRunner struct {
	mu  sync.Mutex
	run TaskRun
}

func loadFloorTasks() []FloorTask {
	var tasks []FloorTask
	if err := json.Unmarshal(floorTasksJSON, &tasks); err != nil {
		panic(fmt.Sprintf("floor-tasks.json: %v", err)) // embedded at build time; a test loads it
	}
	return tasks
}

// Tasks returns a copy of the latest run's state.
func (f *Factory) Tasks() TaskRun {
	f.tasks.mu.Lock()
	defer f.tasks.mu.Unlock()
	r := f.tasks.run
	r.Sessions = append([]TaskSession(nil), r.Sessions...)
	return r
}

func (f *Factory) setTaskState(i int, id, state string) {
	f.tasks.mu.Lock()
	defer f.tasks.mu.Unlock()
	if id != "" {
		f.tasks.run.Sessions[i].ID = id
	}
	f.tasks.run.Sessions[i].State = state
}

// RunTasks starts ten new Claude Code sessions in the background and types one prepared task into each once its
// harness has settled. Claude Code works unattended in its default auto mode (the managed deny rules still apply);
// the factory never approves tool calls. Antigravity CLI is left out: its auto mode, the only way to run it
// unattended, ran a command its deny rules forbid in our check.
func (f *Factory) RunTasks(ctx context.Context) (int, error) {
	tasks := loadFloorTasks()
	f.tasks.mu.Lock()
	if f.tasks.run.Running {
		f.tasks.mu.Unlock()
		return 0, ErrTasksRunning
	}
	f.tasks.run = TaskRun{Running: true, Sessions: make([]TaskSession, len(tasks))}
	for i, t := range tasks {
		f.tasks.run.Sessions[i] = TaskSession{Title: t.Title, State: "waiting"}
	}
	f.tasks.mu.Unlock()

	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, f.parallel())
		for i, t := range tasks {
			h := ClaudeCode
			wg.Add(1)
			go func(i int, t FloorTask, h Harness) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				f.runTask(ctx, i, t, h)
			}(i, t, h)
		}
		wg.Wait()
		f.tasks.mu.Lock()
		f.tasks.run.Running = false
		f.tasks.mu.Unlock()
	}()
	return len(tasks), nil
}

func (f *Factory) runTask(ctx context.Context, i int, t FloorTask, h Harness) {
	// Every call is bounded, so a run always ends and a later press is not refused forever.
	cctx, cancel := context.WithTimeout(ctx, f.CallTimeout+30*time.Second)
	id, err := f.CreateSession(cctx, h)
	cancel()
	if err != nil {
		f.setTaskState(i, "", "failed")
		return
	}
	f.setTaskState(i, id, "waiting")
	if !f.waitStable(ctx, id, f.TaskReadyTimeout) {
		f.setTaskState(i, id, "failed")
		return
	}
	body, _ := json.Marshal(map[string]any{"text": t.Prompt + promptSuffix, "enter": true})
	pctx, cancel := context.WithTimeout(ctx, f.CallTimeout)
	defer cancel()
	resp, err := f.Actors.Post(pctx, f.Cfg.Atespace, id, "/keys", bytes.NewReader(body))
	if err != nil {
		f.setTaskState(i, id, "failed")
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		f.setTaskState(i, id, "failed")
		return
	}
	f.Touch(id)
	f.setTaskState(i, id, "typed")
}

// parallel is how many sessions may start at once: one per worker.
func (f *Factory) parallel() int {
	if f.Cfg.Workers > 0 {
		return f.Cfg.Workers
	}
	return 4
}

// waitStableDefault keeps the old bulk behaviour (20 s) for callers that don't need a result.
const waitStableDefault = 20 * time.Second
