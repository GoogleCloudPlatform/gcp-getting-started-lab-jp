package substrate

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	pb "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestStateMapping(t *testing.T) {
	for in, want := range map[pb.ActorState]string{
		pb.ActorState_ACTOR_STATE_RUNNING:     "running",
		pb.ActorState_ACTOR_STATE_SUSPENDED:   "suspended",
		pb.ActorState_ACTOR_STATE_RESUMING:    "resuming",
		pb.ActorState_ACTOR_STATE_SUSPENDING:  "suspending",
		pb.ActorState_ACTOR_STATE_CRASHED:     "crashed",
		pb.ActorState_ACTOR_STATE_DELETING:    "deleting",
		pb.ActorState_ACTOR_STATE_REVERTING:   "reverting",
		pb.ActorState_ACTOR_STATE_UNSPECIFIED: "unknown",
	} {
		if got := stateName(in); got != want {
			t.Errorf("stateName(%v)=%q, want %q", in, got, want)
		}
	}
}

// Breaks if the policy stops injecting the actor JWT into either harness's header, widens the ports,
// or adds a Bearer prefix to the API-key header.
func TestEgressPolicyProto(t *testing.T) {
	p := EgressPolicy{GatewayHost: "model-gateway.sf-system.svc.cluster.local", Audience: "sf-model-gateway"}.Proto()
	if len(p.Rules) != 1 || p.Rules[0].Http == nil {
		t.Fatalf("rules=%v", p.Rules)
	}
	h := p.Rules[0].Http
	if len(h.Hostnames) != 1 || h.Hostnames[0] != "model-gateway.sf-system.svc.cluster.local" || h.Ports != nil {
		t.Fatalf("http rule=%v", h)
	}
	rh := h.Effects.GetReplaceHeaders()
	if len(rh) != 2 {
		t.Fatalf("replace headers=%v", rh)
	}
	want := []struct{ header, prefix string }{{"Authorization", "Bearer "}, {"X-Goog-Api-Key", ""}}
	for i, w := range want {
		j := rh[i].GetActorJwt()
		if rh[i].Header != w.header || rh[i].Prefix != w.prefix || rh[i].CredentialUri != "" || j == nil ||
			len(j.Audiences) != 1 || j.Audiences[0] != "sf-model-gateway" || j.ExpirationSeconds != 900 {
			t.Errorf("header %d = %v", i, rh[i])
		}
	}
}

type fakeControl struct {
	pb.UnimplementedControlServer
	mu        sync.Mutex
	created   *pb.CreateActorRequest
	suspended *pb.SuspendActorRequest
	egress    *pb.CreateActorEgressPolicyRequest
	pages     map[string]*pb.ListActorsResponse
	workers   []*pb.Worker
	assign    map[string][]*pb.ActorAssignment
}

func (f *fakeControl) CreateActor(_ context.Context, r *pb.CreateActorRequest) (*pb.Actor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = r
	return r.Actor, nil
}

func (f *fakeControl) SuspendActor(_ context.Context, r *pb.SuspendActorRequest) (*pb.SuspendActorResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.suspended = r
	return &pb.SuspendActorResponse{}, nil
}

// CreateActorEgressPolicy validates like ate-api-server: metadata is required, its atespace must match the
// actor's, and the singleton name must be empty or "default".
func (f *fakeControl) CreateActorEgressPolicy(_ context.Context, r *pb.CreateActorEgressPolicyRequest) (*pb.EgressPolicy, error) {
	m := r.GetEgressPolicy().GetMetadata()
	if m == nil {
		return nil, status.Error(codes.InvalidArgument, "egress_policy.metadata: Required value")
	}
	if m.GetAtespace() != r.GetActor().GetAtespace() || (m.GetName() != "" && m.GetName() != "default") {
		return nil, status.Error(codes.InvalidArgument, "egress_policy.metadata: invalid")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.egress = r
	return r.GetEgressPolicy(), nil
}

func (f *fakeControl) ListActors(_ context.Context, r *pb.ListActorsRequest) (*pb.ListActorsResponse, error) {
	return f.pages[r.GetOptions().GetPageToken()], nil
}

func (f *fakeControl) ListWorkers(context.Context, *pb.ListWorkersRequest) (*pb.ListWorkersResponse, error) {
	return &pb.ListWorkersResponse{Workers: f.workers}, nil
}

func (f *fakeControl) ListWorkerActorAssignments(_ context.Context, r *pb.ListWorkerActorAssignmentsRequest) (*pb.ListWorkerActorAssignmentsResponse, error) {
	return &pb.ListWorkerActorAssignmentsResponse{ActorAssignments: f.assign[r.GetWorker().GetName()]}, nil
}

func newFakeClient(t *testing.T, f *fakeControl) Client {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	s := grpc.NewServer()
	pb.RegisterControlServer(s, f)
	go s.Serve(lis)
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return NewClientFromConn(conn)
}

func TestCreateActorSendsTemplateRef(t *testing.T) {
	f := &fakeControl{}
	c := newFakeClient(t, f)
	if err := c.CreateActor(context.Background(), "sf-factory", "s-cc-abc123", "claude-code-1234abcd"); err != nil {
		t.Fatal(err)
	}
	a := f.created.GetActor()
	if a.GetMetadata().GetAtespace() != "sf-factory" || a.GetMetadata().GetName() != "s-cc-abc123" ||
		a.GetActorTemplate().GetAtespace() != "sf-factory" || a.GetActorTemplate().GetName() != "claude-code-1234abcd" {
		t.Fatalf("CreateActor request=%v", f.created)
	}
}

// Breaks if the egress policy is sent without the singleton metadata the real API requires (found by the live e2e).
func TestCreateEgressPolicySetsMetadata(t *testing.T) {
	f := &fakeControl{}
	c := newFakeClient(t, f)
	err := c.CreateEgressPolicy(context.Background(), "sf-factory", "s-cc-abc123",
		EgressPolicy{GatewayHost: "model-gateway.sf-system.svc.cluster.local", Audience: "sf-model-gateway"})
	if err != nil {
		t.Fatal(err)
	}
	m := f.egress.GetEgressPolicy().GetMetadata()
	if m.GetAtespace() != "sf-factory" || m.GetName() != "default" || f.egress.GetActor().GetName() != "s-cc-abc123" ||
		len(f.egress.GetEgressPolicy().GetRules()) != 1 {
		t.Fatalf("request=%v", f.egress)
	}
}

func TestSuspendIsAsynchronous(t *testing.T) {
	f := &fakeControl{}
	c := newFakeClient(t, f)
	if err := c.SuspendActor(context.Background(), "sf-factory", "s-cc-abc123"); err != nil {
		t.Fatal(err)
	}
	if f.suspended.GetActor().GetName() != "s-cc-abc123" || f.suspended.GetOptions().GetMode() != pb.DurabilityMode_DURABILITY_MODE_ASYNCHRONOUS {
		t.Fatalf("SuspendActor request=%v", f.suspended)
	}
}

// Breaks if a second page is dropped or a field is mapped from the wrong place.
func TestListActorsPaginatesAndMaps(t *testing.T) {
	created := time.Date(2026, 12, 4, 1, 2, 3, 0, time.UTC)
	f := &fakeControl{pages: map[string]*pb.ListActorsResponse{
		"": {NextPageToken: "p2", Actors: []*pb.Actor{{
			Metadata:      &pb.ResourceMetadata{Atespace: "sf-factory", Name: "s-cc-aaaaaa", CreateTime: timestamppb.New(created)},
			ActorTemplate: &pb.ObjectRef{Atespace: "sf-factory", Name: "claude-code-1234abcd"},
			Status: &pb.ActorStatus{State: pb.ActorState_ACTOR_STATE_RUNNING,
				WorkerAssignment: &pb.WorkerAssignment{WorkerPod: "sf-harness-abc-1"}}}}},
		"p2": {Actors: []*pb.Actor{{
			Metadata:      &pb.ResourceMetadata{Atespace: "sf-factory", Name: "s-ag-bbbbbb"},
			ActorTemplate: &pb.ObjectRef{Atespace: "sf-factory", Name: "antigravity-1234abcd"},
			Status:        &pb.ActorStatus{State: pb.ActorState_ACTOR_STATE_SUSPENDED, LastAssignedGeneration: 2}}}},
	}}
	got, err := newFakeClient(t, f).ListActors(context.Background(), "sf-factory")
	if err != nil {
		t.Fatal(err)
	}
	want := []Actor{
		{Name: "s-cc-aaaaaa", Template: "claude-code-1234abcd", State: "running", WorkerPod: "sf-harness-abc-1", Created: created},
		{Name: "s-ag-bbbbbb", Template: "antigravity-1234abcd", State: "suspended"},
	}
	if len(got) != 2 || got[0] != want[0] || got[1].Name != want[1].Name || got[1].State != want[1].State || got[1].WorkerPod != "" {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// The snapshot generation tells a session that has been suspended before (resume) from a new one (start).
	if got[0].Generation != 0 || got[1].Generation != 2 {
		t.Fatalf("generations %d, %d, want 0, 2", got[0].Generation, got[1].Generation)
	}
}

func TestListWorkersJoinsAssignments(t *testing.T) {
	f := &fakeControl{
		workers: []*pb.Worker{
			{Metadata: &pb.ResourceMetadata{Name: "w1"}, WorkerPod: "sf-harness-abc-1", Status: &pb.WorkerStatus{State: pb.WorkerState_WORKER_STATE_ACTIVE}},
			{Metadata: &pb.ResourceMetadata{Name: "w2"}, WorkerPod: "sf-harness-abc-2", Status: &pb.WorkerStatus{State: pb.WorkerState_WORKER_STATE_ACTIVE}},
		},
		assign: map[string][]*pb.ActorAssignment{"w1": {{Actor: &pb.ObjectRef{Atespace: "sf-factory", Name: "s-cc-aaaaaa"}}}},
	}
	got, err := newFakeClient(t, f).ListWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Worker{{Pod: "sf-harness-abc-1", State: "active", Actor: "s-cc-aaaaaa"}, {Pod: "sf-harness-abc-2", State: "active"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
