package factory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// Handler serves the console API and the embedded web UI.
func (f *Factory) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", f.apiConfig)
	mux.HandleFunc("POST /api/sessions", f.apiCreate)
	mux.HandleFunc("GET /api/sessions", f.apiList)
	mux.HandleFunc("POST /api/sessions/{id}/suspend", f.withSession(f.apiSuspend))
	mux.HandleFunc("DELETE /api/sessions/{id}", f.withSession(f.apiDelete))
	mux.HandleFunc("GET /api/sessions/{id}/screen", f.withSession(f.apiScreen))
	mux.HandleFunc("GET /api/sessions/{id}/tty", f.withSession(f.ServeTTY))
	mux.HandleFunc("GET /api/workers", f.apiWorkers)
	mux.HandleFunc("GET /api/calls", f.apiCalls)
	mux.HandleFunc("PUT /api/settings", f.apiSettings)
	mux.HandleFunc("POST /api/bulk", f.apiBulk)
	mux.HandleFunc("GET /api/floor", f.apiFloor)
	mux.HandleFunc("POST /api/floor/tasks", f.apiRunTasks)
	mux.HandleFunc("GET /api/floor/tasks", f.apiTasks)
	mux.HandleFunc("GET /api/events", f.Events.ServeSSE)
	mux.Handle("GET /", staticHandler())
	return guard(mux)
}

// isLocal reports whether a Host header (or an Origin's host) names this machine. The console is reached only
// through kubectl port-forward, so it answers nothing else.
func isLocal(hostport string) bool {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	switch strings.TrimSuffix(strings.TrimPrefix(h, "["), "]") {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// guard answers only requests addressed to localhost, so a web page cannot reach the console through DNS
// rebinding, and refuses writes sent by another site's page. /healthz stays open for the kubelet's probe.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !isLocal(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || !isLocal(u.Host) {
					http.Error(w, "forbidden origin", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// withSession rejects anything that is not a well-formed session id, so a crafted path can never target
// another actor through the router.
func (f *Factory) withSession(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := HarnessOf(id); !ok {
			apiError(w, http.StatusNotFound, "unknown session")
			return
		}
		h(w, r, id)
	}
}

type harnessInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Model string `json:"model"`
}

func (f *Factory) harnesses() []harnessInfo {
	var out []harnessInfo
	if f.Cfg.TemplateClaude != "" {
		out = append(out, harnessInfo{ID: string(ClaudeCode), Label: "Claude Code", Model: f.Cfg.ClaudeModelLabel})
	}
	if f.Cfg.TemplateAntigravity != "" {
		out = append(out, harnessInfo{ID: string(Antigravity), Label: "Antigravity CLI", Model: f.Cfg.GeminiModelLabel})
	}
	return out
}

func (f *Factory) enabled(h Harness) bool { return f.Cfg.template(h) != "" }

func (f *Factory) apiConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"harnesses": f.harnesses(), "idleSeconds": f.IdleSeconds()})
}

func (f *Factory) apiCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Harness string `json:"harness"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !f.enabled(Harness(req.Harness)) {
		apiError(w, http.StatusBadRequest, "unknown or unavailable harness")
		return
	}
	id, err := f.CreateSession(r.Context(), Harness(req.Harness))
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

type sessionView struct {
	ID           string    `json:"id"`
	Harness      string    `json:"harness"`
	State        string    `json:"state"`
	Worker       string    `json:"worker"`
	LastResumeMs *int64    `json:"lastResumeMs"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (f *Factory) sessions(ctx context.Context) ([]sessionView, error) {
	actors, err := f.Sub.ListActors(ctx, f.Cfg.Atespace)
	if err != nil {
		return nil, err
	}
	out := []sessionView{}
	for _, a := range actors {
		h, ok := HarnessOf(a.Name)
		if !ok {
			continue
		}
		v := sessionView{ID: a.Name, Harness: string(h), State: a.State, Worker: a.WorkerPod, CreatedAt: a.Created}
		if ms := f.LastResumeMs(a.Name); ms >= 0 {
			v.LastResumeMs = &ms
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (f *Factory) apiList(w http.ResponseWriter, r *http.Request) {
	s, err := f.sessions(r.Context())
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (f *Factory) apiSuspend(w http.ResponseWriter, r *http.Request, id string) {
	if err := f.Suspend(r.Context(), id); err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *Factory) apiDelete(w http.ResponseWriter, r *http.Request, id string) {
	if err := f.Delete(r.Context(), id); err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *Factory) apiScreen(w http.ResponseWriter, r *http.Request, id string) {
	s, err := f.fetchScreen(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, s)
}

func (f *Factory) apiWorkers(w http.ResponseWriter, r *http.Request) {
	workers, err := f.Sub.ListWorkers(r.Context())
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	sessions, err := f.sessions(r.Context())
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	type workerView struct {
		Pod     string `json:"pod"`
		State   string `json:"state"`
		Session string `json:"session"`
	}
	wv := []workerView{}
	idle := 0
	for _, wk := range workers {
		wv = append(wv, workerView{Pod: wk.Pod, State: wk.State, Session: wk.Actor})
		if wk.Actor == "" {
			idle++
		}
	}
	running, suspended := 0, 0
	for _, s := range sessions {
		switch s.State {
		case "running", "resuming":
			running++
		case "suspended", "suspending":
			suspended++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workers": wv, "podPerAgent": len(sessions),
		"counts": map[string]int{"sessions": len(sessions), "running": running, "suspended": suspended, "idleWorkers": idle}})
}

func (f *Factory) apiCalls(w http.ResponseWriter, r *http.Request) {
	if f.Cfg.GatewayAdminURL == "" {
		writeJSON(w, http.StatusOK, map[string]any{"calls": []any{}, "next": 0})
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, f.Cfg.GatewayAdminURL+"/admin/calls?since="+r.URL.Query().Get("since"), nil)
	resp, err := f.HTTP.Do(req)
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (f *Factory) apiSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IdleSeconds int `json:"idleSeconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "bad json")
		return
	}
	if err := f.SetIdleSeconds(req.IdleSeconds); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const maxBulk = 100

func (f *Factory) apiBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Harness string `json:"harness"`
		Count   int    `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !f.enabled(Harness(req.Harness)) || req.Count < 1 || req.Count > maxBulk {
		apiError(w, http.StatusBadRequest, "harness must be available and count between 1 and 100")
		return
	}
	go f.bulk(context.Background(), Harness(req.Harness), req.Count)
	writeJSON(w, http.StatusAccepted, map[string]any{"started": req.Count})
}

// bulk creates n sessions, at most one per worker at a time; each starts its harness, waits until the screen
// stops changing (or 20 s), and is suspended, so the worker pool fills with dormant sessions.
func (f *Factory) bulk(ctx context.Context, h Harness, n int) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, f.parallel())
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			id, err := f.CreateSession(ctx, h)
			if err != nil {
				return
			}
			f.waitStable(ctx, id, waitStableDefault)
			_ = f.Suspend(ctx, id)
		}()
	}
	wg.Wait()
}

// waitStable polls a session's screen until it is unchanged three times in a row (the harness has settled) and
// reports whether that happened before max.
func (f *Factory) waitStable(ctx context.Context, id string, max time.Duration) bool {
	deadline := f.Now().Add(max)
	last, same := "\x00", 0
	for f.Now().Before(deadline) && same < 3 {
		// Bounded like the idle detector's calls: an actor that never answers must not hold up the caller.
		cctx, cancel := context.WithTimeout(ctx, f.CallTimeout)
		s, err := f.fetchScreen(cctx, id)
		cancel()
		if err == nil && s == last {
			same++
		} else if err == nil {
			last, same = s, 1
		} else if errors.Is(err, context.Canceled) {
			return false
		}
		time.Sleep(f.BulkPoll)
	}
	return same >= 3
}

func (f *Factory) apiRunTasks(w http.ResponseWriter, r *http.Request) {
	n, err := f.RunTasks(context.Background())
	if errors.Is(err, ErrTasksRunning) {
		apiError(w, http.StatusConflict, "まとめて依頼は実行中です")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": n})
}

func (f *Factory) apiTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, f.Tasks())
}
