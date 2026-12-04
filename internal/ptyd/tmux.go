package ptyd

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
)

// Tmux is the harness session the server drives. The real one shells out to tmux.
type Tmux interface {
	Ensure() error
	HasSession() bool
	SendLiteral(text string) error
	SendKey(key string) error
	Capture() (string, error)
	AttachCmd() *exec.Cmd
}

// ExecTmux runs the harness in a detached tmux session; every attach client gets a full redraw.
type ExecTmux struct {
	Socket, Session, Workdir, Harness string
	Cols, Rows                        int
	mu                                sync.Mutex
}

func (t *ExecTmux) cmd(args ...string) *exec.Cmd {
	c := exec.Command("tmux", append([]string{"-L", t.Socket}, args...)...)
	c.Dir = t.Workdir
	c.Env = append(os.Environ(), "TERM=xterm-256color", "LANG=C.UTF-8")
	return c
}

func (t *ExecTmux) HasSession() bool { return t.cmd("has-session", "-t", t.Session).Run() == nil }

func (t *ExecTmux) Ensure() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.HasSession() {
		return nil
	}
	if out, err := t.cmd("new-session", "-d", "-s", t.Session, "-x", strconv.Itoa(t.Cols), "-y", strconv.Itoa(t.Rows),
		"-c", t.Workdir, t.Harness).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux new-session: %v: %s", err, out)
	}
	_ = t.cmd("set-option", "-g", "status", "off").Run()
	_ = t.cmd("set-option", "-g", "window-size", "latest").Run()
	return nil
}

func (t *ExecTmux) SendLiteral(text string) error {
	return t.cmd("send-keys", "-t", t.Session, "-l", text).Run()
}

func (t *ExecTmux) SendKey(key string) error { return t.cmd("send-keys", "-t", t.Session, key).Run() }

func (t *ExecTmux) Capture() (string, error) {
	out, err := t.cmd("capture-pane", "-p", "-t", t.Session).Output()
	return string(out), err
}

func (t *ExecTmux) AttachCmd() *exec.Cmd { return t.cmd("attach", "-t", t.Session) }
