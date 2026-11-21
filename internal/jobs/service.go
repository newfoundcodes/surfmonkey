package jobs

import (
	"context"
	"time"
)

// Service is what the API layer needs from a job queue; Queue (one node)
// and Cluster (several nodes sharing Redis) both implement it.
type Service interface {
	Register(typ string, r Runner)
	Types() []string
	Start()
	Stop(ctx context.Context)
	Submit(ctx context.Context, o SubmitOptions) (*Job, error)
	Get(id string) (*Job, error)
	Result(ctx context.Context, id string) ([]byte, string, string, error)
	ResultURL(ctx context.Context, id string) (string, bool)
	List(status Status, typ string, limit int) []*Job
	Cancel(id string) (*Job, error)
	Delete(id string) error
	Stats() Stats
	Purge(now time.Time) int
	Attempts(ctx context.Context, id string) ([]*Attempt, error)
	SetGate(gate func() error)
	SetNode(name string)
	SetStore(store Store)
	StoreName() string
	SetResultStore(store ResultStore, presign time.Duration)
	ResultStoreName() string
}

var (
	_ Service = (*Queue)(nil)
	_ Service = (*Cluster)(nil)
)
