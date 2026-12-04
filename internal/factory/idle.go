package factory

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/ptyd"
)

func (f *Factory) status(ctx context.Context, id string) (ptyd.Status, error) {
	var st ptyd.Status
	resp, err := f.Actors.Get(ctx, f.Cfg.Atespace, id, "/status")
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, err
	}
	return st, json.NewDecoder(resp.Body).Decode(&st)
}

// Tick suspends running sessions whose screen and input have both been unchanged for IdleSeconds. Suspended
// sessions are never polled (a request through the router would resume them). New sessions and sessions with
// recent browser activity are skipped: a session restored from the golden snapshot carries timestamps from
// when the template was built, and a just-resumed session has not yet seen the keystroke that woke it.
func (f *Factory) Tick(ctx context.Context) {
	actors, err := f.Sub.ListActors(ctx, f.Cfg.Atespace)
	if err != nil {
		return
	}
	thr := time.Duration(f.IdleSeconds()) * time.Second
	for _, a := range actors {
		if a.State != "running" {
			continue
		}
		if _, ok := HarnessOf(a.Name); !ok {
			continue
		}
		if !a.Created.IsZero() && f.Now().Sub(a.Created) < thr {
			continue
		}
		if f.recentlyActive(a.Name, thr) {
			continue
		}
		// Bounded calls: one session that never answers must not hold up the others.
		cctx, cancel := context.WithTimeout(ctx, f.CallTimeout)
		st, err := f.status(cctx, a.Name)
		cancel()
		if err != nil {
			continue
		}
		if time.Duration(st.ScreenStableSec)*time.Second >= thr && time.Duration(st.InputIdleSec)*time.Second >= thr {
			sctx, cancel := context.WithTimeout(ctx, f.CallTimeout+30*time.Second)
			_ = f.Suspend(sctx, a.Name)
			cancel()
		}
	}
}

// Run calls Tick every interval until ctx ends.
func (f *Factory) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f.Tick(ctx)
		}
	}
}
