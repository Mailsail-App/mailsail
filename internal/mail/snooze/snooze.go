// Package snooze brings snoozed messages back to the Inbox when their time
// comes. Messages are snoozed over JMAP (Email/set snoozedUntil), which
// moves them to the Snoozed folder, adds the $snoozed keyword and records
// the wake-up time in the snoozes table.
package snooze

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
)

// batch is how many snoozes one pass wakes at most.
const batch = 500

// Service wakes snoozed messages.
type Service struct {
	store  *db.Store
	logger *slog.Logger
	now    func() time.Time
}

// New returns the service.
func New(store *db.Store, logger *slog.Logger) *Service {
	return &Service{store: store, logger: logger, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// WakeDue wakes every snooze whose time has come, in every workspace: the
// message goes back to the Inbox, unread, with its received time set to
// now so that it sorts at the top. A message the user has moved out of
// the Snoozed folder stays where it is and only loses its snooze. It
// returns how many messages were woken.
func (s *Service) WakeDue(ctx context.Context) (int, error) {
	now := s.now()
	total := 0
	for {
		rows, err := s.store.Pool().Query(ctx, `SELECT tenant_id, message_id FROM snoozes WHERE until <= $1 ORDER BY until LIMIT $2`, now, batch)
		if err != nil {
			return total, err
		}
		type due struct{ tenant, message uuid.UUID }
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
			var d due
			return d, r.Scan(&d.tenant, &d.message)
		})
		if err != nil {
			return total, err
		}
		byTenant := map[uuid.UUID][]uuid.UUID{}
		for _, d := range list {
			byTenant[d.tenant] = append(byTenant[d.tenant], d.message)
		}
		for tenantID, ids := range byTenant {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			n, err := s.wake(ctx, tenantID, ids, now)
			if err != nil {
				s.logger.ErrorContext(ctx, "wake snoozed messages", "tenant_id", tenantID, "error", err)
				continue
			}
			total += n
		}
		if len(list) < batch {
			return total, nil
		}
	}
}

func (s *Service) wake(ctx context.Context, tenantID uuid.UUID, ids []uuid.UUID, now time.Time) (int, error) {
	n := 0
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		gone, err := tx.Query(ctx, `DELETE FROM snoozes WHERE message_id = ANY ($1) AND until <= $2 RETURNING message_id, mailbox_id`, ids, now)
		if err != nil {
			return err
		}
		type woken struct{ message, mailbox uuid.UUID }
		list, err := pgx.CollectRows(gone, func(r pgx.CollectableRow) (woken, error) {
			var w woken
			return w, r.Scan(&w.message, &w.mailbox)
		})
		if err != nil {
			return err
		}
		q := dbgen.New(tx)
		ensured := map[uuid.UUID]bool{}
		for _, w := range list {
			if !ensured[w.mailbox] {
				if err := folders.Ensure(ctx, q, tenantID, w.mailbox); err != nil {
					return err
				}
				ensured[w.mailbox] = true
			}
			// Back to the Inbox only from Snoozed; unread, and newest.
			tag, err := tx.Exec(ctx, `UPDATE messages m SET folder_id = i.id, received_at = $2,
					keywords = array_remove(array_remove(m.keywords, '$snoozed'), '$seen')
				FROM folders f, folders i
				WHERE m.id = $1 AND f.id = m.folder_id AND f.role = 'snoozed' AND i.mailbox_id = m.mailbox_id AND i.role = 'inbox'`, w.message, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				if _, err := tx.Exec(ctx, `UPDATE messages SET keywords = array_remove(keywords, '$snoozed') WHERE id = $1`, w.message); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE threads t SET last_message_at = greatest(t.last_message_at, $2)
				FROM messages m WHERE m.id = $1 AND t.id = m.thread_id`, w.message, now); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// WakeArgs is the periodic job that wakes snoozed messages.
type WakeArgs struct{}

// Kind names the job.
func (WakeArgs) Kind() string { return "mail.snooze.wake" }

type wakeWorker struct {
	river.WorkerDefaults[WakeArgs]
	svc *Service
}

func (w *wakeWorker) Work(ctx context.Context, _ *river.Job[WakeArgs]) error {
	n, err := w.svc.WakeDue(ctx)
	if n > 0 {
		w.svc.logger.InfoContext(ctx, "snoozed messages woken", "count", n)
	}
	return err
}

// Register adds the wake worker.
func (s *Service) Register(w *river.Workers) { river.AddWorker(w, &wakeWorker{svc: s}) }

// Periodic wakes snoozed messages every minute.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return WakeArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
