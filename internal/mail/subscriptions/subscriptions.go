// Package subscriptions lists the newsletters a mailbox receives and
// unsubscribes from them: by an RFC 8058 one-click POST when the sender
// offers it, else by mail through the workspace's relay, else by handing
// the user the sender's page. It also keeps the mailbox's Promotions
// setting.
package subscriptions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/bulk"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/netguard"
)

// Subscription is a sender whose mail offers a way to unsubscribe.
type Subscription struct {
	ID          uuid.UUID `json:"id"`
	Sender      string    `json:"sender"`
	SenderName  string    `json:"sender_name"`
	ListID      string    `json:"list_id"`
	Messages    int32     `json:"messages"`
	LastSubject string    `json:"last_subject"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	// Methods are the ways to unsubscribe, best first: post, mail, browser.
	Methods        []string   `json:"methods"`
	UnsubscribedAt *time.Time `json:"unsubscribed_at"`
	// UnsubscribeMethod is how the last unsubscribe went.
	UnsubscribeMethod string `json:"unsubscribe_method,omitempty"`
}

// Mailer sends the message a mailto unsubscribe address asks for.
type Mailer interface {
	SendUnsubscribe(ctx context.Context, tenantID, mailboxID uuid.UUID, to, subject, body string) error
}

// Service lists subscriptions and unsubscribes.
type Service struct {
	store  *db.Store
	mailer Mailer
	blocks *blocklist.Service
	client *http.Client
	logger *slog.Logger
}

// postTimeout bounds a one-click unsubscribe request.
const postTimeout = 15 * time.Second

// New creates the service. One-click requests go only to public addresses
// and do not follow redirects.
func New(store *db.Store, mailer Mailer, blocks *blocklist.Service, logger *slog.Logger) *Service {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = netguard.Dialer(10 * time.Second).DialContext
	tr.Proxy = nil
	return &Service{store: store, mailer: mailer, blocks: blocks, logger: logger, client: &http.Client{
		Transport: tr, Timeout: postTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// SetHTTPClient replaces the client one-click requests use (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.client = c }

func access(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID, write bool) error {
	var perm string
	err := tx.QueryRow(ctx, `SELECT permission FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2`, mailboxID, id.UserID).Scan(&perm)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if write && perm == "read" {
		return apperr.ErrForbidden
	}
	return nil
}

type row struct {
	Subscription
	url, mail string
	oneClick  bool
}

const columns = `id, sender, sender_name, list_id, messages, last_subject, last_seen_at, unsubscribed_at, unsubscribe_method,
	unsubscribe_url, unsubscribe_mail, one_click`

func scan(r pgx.CollectableRow) (row, error) {
	var x row
	err := r.Scan(&x.ID, &x.Sender, &x.SenderName, &x.ListID, &x.Messages, &x.LastSubject, &x.LastSeenAt, &x.UnsubscribedAt,
		&x.UnsubscribeMethod, &x.url, &x.mail, &x.oneClick)
	x.Methods = []string{}
	if x.oneClick && x.url != "" {
		x.Methods = append(x.Methods, "post")
	}
	if x.mail != "" {
		x.Methods = append(x.Methods, "mail")
	}
	if x.url != "" {
		x.Methods = append(x.Methods, "browser")
	}
	return x, err
}

// List returns a mailbox's subscriptions, most recent mail first.
func (s *Service) List(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Subscription, error) {
	out := []Subscription{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM mail_subscriptions WHERE mailbox_id = $1
			ORDER BY unsubscribed_at IS NOT NULL, last_seen_at DESC LIMIT 1000`, mailboxID)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, scan)
		for _, x := range list {
			out = append(out, x.Subscription)
		}
		return err
	})
	return out, err
}

// UnsubscribeInput says what else to do with the sender's mail.
type UnsubscribeInput struct {
	// Archive moves the sender's mail out of Inbox and Promotions.
	Archive bool `json:"archive"`
	// Block files the sender's future mail in Junk.
	Block bool `json:"block"`
}

// Result is how an unsubscribe went.
type Result struct {
	// Method is post (done by one-click), mail (a request was sent) or
	// browser (the user must finish on URL).
	Method   string `json:"method"`
	URL      string `json:"url,omitempty"`
	Archived int64  `json:"archived"`
	Blocked  bool   `json:"blocked"`
}

// Unsubscribe leaves a list by the best way it offers.
func (s *Service) Unsubscribe(ctx context.Context, id *auth.Identity, mailboxID, subID uuid.UUID, in UnsubscribeInput) (Result, error) {
	var sub row
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM mail_subscriptions WHERE id = $1 AND mailbox_id = $2`, subID, mailboxID)
		if err != nil {
			return err
		}
		sub, err = pgx.CollectExactlyOneRow(rows, scan)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		return err
	})
	if err != nil {
		return Result{}, err
	}
	var res Result
	if sub.oneClick && sub.url != "" {
		if err := s.post(ctx, sub.url); err == nil {
			res.Method = "post"
		} else {
			s.logger.InfoContext(ctx, "one-click unsubscribe failed", "mailbox_id", mailboxID, "error", err)
		}
	}
	if res.Method == "" && sub.mail != "" {
		to, subject, body := bulk.MailtoParts(sub.mail)
		if to != "" {
			if err := s.mailer.SendUnsubscribe(ctx, id.TenantID, mailboxID, to, subject, body); err == nil {
				res.Method = "mail"
			} else if !errors.Is(err, inbound.ErrNotSent) {
				return Result{}, err
			}
		}
	}
	if res.Method == "" && sub.url != "" {
		res.Method, res.URL = "browser", sub.url
	}
	if res.Method == "" {
		return Result{}, apperr.Conflict("unsubscribe_unavailable", "This sender offers no way to unsubscribe that works now.")
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mail_subscriptions SET unsubscribed_at = now(), unsubscribe_method = $2 WHERE id = $1`, sub.ID, res.Method); err != nil {
			return err
		}
		if !in.Archive {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE messages SET folder_id = (SELECT id FROM folders WHERE mailbox_id = $1 AND role = $3)
			WHERE mailbox_id = $1 AND lower(from_addr) = $2
			AND folder_id IN (SELECT id FROM folders WHERE mailbox_id = $1 AND role = $4
				UNION SELECT promotions_folder_id FROM mailbox_sorting WHERE mailbox_id = $1 AND promotions_folder_id IS NOT NULL)
			AND EXISTS (SELECT 1 FROM folders WHERE mailbox_id = $1 AND role = $3)`, mailboxID, sub.Sender, folders.Archive, folders.Inbox)
		if err != nil {
			return err
		}
		res.Archived = tag.RowsAffected()
		if res.Archived > 0 {
			payload, _ := json.Marshal(map[string]string{"tenant_id": id.TenantID.String(), "mailbox_id": mailboxID.String()})
			_, err = tx.Exec(ctx, "SELECT pg_notify($1, $2)", inbound.NotifyChannel, string(payload))
		}
		return err
	})
	if err != nil {
		return res, err
	}
	if in.Block {
		if _, err := s.blocks.Add(ctx, id, mailboxID, blocklist.Input{Address: sub.Sender}); err != nil {
			return res, err
		}
		res.Blocked = true
	}
	return res, nil
}

// post makes the RFC 8058 one-click request.
func (s *Service) post(ctx context.Context, target string) error {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" {
		return fmt.Errorf("not an https address")
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mailsail-Unsubscribe/1")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// Sorting is a mailbox's built-in sorting.
type Sorting struct {
	// Promotions files newsletters and promotions in the Promotions folder.
	Promotions bool `json:"promotions"`
	// FolderID is that folder, once it exists.
	FolderID *uuid.UUID `json:"folder_id"`
}

// GetSorting returns a mailbox's sorting settings.
func (s *Service) GetSorting(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) (Sorting, error) {
	out := Sorting{Promotions: true}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT promotions, promotions_folder_id FROM mailbox_sorting WHERE mailbox_id = $1`, mailboxID).Scan(&out.Promotions, &out.FolderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return out, err
}

// SetSorting changes a mailbox's sorting settings. Turning Promotions on
// makes its folder.
func (s *Service) SetSorting(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in Sorting) (Sorting, error) {
	out := Sorting{Promotions: in.Promotions}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mailbox_sorting (mailbox_id, tenant_id, promotions) VALUES ($1, $2, $3)
			ON CONFLICT (mailbox_id) DO UPDATE SET promotions = EXCLUDED.promotions, updated_at = now()`, mailboxID, id.TenantID, in.Promotions); err != nil {
			return err
		}
		var folder *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT promotions_folder_id FROM mailbox_sorting WHERE mailbox_id = $1`, mailboxID).Scan(&folder); err != nil {
			return err
		}
		if in.Promotions && folder == nil {
			f, err := inbound.EnsurePromotionsFolder(ctx, tx, id.TenantID, mailboxID)
			if err != nil {
				return err
			}
			folder = &f
		}
		out.FolderID = folder
		return nil
	})
	return out, err
}
