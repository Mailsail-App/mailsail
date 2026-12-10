package domain

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// CheckDueArgs is the periodic job that re-checks domains' DNS records.
type CheckDueArgs struct{}

// Kind implements river.JobArgs.
func (CheckDueArgs) Kind() string { return "domain.check_due" }

// InsertOpts keeps a slow run from piling up duplicates behind it.
func (CheckDueArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: time.Minute}, MaxAttempts: 1}
}

// Worker runs CheckDue. Re-running it is harmless: a check only rewrites
// the latest results.
type Worker struct {
	river.WorkerDefaults[CheckDueArgs]
	Service *Service
}

// Work implements river.Worker.
func (w *Worker) Work(ctx context.Context, _ *river.Job[CheckDueArgs]) error {
	_, err := w.Service.CheckDue(ctx)
	return err
}

// Timeout bounds one sweep.
func (w *Worker) Timeout(*river.Job[CheckDueArgs]) time.Duration { return 4 * time.Minute }

// Periodic schedules the sweep once a minute; the query inside decides
// which domains are actually due.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return CheckDueArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
