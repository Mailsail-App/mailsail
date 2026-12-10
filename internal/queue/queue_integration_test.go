//go:build integration

package queue_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/queue"
	itest "github.com/mailsail-app/mailsail/internal/testutil"
)

type flakyArgs struct {
	Note string `json:"note"`
}

func (flakyArgs) Kind() string { return "test.flaky" }

// flakyWorker fails its first attempt and succeeds on the retry.
type flakyWorker struct {
	river.WorkerDefaults[flakyArgs]
	attempts atomic.Int32
	done     chan struct{}
}

func (w *flakyWorker) Work(context.Context, *river.Job[flakyArgs]) error {
	if w.attempts.Add(1) == 1 {
		return errors.New("transient failure")
	}
	close(w.done)
	return nil
}

func (w *flakyWorker) NextRetry(*river.Job[flakyArgs]) time.Time { return time.Now() }

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestQueueRunsAndRetriesJobs(t *testing.T) {
	ctx := context.Background()
	if _, err := obs.SetupTracing(ctx, "test", func(string) string { return "" }); err != nil {
		t.Fatal(err)
	}
	pg := itest.StartPostgres(t)
	pool := pg.Pool(t)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	logs := &syncBuffer{}
	logger := obs.NewLogger(logs, slog.LevelWarn, "json")
	reg := prometheus.NewRegistry()
	flaky := &flakyWorker{done: make(chan struct{})}
	client, err := queue.New(pool, logger, reg, queue.Config{Register: []func(*river.Workers){func(w *river.Workers) { river.AddWorker(w, flaky) }}})
	if err != nil {
		t.Fatal(err)
	}

	// Enqueued before the client starts: this is the backlog.
	if _, err := client.Insert(ctx, flakyArgs{Note: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	if n := gauge(t, reg, "mailsail_queue_jobs", "available"); n != 1 {
		t.Fatalf("backlog before start = %v, want 1", n)
	}

	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_ = client.Stop(stopCtx)
	}()

	select {
	case <-flaky.done:
	case <-time.After(30 * time.Second):
		t.Fatal("job was not retried to success within 30 s")
	}
	if n := flaky.attempts.Load(); n != 2 {
		t.Fatalf("attempts = %d, want 2", n)
	}
	if out := logs.String(); !strings.Contains(out, "transient failure") || !strings.Contains(out, `"trace_id"`) {
		t.Errorf("failed attempt not logged with a trace id: %s", out)
	}

	// The periodic heartbeat runs on start and stamps its metric.
	deadline := time.Now().Add(20 * time.Second)
	for gauge(t, reg, "mailsail_queue_last_heartbeat_timestamp_seconds", "") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("heartbeat metric never set")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n := gauge(t, reg, "mailsail_queue_jobs", "available"); n != 0 {
		t.Errorf("backlog after processing = %v, want 0", n)
	}
	if n, err := testutil.GatherAndCount(reg, "mailsail_queue_jobs"); err != nil || n != 5 {
		t.Errorf("mailsail_queue_jobs series = %d (%v), want 5 states", n, err)
	}
}

func gauge(t *testing.T, reg *prometheus.Registry, name, state string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			if state == "" {
				return m.GetGauge().GetValue()
			}
			for _, l := range m.GetLabel() {
				if l.GetName() == "state" && l.GetValue() == state {
					return m.GetGauge().GetValue()
				}
			}
		}
	}
	t.Fatalf("metric %s{state=%q} not found", name, state)
	return 0
}
