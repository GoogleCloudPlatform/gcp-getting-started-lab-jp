package ptyd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

// Status is what the factory's idle detector reads from GET /status.
type Status struct {
	Started         bool   `json:"started"`
	ScreenStableSec int    `json:"screenStableSec"`
	InputIdleSec    int    `json:"inputIdleSec"`
	Harness         string `json:"harness"`
	Pid             int    `json:"pid"`
	BootID          string `json:"bootID"`
	Now             int64  `json:"now"`
}

type Server struct {
	Tmux       Tmux
	Idle       *IdleTracker
	Harness    string
	Now        func() time.Time
	BootID     func() string
	EnterDelay time.Duration // pause between text and Enter so TUIs see them as separate events
	Cols, Rows int           // initial PTY size of attach clients
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /screen", s.screen)
	mux.HandleFunc("POST /keys", s.keys)
	mux.HandleFunc("GET /tty", s.tty)
	return mux
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	st := Status{
		Started:         s.Tmux.HasSession(),
		ScreenStableSec: int(s.Idle.ScreenStable() / time.Second),
		InputIdleSec:    int(s.Idle.InputIdle() / time.Second),
		Harness:         s.Harness,
		Pid:             os.Getpid(),
		BootID:          s.BootID(),
		Now:             s.Now().Unix(),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

func (s *Server) screen(w http.ResponseWriter, _ *http.Request) {
	if err := s.Tmux.Ensure(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out, err := s.Tmux.Capture()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(out))
}

func (s *Server) keys(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text  string   `json:"text"`
		Enter bool     `json:"enter"`
		Keys  []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Tmux.Ensure(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.Idle.NoteInput()
	if req.Text != "" {
		_ = s.Tmux.SendLiteral(req.Text)
	}
	for _, k := range req.Keys {
		_ = s.Tmux.SendKey(k)
	}
	if req.Enter {
		time.Sleep(s.EnterDelay)
		_ = s.Tmux.SendKey("Enter")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) tty(w http.ResponseWriter, r *http.Request) {
	if err := s.Tmux.Ensure(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	cols, rows := s.Cols, s.Rows
	if cols == 0 || rows == 0 {
		cols, rows = 120, 36
	}
	cmd := s.Tmux.AttachCmd()
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		c.Close(websocket.StatusInternalError, err.Error())
		return
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = f.Close() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() { // PTY -> client
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := f.Read(buf)
			if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for { // client -> PTY; text frames that parse as a resize message are control, everything else is input
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText && len(data) > 0 && data[0] == '{' {
			var m struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &m) == nil && m.Type == "resize" {
				if m.Cols > 0 && m.Rows > 0 {
					_ = pty.Setsize(f, &pty.Winsize{Cols: uint16(m.Cols), Rows: uint16(m.Rows)})
				}
				continue
			}
		}
		s.Idle.NoteInput()
		if _, err := f.Write(data); err != nil {
			return
		}
	}
}
