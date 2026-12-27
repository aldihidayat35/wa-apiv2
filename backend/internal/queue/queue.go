package queue

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

// Migrate ensures River's internal job queue tables are up to date.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return fmt.Errorf("init river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("run river migrate: %w", err)
	}
	return nil
}

// PingArgs is a lightweight health/smoke job for River queue verification.
type PingArgs struct {
	Label string `json:"label"`
}

func (PingArgs) Kind() string { return "system.ping" }

type PingWorker struct {
	river.WorkerDefaults[PingArgs]
}

func (w *PingWorker) Work(_ context.Context, _ *river.Job[PingArgs]) error {
	return nil
}

// NewClient initializes River client wired to PostgreSQL.
func NewClient(pool *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &PingWorker{})

	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 4},
		},
		Workers: workers,
	})
	if err != nil {
		return nil, fmt.Errorf("init river client: %w", err)
	}
	return client, nil
}
