// Package queue runs background jobs on River, a PostgreSQL-backed queue.
// Retries, scheduled jobs and dead-lettering all go through it; there is no
// Redis. Every job must be idempotent: River guarantees at-least-once.
package queue

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// Client is the River client bound to pgx transactions.
type Client = river.Client[pgx.Tx]

// HeartbeatArgs is a periodic no-op job. Its completion timestamp is exported
// as a metric so a stalled queue can be alerted on.
type HeartbeatArgs struct{}

// Kind implements river.JobArgs.
func (HeartbeatArgs) Kind() string { return "queue.heartbeat" }

type heartbeatWorker struct {
	river.WorkerDefaults[HeartbeatArgs]
	last prometheus.Gauge
}

func (w *heartbeatWorker) Work(context.Context, *river.Job[HeartbeatArgs]) error {
	w.last.SetToCurrentTime()
	return nil
}

// Config lets feature modules plug their jobs into the queue.
type Config struct {
	// Register adds workers.
	Register []func(*river.Workers)
	// Periodic lists recurring jobs.
	Periodic []*river.PeriodicJob
	// RescueStuckJobsAfter is how long a job may stay running before it is
	// assumed lost (its process died) and retried. Default 5 minutes.
	RescueStuckJobsAfter time.Duration
	// JobTimeout is the default job deadline; it must be shorter than
	// RescueStuckJobsAfter. Default 1 minute.
	JobTimeout time.Duration
}

// New builds the queue client and registers its metrics on reg. Call Start
// on the result to begin working jobs.
func New(pool *pgxpool.Pool, logger *slog.Logger, reg prometheus.Registerer, cfg Config) (*Client, error) {
	last := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mailsail_queue_last_heartbeat_timestamp_seconds",
		Help: "Unix time the queue last completed its heartbeat job.",
	})
	reg.MustRegister(last, &backlogCollector{pool: pool})

	workers := river.NewWorkers()
	river.AddWorker(workers, &heartbeatWorker{last: last})
	for _, fn := range cfg.Register {
		fn(workers)
	}
	periodic := append([]*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return HeartbeatArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
	}, cfg.Periodic...)

	if cfg.JobTimeout <= 0 {
		cfg.JobTimeout = time.Minute
	}
	if cfg.RescueStuckJobsAfter <= 0 {
		cfg.RescueStuckJobsAfter = 5 * time.Minute
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		JobTimeout:           cfg.JobTimeout,
		RescueStuckJobsAfter: cfg.RescueStuckJobsAfter,
		Logger:               logger,
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 20}},
		Workers:              workers,
		Middleware:           []rivertype.Middleware{&traceMiddleware{logger: logger}},
		PeriodicJobs:         periodic,
	})
	if err != nil {
		return nil, fmt.Errorf("create queue client: %w", err)
	}
	return client, nil
}

// traceMiddleware gives every job a trace span, so its log lines carry a
// trace ID, and logs failures.
type traceMiddleware struct {
	river.MiddlewareDefaults
	logger *slog.Logger
}

func (m *traceMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	ctx, span := otel.Tracer("mailsail/queue").Start(ctx, "job "+job.Kind)
	defer span.End()
	span.SetAttributes(
		attribute.String("job.kind", job.Kind),
		attribute.Int64("job.id", job.ID),
		attribute.Int("job.attempt", job.Attempt),
	)
	err := doInner(ctx)
	if err != nil {
		span.SetStatus(codes.Error, "job failed")
		m.logger.WarnContext(ctx, "job failed", "kind", job.Kind, "job_id", job.ID, "attempt", job.Attempt, "error", err)
	}
	return err
}

// backlogCollector exports the number of jobs per state at scrape time.
type backlogCollector struct {
	pool *pgxpool.Pool
}

var backlogDesc = prometheus.NewDesc(
	"mailsail_queue_jobs",
	"Number of queue jobs by state (available + scheduled + retryable is the backlog).",
	[]string{"state"}, nil,
)

var backlogStates = []string{"available", "scheduled", "retryable", "running", "discarded"}

func (c *backlogCollector) Describe(ch chan<- *prometheus.Desc) { ch <- backlogDesc }

func (c *backlogCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := c.pool.Query(ctx,
		`SELECT state::text, count(*) FROM river_job WHERE state::text = ANY($1) GROUP BY state`, backlogStates)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(backlogDesc, err)
		return
	}
	defer rows.Close()
	counts := map[string]float64{}
	for rows.Next() {
		var state string
		var n int64
		if err := rows.Scan(&state, &n); err != nil {
			ch <- prometheus.NewInvalidMetric(backlogDesc, err)
			return
		}
		counts[state] = float64(n)
	}
	if err := rows.Err(); err != nil {
		ch <- prometheus.NewInvalidMetric(backlogDesc, err)
		return
	}
	for _, s := range backlogStates {
		ch <- prometheus.MustNewConstMetric(backlogDesc, prometheus.GaugeValue, counts[s], s)
	}
}
