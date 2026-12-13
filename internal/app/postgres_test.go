package app

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/queue/pgqueue"
)

func TestPostgresWorker(t *testing.T) {
	dsn := os.Getenv("GOFLOW_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("needs PostgreSQL")
	}
	t.Setenv("GOFLOW_DATABASE_URL", dsn)
	t.Setenv("GOFLOW_TRACING", "off")
	a, err := New(testConfig(t, ModeWorker))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pg, ok := a.Queue.(*pgqueue.Queue)
	if !ok || a.Worker == nil {
		t.Fatal("missing postgres worker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	job, err := queue.NewJob("pg.test", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	a.Worker.Handle("pg.test", func(context.Context, *queue.Job) error { return nil })
	if err := pg.Enqueue(ctx, job); err != nil {
		t.Fatal(err)
	}
	a.Worker.Start(ctx, 1)
	defer a.Worker.Stop()
	for {
		info, err := pg.Get(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if info.Status == pgqueue.StatusSucceeded {
			rows, err := pg.Recent(ctx, job.ID, "completed", 1)
			if err != nil || len(rows) != 1 || rows[0].Job.ID != job.ID {
				t.Fatalf("worker status missing from API listing %v %v", rows, err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("job never completed")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
