package factory

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/substrate"
)

// FloorTile is one session on the 「フロア」: its live screen while it runs, the screen the factory cached when
// it suspended the session afterwards.
type FloorTile struct {
	ID      string `json:"id"`
	Harness string `json:"harness"`
	State   string `json:"state"`
	Screen  string `json:"screen"`
}

// FloorView is what GET /api/floor returns.
type FloorView struct {
	Running   int         `json:"running"`
	Suspended int         `json:"suspended"`
	Workers   int         `json:"workers"`
	Tiles     []FloorTile `json:"tiles"`
}

const maxFloorTiles = 12

func (f *Factory) markSuspended(id string, at time.Time) {
	f.mu.Lock()
	f.suspendedAt[id] = at
	f.mu.Unlock()
}

func (f *Factory) suspendedTime(id string) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.suspendedAt[id]
}

// Floor lists the sessions for the 「フロア」 view. It reads screens only from running actors (a request to a
// suspended actor would resume it) and never counts as activity, so watched sessions are still suspended.
func (f *Factory) Floor(ctx context.Context) (FloorView, error) {
	actors, err := f.Sub.ListActors(ctx, f.Cfg.Atespace)
	if err != nil {
		return FloorView{}, err
	}
	var live, asleep []substrate.Actor
	for _, a := range actors {
		if _, ok := HarnessOf(a.Name); !ok {
			continue
		}
		switch {
		case running(a):
			live = append(live, a)
		case a.State == "suspended":
			asleep = append(asleep, a)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Name < live[j].Name })
	sort.SliceStable(asleep, func(i, j int) bool {
		ti, tj := f.suspendedTime(asleep[i].Name), f.suspendedTime(asleep[j].Name)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return asleep[i].Name < asleep[j].Name
	})
	v := FloorView{Running: len(live), Suspended: len(asleep), Workers: f.workerCount(ctx)}

	tiles := make([]FloorTile, 0, maxFloorTiles)
	shown := live[:min(len(live), maxFloorTiles)]
	screens := make([]string, len(shown))
	var wg sync.WaitGroup
	for i, a := range shown {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, f.CallTimeout)
			defer cancel()
			if s, err := f.fetchScreen(cctx, id); err == nil {
				screens[i] = s
			}
		}(i, a.Name)
	}
	wg.Wait()
	for i, a := range shown {
		h, _ := HarnessOf(a.Name)
		tiles = append(tiles, FloorTile{ID: a.Name, Harness: string(h), State: "running", Screen: screens[i]})
	}
	for _, a := range asleep {
		if len(tiles) == maxFloorTiles {
			break
		}
		h, _ := HarnessOf(a.Name)
		tiles = append(tiles, FloorTile{ID: a.Name, Harness: string(h), State: "suspended", Screen: f.CachedScreen(a.Name)})
	}
	v.Tiles = tiles
	return v, nil
}

func (f *Factory) workerCount(ctx context.Context) int {
	if ws, err := f.Sub.ListWorkers(ctx); err == nil && len(ws) > 0 {
		return len(ws)
	}
	return f.parallel()
}

func (f *Factory) apiFloor(w http.ResponseWriter, r *http.Request) {
	v, err := f.Floor(r.Context())
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}
