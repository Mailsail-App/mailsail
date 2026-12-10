package calendar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/davsync"
	"github.com/mailsail-app/mailsail/internal/netguard"
)

// Subscription limits.
const (
	MaxFeedBytes   = 20 << 20
	MaxFeedObjects = 20000
	// RefreshEvery is how often a subscription is fetched.
	RefreshEvery = time.Hour
)

// SubscribeInput names an .ics feed to follow.
type SubscribeInput struct {
	Name  string  `json:"name"`
	URL   string  `json:"url"`
	Color *string `json:"color"`
}

// FeedURL checks and normalizes a feed address: http(s), or webcal(s)
// meaning https.
func FeedURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	bad := apperr.Invalid("invalid_url", "Enter the calendar's address, starting with https:// or webcal://.")
	if err != nil || u.Host == "" || u.User != nil || len(raw) > 2048 {
		return "", bad
	}
	switch strings.ToLower(u.Scheme) {
	case "webcal", "webcals", "https":
		u.Scheme = "https"
	case "http":
	default:
		return "", bad
	}
	u.Fragment = ""
	return u.String(), nil
}

// SetHTTPClient replaces the client used to fetch subscriptions (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.http = c }

func (s *Service) feedClient() *http.Client {
	if s.http != nil {
		return s.http
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext:           netguard.Dialer(10 * time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			MaxIdleConns:          4,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// Subscribe adds a read-only calendar that mirrors a feed, and fetches it.
// A feed that cannot be read is still added; FetchError says why.
func (s *Service) Subscribe(ctx context.Context, id *auth.Identity, in SubscribeInput) (Calendar, error) {
	feed, err := FeedURL(in.URL)
	if err != nil {
		return Calendar{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		u, _ := url.Parse(feed)
		name = u.Host
	}
	cal, err := s.Create(ctx, id, Input{Slug: "subscription-" + uuid.NewString()[:8], Name: &name, Color: in.Color, SourceURL: feed})
	if err != nil {
		return Calendar{}, err
	}
	_ = s.Refresh(ctx, id.TenantID, cal.ID)
	return s.Calendar(ctx, id, cal.ID)
}

// RefreshNow fetches one of the caller's subscriptions now.
func (s *Service) RefreshNow(ctx context.Context, id *auth.Identity, calID uuid.UUID) (Calendar, error) {
	cal, err := s.Calendar(ctx, id, calID)
	if err != nil {
		return Calendar{}, err
	}
	if cal.SourceURL == "" || cal.Access != Owner {
		return Calendar{}, apperr.Conflict("not_a_subscription", "Only your subscribed calendars can be refreshed.")
	}
	_ = s.Refresh(ctx, id.TenantID, calID)
	return s.Calendar(ctx, id, calID)
}

// Refresh fetches a subscription and makes its objects match the feed. The
// outcome is recorded on the calendar; the error is returned too.
func (s *Service) Refresh(ctx context.Context, tenantID, calID uuid.UUID) error {
	var (
		owner uuid.UUID
		feed  string
	)
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT owner_id, source_url FROM calendars WHERE id = $1 AND source_url <> ''`, calID).Scan(&owner, &feed)
	})
	if err != nil {
		return err
	}
	objects, ferr := s.fetch(ctx, feed)
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		if ferr != nil {
			_, err := tx.Exec(ctx, `UPDATE calendars SET fetched_at = now(), fetch_error = $2 WHERE id = $1`, calID, ferr.Error())
			return err
		}
		cal, err := get(ctx, tx, &auth.Identity{TenantID: tenantID, UserID: owner}, calID)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT name, etag FROM calendar_objects WHERE calendar_id = $1`, calID)
		if err != nil {
			return err
		}
		have := map[string]string{}
		for rows.Next() {
			var n, e string
			if err := rows.Scan(&n, &e); err != nil {
				return err
			}
			have[n] = e
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for name, o := range objects {
			if have[name] == davsync.ETag(o.data) {
				continue
			}
			cur, err := lockObject(ctx, tx, calID, name)
			if err != nil {
				return err
			}
			if _, err := write(ctx, tx, tenantID, cal, cur, name, o.data, o.parsed); err != nil {
				return err
			}
		}
		for name := range have {
			if _, ok := objects[name]; ok {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM calendar_objects WHERE calendar_id = $1 AND name = $2`, calID, name); err != nil {
				return err
			}
			if _, err := davsync.Bump(ctx, tx, "calendars", calID, tenantID, name, true); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE calendars SET fetched_at = now(), fetch_error = '' WHERE id = $1`, calID)
		return err
	})
	if err != nil {
		s.logger.WarnContext(ctx, "calendar subscription not stored", "tenant_id", tenantID, "calendar_id", calID, "error", err)
		return err
	}
	if ferr != nil {
		s.logger.InfoContext(ctx, "calendar subscription not fetched", "tenant_id", tenantID, "calendar_id", calID, "error", ferr)
	}
	return ferr
}

type feedObject struct {
	data   []byte
	parsed *ics.Object
}

// fetch reads a feed and splits it into one object per UID.
func (s *Service) fetch(ctx context.Context, feed string) (map[string]feedObject, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed, nil)
	if err != nil {
		return nil, errors.New("invalid address")
	}
	req.Header.Set("Accept", "text/calendar, */*;q=0.5")
	req.Header.Set("User-Agent", "Mailsail calendar subscription")
	res, err := s.feedClient().Do(req)
	if err != nil {
		if errors.Is(err, netguard.ErrNotAllowed) {
			return nil, errors.New("the address is not on the public internet")
		}
		return nil, errors.New("the server could not be reached")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxFeedBytes+1))
	if err != nil {
		return nil, errors.New("the download failed")
	}
	if len(body) > MaxFeedBytes {
		return nil, errors.New("the calendar is larger than 20 MB")
	}
	return splitFeed(body)
}

// splitFeed turns a feed into objects keyed by resource name.
func splitFeed(body []byte) (map[string]feedObject, error) {
	dec := ical.NewDecoder(bytes.NewReader(body))
	zones := map[string]*ical.Component{}
	groups := map[string][]*ical.Component{}
	var order []string
	for {
		cal, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if len(order) == 0 {
				return nil, errors.New("this is not an iCalendar file")
			}
			break
		}
		for _, c := range cal.Children {
			switch c.Name {
			case ical.CompTimezone:
				id, _ := c.Props.Text(ical.PropTimezoneID)
				zones[id] = c
			case ical.CompEvent, ical.CompToDo:
				uid, _ := c.Props.Text(ical.PropUID)
				if uid == "" {
					continue
				}
				if _, ok := groups[uid]; !ok {
					order = append(order, uid)
				}
				groups[uid] = append(groups[uid], c)
			}
		}
	}
	if len(order) > MaxFeedObjects {
		return nil, fmt.Errorf("the calendar has more than %d events", MaxFeedObjects)
	}
	out := map[string]feedObject{}
	for _, uid := range order {
		cal := ical.NewCalendar()
		cal.Props.SetText(ical.PropVersion, "2.0")
		cal.Props.SetText(ical.PropProductID, "-//Mailsail//Subscription//EN")
		used := map[string]bool{}
		for _, c := range groups[uid] {
			for _, props := range c.Props {
				for _, p := range props {
					if tz := p.Params.Get(ical.PropTimezoneID); tz != "" && zones[tz] != nil && !used[tz] {
						used[tz] = true
						cal.Children = append(cal.Children, zones[tz])
					}
				}
			}
		}
		cal.Children = append(cal.Children, groups[uid]...)
		parsed, err := ics.FromCalendar(cal)
		if err != nil {
			continue // a broken event does not spoil the rest
		}
		data, err := ics.Encode(cal)
		if err != nil || len(data) > MaxObjectBytes {
			continue
		}
		if _, _, err := parsed.Bounds(time.UTC); err != nil {
			continue
		}
		sum := sha256.Sum256([]byte(uid))
		out[hex.EncodeToString(sum[:12])+".ics"] = feedObject{data: data, parsed: parsed}
	}
	return out, nil
}

// RefreshDue fetches the subscriptions not fetched for RefreshEvery, in
// every workspace.
func (s *Service) RefreshDue(ctx context.Context) (int, error) {
	rows, err := s.store.Pool().Query(ctx, `
		SELECT tenant_id, id FROM calendars
		WHERE source_url <> '' AND (fetched_at IS NULL OR fetched_at < now() - $1::interval)
		ORDER BY fetched_at NULLS FIRST LIMIT 200`, fmt.Sprintf("%d seconds", int(RefreshEvery.Seconds())))
	if err != nil {
		return 0, err
	}
	type due struct{ tenant, cal uuid.UUID }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		return d, r.Scan(&d.tenant, &d.cal)
	})
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		_ = s.Refresh(ctx, d.tenant, d.cal)
	}
	return len(list), nil
}

// MaintenanceArgs is the periodic calendar job: refresh subscriptions and
// prune the change log.
type MaintenanceArgs struct{}

// Kind names the job.
func (MaintenanceArgs) Kind() string { return "calendar.maintenance" }

type maintenanceWorker struct {
	river.WorkerDefaults[MaintenanceArgs]
	svc *Service
}

func (w *maintenanceWorker) Timeout(*river.Job[MaintenanceArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *maintenanceWorker) Work(ctx context.Context, _ *river.Job[MaintenanceArgs]) error {
	if _, err := w.svc.RefreshDue(ctx); err != nil {
		return err
	}
	return davsync.Prune(ctx, w.svc.store.Pool())
}

// Register adds the maintenance worker.
func (s *Service) Register(w *river.Workers) { river.AddWorker(w, &maintenanceWorker{svc: s}) }

// Periodic runs maintenance every ten minutes.
func (s *Service) Periodic() []*river.PeriodicJob {
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return MaintenanceArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}
