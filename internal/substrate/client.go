// Package substrate wraps the Agent Substrate control-plane API (ate-api-server) and the actor-aware
// ingress router (atenet-router) for the factory service.
package substrate

import (
	"context"
	"crypto/tls"
	"os"
	"strings"
	"time"

	pb "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// Actor is one session as the factory sees it.
type Actor struct {
	Name, Template, State, WorkerPod string
	Created                          time.Time
	Generation                       int32 // last snapshot generation: 1 for a new actor (golden snapshot), +1 per suspend
}

// Worker is one warm sandbox pod and the actor it currently runs (empty when idle).
type Worker struct{ Pod, State, Actor string }

// EgressPolicy lets an actor reach only the model gateway, with an actor JWT replacing the placeholder
// credential both harnesses send (Claude Code: Authorization; Antigravity: X-Goog-Api-Key).
type EgressPolicy struct{ GatewayHost, Audience string }

func (p EgressPolicy) Proto() *pb.EgressPolicy {
	jwt := func() *pb.ActorJwtSource {
		return &pb.ActorJwtSource{Audiences: []string{p.Audience}, ExpirationSeconds: 900}
	}
	return &pb.EgressPolicy{Rules: []*pb.EgressRule{{Http: &pb.HttpRule{
		Hostnames: []string{p.GatewayHost}, // ports default to 80 only
		Effects: &pb.HttpRuleEffects{ReplaceHeaders: []*pb.CredentialHeader{
			{Header: "Authorization", Prefix: "Bearer ", ActorJwt: jwt()},
			{Header: "X-Goog-Api-Key", ActorJwt: jwt()},
		}},
	}}}}
}

type Client interface {
	CreateActor(ctx context.Context, atespace, name, template string) error
	DeleteActor(ctx context.Context, atespace, name string) error
	SuspendActor(ctx context.Context, atespace, name string) error
	ListActors(ctx context.Context, atespace string) ([]Actor, error)
	CreateEgressPolicy(ctx context.Context, atespace, actor string, p EgressPolicy) error
	ListWorkers(ctx context.Context) ([]Worker, error)
}

type grpcClient struct{ c pb.ControlClient }

func NewClientFromConn(conn grpc.ClientConnInterface) Client {
	return &grpcClient{c: pb.NewControlClient(conn)}
}

// NewGRPCClient dials ate-api-server with TLS 1.3 (verified against caFile as serverName) and a bearer token
// re-read from tokenFile on every call (projected ServiceAccount tokens rotate).
func NewGRPCClient(endpoint, serverName, tokenFile, caFile string) (Client, error) {
	ca := &caSource{path: caFile}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // verified below, with reloading roots
		VerifyConnection: verifyPeer(ca, serverName), ServerName: serverName}
	conn, err := grpc.NewClient(endpoint,
		grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)),
		grpc.WithPerRPCCredentials(fileToken{path: tokenFile}),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
		grpc.WithUserAgent("software-factory-gke"))
	if err != nil {
		return nil, err
	}
	return NewClientFromConn(conn), nil
}

type fileToken struct{ path string }

func (f fileToken) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	b, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + strings.TrimSpace(string(b))}, nil
}

func (fileToken) RequireTransportSecurity() bool { return true }

func ref(atespace, name string) *pb.ObjectRef { return &pb.ObjectRef{Atespace: atespace, Name: name} }

func (g *grpcClient) CreateActor(ctx context.Context, atespace, name, template string) error {
	_, err := g.c.CreateActor(ctx, &pb.CreateActorRequest{Actor: &pb.Actor{
		Metadata:      &pb.ResourceMetadata{Atespace: atespace, Name: name},
		ActorTemplate: ref(atespace, template),
	}})
	return err
}

func (g *grpcClient) DeleteActor(ctx context.Context, atespace, name string) error {
	_, err := g.c.DeleteActor(ctx, &pb.DeleteActorRequest{Actor: ref(atespace, name)})
	return err
}

func (g *grpcClient) SuspendActor(ctx context.Context, atespace, name string) error {
	_, err := g.c.SuspendActor(ctx, &pb.SuspendActorRequest{Actor: ref(atespace, name),
		Options: &pb.SuspendOptions{Mode: pb.DurabilityMode_DURABILITY_MODE_ASYNCHRONOUS}})
	return err
}

func (g *grpcClient) CreateEgressPolicy(ctx context.Context, atespace, actor string, p EgressPolicy) error {
	policy := p.Proto()
	// The policy is a singleton child of the actor: same atespace, name "default".
	policy.Metadata = &pb.ResourceMetadata{Atespace: atespace, Name: "default"}
	_, err := g.c.CreateActorEgressPolicy(ctx, &pb.CreateActorEgressPolicyRequest{Actor: ref(atespace, actor), EgressPolicy: policy})
	return err
}

func (g *grpcClient) ListActors(ctx context.Context, atespace string) ([]Actor, error) {
	var out []Actor
	token := ""
	for {
		resp, err := g.c.ListActors(ctx, &pb.ListActorsRequest{Atespace: atespace, Options: &pb.ListOptions{PageSize: 500, PageToken: token}})
		if err != nil {
			return nil, err
		}
		for _, a := range resp.GetActors() {
			act := Actor{Name: a.GetMetadata().GetName(), Template: a.GetActorTemplate().GetName(),
				State: stateName(a.GetStatus().GetState()), WorkerPod: a.GetStatus().GetWorkerAssignment().GetWorkerPod(),
				Generation: a.GetStatus().GetLastAssignedGeneration()}
			if ts := a.GetMetadata().GetCreateTime(); ts != nil {
				act.Created = ts.AsTime()
			}
			out = append(out, act)
		}
		if token = resp.GetNextPageToken(); token == "" {
			return out, nil
		}
	}
}

func (g *grpcClient) ListWorkers(ctx context.Context) ([]Worker, error) {
	var out []Worker
	token := ""
	for {
		resp, err := g.c.ListWorkers(ctx, &pb.ListWorkersRequest{Options: &pb.ListOptions{PageSize: 500, PageToken: token}})
		if err != nil {
			return nil, err
		}
		for _, w := range resp.GetWorkers() {
			wk := Worker{Pod: w.GetWorkerPod(), State: workerStateName(w.GetStatus().GetState())}
			as, err := g.c.ListWorkerActorAssignments(ctx, &pb.ListWorkerActorAssignmentsRequest{Worker: ref("", w.GetMetadata().GetName())})
			if err == nil && len(as.GetActorAssignments()) > 0 {
				wk.Actor = as.GetActorAssignments()[0].GetActor().GetName()
			}
			out = append(out, wk)
		}
		if token = resp.GetNextPageToken(); token == "" {
			return out, nil
		}
	}
}

func stateName(s pb.ActorState) string {
	switch s {
	case pb.ActorState_ACTOR_STATE_RUNNING:
		return "running"
	case pb.ActorState_ACTOR_STATE_SUSPENDED:
		return "suspended"
	case pb.ActorState_ACTOR_STATE_RESUMING:
		return "resuming"
	case pb.ActorState_ACTOR_STATE_SUSPENDING:
		return "suspending"
	case pb.ActorState_ACTOR_STATE_CRASHED:
		return "crashed"
	case pb.ActorState_ACTOR_STATE_DELETING:
		return "deleting"
	case pb.ActorState_ACTOR_STATE_REVERTING:
		return "reverting"
	}
	return "unknown"
}

func workerStateName(s pb.WorkerState) string {
	switch s {
	case pb.WorkerState_WORKER_STATE_ACTIVE:
		return "active"
	case pb.WorkerState_WORKER_STATE_DRAINING:
		return "draining"
	case pb.WorkerState_WORKER_STATE_UNAVAILABLE:
		return "unavailable"
	}
	return "unknown"
}
