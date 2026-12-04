// Command ptyd runs inside each Agent Substrate actor: it starts the coding-agent harness in tmux and serves
// /tty (WebSocket terminal), /screen, /keys and /status (idle signals) on PORT (default 80).
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/ptyd"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func main() {
	tm := &ptyd.ExecTmux{Socket: "sf", Session: "main", Workdir: env("WORKDIR", "/workspace/todo-api"),
		Harness: env("HARNESS_CMD", "bash"), Cols: 120, Rows: 36}
	idle := ptyd.NewIdleTracker(tm, time.Now)
	go idle.Run(context.Background(), time.Second, tm.HasSession)
	s := &ptyd.Server{Tmux: tm, Idle: idle, Harness: tm.Harness, Now: time.Now, EnterDelay: 150 * time.Millisecond,
		Cols: 120, Rows: 36, BootID: func() string {
			b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
			return strings.TrimSpace(string(b))
		}}
	addr := ":" + env("PORT", "80")
	log.Printf("ptyd on %s harness=%q workdir=%s", addr, tm.Harness, tm.Workdir)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
