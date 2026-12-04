package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GoogleCloudPlatform/gcp-getting-started-lab-jp/internal/ptyd"
)

func getFloor(t *testing.T, f *Factory) FloorView {
	t.Helper()
	rr := do(t, f.Handler(), "GET", "/api/floor", "")
	if rr.Code != 200 {
		t.Fatalf("GET /api/floor: %d %s", rr.Code, rr.Body)
	}
	var v FloorView
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Review Focus 1: watching the floor must never send a request to a suspended actor (it would resume it). Running
// sessions show their live screen; suspended ones show the screen the factory cached when it suspended them.
func TestFloorNeverPollsSuspended(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	old := time.Now().Add(-time.Hour)
	addActor(sub, "s-cc-runrun", "running", old)
	addActor(sub, "s-cc-sleepy", "suspended", old)
	sub.suspendedBefore("s-cc-sleepy")
	f.setCachedScreen("s-cc-sleepy", "❯ last screen")
	fa.mu.Lock()
	fa.screen["s-cc-runrun"] = "● pytest -q"
	fa.mu.Unlock()
	v := getFloor(t, f)
	if v.Running != 1 || v.Suspended != 1 || len(v.Tiles) != 2 {
		t.Fatalf("floor=%+v", v)
	}
	if v.Tiles[0].ID != "s-cc-runrun" || v.Tiles[0].State != "running" || v.Tiles[0].Screen != "● pytest -q" {
		t.Fatalf("running tile=%+v", v.Tiles[0])
	}
	if v.Tiles[1].ID != "s-cc-sleepy" || v.Tiles[1].State != "suspended" || v.Tiles[1].Screen != "❯ last screen" {
		t.Fatalf("suspended tile=%+v", v.Tiles[1])
	}
	fa.mu.Lock()
	defer fa.mu.Unlock()
	if slices.Contains(fa.screenCalls, "s-cc-sleepy") || len(fa.statusCalls) != 0 {
		t.Fatalf("the floor read a suspended actor: screen %v, status %v", fa.screenCalls, fa.statusCalls)
	}
}

// Review Focus 2: a session being watched on the floor is still suspended when it goes idle.
func TestFloorDoesNotKeepSessionsAwake(t *testing.T) {
	f, sub, fa := newTestFactory(t)
	addActor(sub, "s-cc-idleid", "running", time.Now().Add(-time.Hour))
	fa.mu.Lock()
	fa.status["s-cc-idleid"] = ptyd.Status{ScreenStableSec: 60, InputIdleSec: 60}
	fa.mu.Unlock()
	getFloor(t, f)
	if f.recentlyActive("s-cc-idleid", time.Minute) {
		t.Fatal("watching the floor counted as activity")
	}
	f.Tick(context.Background())
	if !strings.Contains(sub.calls(), "suspend:s-cc-idleid") {
		t.Fatalf("idle session not suspended while watched: %s", sub.calls())
	}
}

// Breaks if running sessions don't come first or the grid grows without bound: running sessions, then the most
// recently suspended ones, at most twelve tiles.
func TestFloorTilesOrdering(t *testing.T) {
	f, sub, _ := newTestFactory(t)
	old := time.Now().Add(-time.Hour)
	for i := 0; i < 3; i++ {
		addActor(sub, fmt.Sprintf("s-cc-run%c%c%c", 'a'+i, 'a'+i, 'a'+i), "running", old)
	}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("s-cc-zz%c%c%c%c", 'a'+i, 'a'+i, 'a'+i, 'a'+i)
		addActor(sub, id, "suspended", old)
		sub.suspendedBefore(id)
		f.setCachedScreen(id, id)
		f.markSuspended(id, time.Now().Add(time.Duration(i)*time.Second)) // later index = more recent
	}
	v := getFloor(t, f)
	if len(v.Tiles) != 12 || v.Running != 3 || v.Suspended != 12 {
		t.Fatalf("tiles %d, running %d, suspended %d; want 12, 3, 12", len(v.Tiles), v.Running, v.Suspended)
	}
	for i := 0; i < 3; i++ {
		if v.Tiles[i].State != "running" {
			t.Fatalf("tile %d is %s, want running first", i, v.Tiles[i].State)
		}
	}
	if v.Tiles[3].ID != "s-cc-zzllll" || v.Tiles[11].ID != "s-cc-zzdddd" {
		t.Fatalf("suspended tiles not most-recent-first: first %s, last %s", v.Tiles[3].ID, v.Tiles[11].ID)
	}
}
