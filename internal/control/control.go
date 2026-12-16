// Package control is the hosted service's control plane: the operations
// its own systems (sign-up, billing, the operator console) perform on
// workspaces. They reach it over a signed API (see http.go); it never
// exposes the contents of mail, files, calendars or contacts.
package control

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/recovery"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

// UnpaidGrace is how long a workspace may stay unpaid, or past the end of
// its trial, before it becomes read-only.
const UnpaidGrace = tenant.UnpaidGrace

// Reasons a workspace is not active.
const (
	ReasonUnpaid   = "unpaid"
	ReasonOperator = "operator"
)

// Operator is who asked for an action, as the signed request named them.
type Operator struct {
	Name string
	IP   string
}

// System is the operator recorded for what Mailsail does by itself.
var System = Operator{Name: "system"}

// Service performs control-plane operations.
type Service struct {
	store   *db.Store
	domains *domain.Service
	dir     *directory.Service
	relays  *relay.Service
	hosted  string
	blobs   storage.Store
	// recovery confirms new owners' recovery addresses; nil: not asked.
	recovery *recovery.Service
	// links makes sign-in links for new owners; nil: none.
	links SignInLinker
	// checkName refuses blocked words in a changed address; nil: none.
	checkName func(string) error
	logger    *slog.Logger
	now       func() time.Time
}

// SetStorage sets the object storage purged workspaces are removed from.
func (s *Service) SetStorage(b storage.Store) { s.blobs = b }

// SetRecovery lets provisioning give the owner a recovery address.
func (s *Service) SetRecovery(r *recovery.Service) { s.recovery = r }

// SignInLinkPath is where a sign-in link is redeemed.
const SignInLinkPath = "/api/v1/auth/link"

// SignInLinker makes one-time links that sign a user in.
type SignInLinker interface {
	CreateSignInLink(ctx context.Context, tenantID, userID uuid.UUID) (string, error)
}

// SetSignInLinks lets provisioning sign the new owner straight in.
func (s *Service) SetSignInLinks(l SignInLinker) { s.links = l }

// ErrDeleted refuses changes to a deleted workspace, except restoring it.
var ErrDeleted = apperr.Conflict("tenant_deleted", "The workspace is deleted; restore it first.")

// New creates the service; hostedDomain may be empty, which leaves
// provisioning off.
func New(store *db.Store, domains *domain.Service, dir *directory.Service, relays *relay.Service, hostedDomain string, logger *slog.Logger) *Service {
	return &Service{store: store, domains: domains, dir: dir, relays: relays, hosted: hostedDomain, logger: logger, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Usage is what a workspace uses; counts only, never contents.
type Usage struct {
	Users        int64 `json:"users"`
	Mailboxes    int64 `json:"mailboxes"`
	Domains      int64 `json:"domains"`
	StorageBytes int64 `json:"storage_bytes"`
	SentToday    int64 `json:"sent_today"`
}

// Tenant is a workspace as the control plane sees it.
type Tenant struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	Subdomain         *string    `json:"subdomain"`
	Plan              string     `json:"plan"`
	Status            string     `json:"status"`
	StatusReason      string     `json:"status_reason,omitempty"`
	BillingStatus     string     `json:"billing_status"`
	TrialEndsAt       *time.Time `json:"trial_ends_at"`
	UnpaidSince       *time.Time `json:"unpaid_since"`
	ReadOnlyAt        *time.Time `json:"read_only_at,omitempty"`
	QuotaUsers        *int32     `json:"quota_users"`
	QuotaStorageBytes *int64     `json:"quota_storage_bytes"`
	DailySendLimit    *int32     `json:"daily_send_limit"`
	// TeamSize is how many people the workspace said it has at sign-up.
	TeamSize        *string    `json:"team_size,omitempty"`
	SendingPausedAt *time.Time `json:"sending_paused_at"`
	SendingPaused   string     `json:"sending_paused_reason,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	DeletedAt       *time.Time `json:"deleted_at,omitempty"`
	PurgeAt         *time.Time `json:"purge_at,omitempty"`
	Usage           *Usage     `json:"usage,omitempty"`
}

func view(t dbgen.Tenant) Tenant {
	v := Tenant{
		ID: t.ID, Name: t.Name, Subdomain: t.HostedSubdomain, Plan: t.Plan, Status: t.Status, StatusReason: t.StatusReason,
		BillingStatus: t.BillingStatus, TrialEndsAt: t.TrialEndsAt, UnpaidSince: t.UnpaidSince,
		QuotaUsers: t.QuotaUsers, QuotaStorageBytes: t.QuotaStorageBytes, DailySendLimit: t.DailySendLimit,
		SendingPausedAt: t.SendingPausedAt, SendingPaused: t.SendingPausedReason, CreatedAt: t.CreatedAt,
		TeamSize: t.TeamSize,
	}
	v.ReadOnlyAt = tenant.ReadOnlyAt(t)
	if t.DeletedAt != nil {
		at := t.DeletedAt.Add(tenant.PurgeAfter)
		v.DeletedAt, v.PurgeAt = t.DeletedAt, &at
	}
	return v
}

func usageOf(u dbgen.TenantUsageRow) *Usage {
	return &Usage{Users: u.Users, Mailboxes: u.Mailboxes, Domains: u.Domains, StorageBytes: u.StorageBytes, SentToday: u.SentToday}
}

// PlanInput is a workspace's plan and the limits that come with it; a null
// limit means none.
type PlanInput struct {
	Plan              string `json:"plan"`
	QuotaUsers        *int32 `json:"quota_users"`
	QuotaStorageBytes *int64 `json:"quota_storage_bytes"`
	DailySendLimit    *int32 `json:"daily_send_limit"`
}

var planName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,39}$`)

func (p PlanInput) check() error {
	if !planName.MatchString(p.Plan) {
		return apperr.Invalid("invalid_plan", "Plan must be a short name of lowercase letters, digits, '.', '_' or '-'.")
	}
	if (p.QuotaUsers != nil && *p.QuotaUsers < 1) || (p.QuotaStorageBytes != nil && *p.QuotaStorageBytes < 1) ||
		(p.DailySendLimit != nil && *p.DailySendLimit < 1) {
		return apperr.Invalid("invalid_quota", "Limits must be positive, or null for none.")
	}
	return nil
}

// OwnerInput is the first user of a new workspace.
type OwnerInput struct {
	// LocalPart is the part of the owner's address before the @; the
	// address is LocalPart@<subdomain>.<hosted domain>.
	LocalPart   string `json:"local_part"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
	// RecoveryEmail is a personal address outside the workspace; a link to
	// confirm it is sent there. Optional.
	RecoveryEmail string `json:"recovery_email,omitempty"`
}

// ProvisionInput creates a workspace on a free subdomain.
type ProvisionInput struct {
	Name      string `json:"name"`
	Subdomain string `json:"subdomain"`
	PlanInput
	// BillingStatus starts as trialing (with TrialEndsAt) or active.
	BillingStatus string     `json:"billing_status"`
	TrialEndsAt   *time.Time `json:"trial_ends_at"`
	Owner         OwnerInput `json:"owner"`
	// Domain is the workspace's own domain, such as acme.com, added as
	// pending: the response lists the DNS records it needs. With one, the
	// free subdomain is only the workspace's web address; without, the
	// owner's mailbox is on the subdomain.
	Domain string `json:"domain,omitempty"`
	// TeamSize records how many people the team has, such as "2-10".
	TeamSize string `json:"team_size,omitempty"`
	// Relay is an outbound relay of the workspace's own, added as its
	// default; without it the workspace sends through the server's
	// platform relay (MAILSAIL_PLATFORM_SES_*), if there is one.
	Relay *relay.CreateInput `json:"relay,omitempty"`
	// SignIn asks for a one-time link that signs the owner in, for a
	// sign-up page to send them on to their workspace.
	SignIn bool `json:"sign_in,omitempty"`
}

// Provisioned is the new workspace.
type Provisioned struct {
	Tenant     Tenant    `json:"tenant"`
	OwnerID    uuid.UUID `json:"owner_id"`
	OwnerEmail string    `json:"owner_email"`
	// Host is the workspace's web address, such as acme.mailsail.app.
	Host string `json:"host"`
	// Domain is the free subdomain as a mail domain, made only for a
	// workspace without its own domain; zero otherwise.
	Domain domain.View `json:"domain"`
	// CustomDomain is the workspace's own domain, when one was given.
	CustomDomain *domain.View `json:"custom_domain,omitempty"`
	// RecoverySent is true when the link confirming the owner's recovery
	// address went out; false without one, or with no relay to send it.
	RecoverySent bool `json:"recovery_sent"`
	// SignInPath, when SignIn was asked, is the path on the workspace's
	// web address (Host) that signs the owner in once, within an hour.
	SignInPath string `json:"sign_in_path,omitempty"`
}

var teamSizeRe = regexp.MustCompile(`^[0-9][0-9+-]{0,19}$`)

var subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)

// reserved subdomains are never given to a workspace.
var reserved = []string{"www", "mail", "mx", "smtp", "imap", "pop", "api", "app", "admin", "control", "status", "help", "support",
	"billing", "abuse", "postmaster", "dmarc", "_dmarc", "autoconfig", "autodiscover", "push", "docs", "blog", "ns", "ns1", "ns2",
	// The hosted service's own pages and its mail relay's records.
	"cloud", "webmail", "login", "signup", "account", "console", "auth", "static", "cdn", "send", "bounce", "resend", "ses"}

func isReserved(sub string) bool { return slices.Contains(reserved, sub) }

// ErrNoHostedDomain refuses provisioning on a server without one.
var ErrNoHostedDomain = apperr.New(http.StatusConflict, "no_hosted_domain", "This server has no hosted mail domain (MAILSAIL_HOSTED_DOMAIN).")

// Provision creates a workspace, its owner and their mailbox on a free
// subdomain, ready to receive mail at once.
func (s *Service) Provision(ctx context.Context, in ProvisionInput, op Operator) (Provisioned, error) {
	var out Provisioned
	if s.hosted == "" {
		return out, ErrNoHostedDomain
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 100 {
		return out, apperr.Invalid("invalid_workspace_name", "Enter a workspace name of up to 100 characters.")
	}
	sub, err := cleanSubdomain(in.Subdomain)
	if err != nil {
		return out, err
	}
	if in.Plan == "" {
		in.Plan = "trial"
	}
	if err := in.PlanInput.check(); err != nil {
		return out, err
	}
	switch in.BillingStatus {
	case "":
		in.BillingStatus = "trialing"
		fallthrough
	case "trialing":
		if in.TrialEndsAt == nil {
			return out, apperr.Invalid("trial_end_required", "Give trial_ends_at for a workspace on a trial.")
		}
	case "active":
		in.TrialEndsAt = nil
	default:
		return out, apperr.Invalid("invalid_billing_status", "A new workspace starts trialing or active.")
	}
	custom := ""
	if strings.TrimSpace(in.Domain) != "" {
		var err error
		if custom, err = domain.NormalizeName(in.Domain); err != nil {
			return out, err
		}
		if custom == s.hosted || strings.HasSuffix(custom, "."+s.hosted) {
			return out, apperr.Invalid("invalid_domain", "Enter your own domain; the subdomain of %s comes with every workspace.", s.hosted)
		}
	}
	domainName := sub + "." + s.hosted
	// With its own domain, the workspace's mail is all on it: the free
	// subdomain is then only the workspace's web address, and no mail
	// domain or alias is made for it. Without one, the owner's mailbox is
	// on the subdomain.
	hostedEmail := auth.NormalizeEmail(strings.TrimSpace(in.Owner.LocalPart) + "@" + domainName)
	if a, err := mail.ParseAddress(hostedEmail); err != nil || a.Address != hostedEmail || strings.Contains(in.Owner.LocalPart, "@") {
		return out, apperr.Invalid("invalid_email", "Choose a valid address for the owner.")
	}
	email := hostedEmail
	if custom != "" {
		email = auth.NormalizeEmail(strings.TrimSpace(in.Owner.LocalPart) + "@" + custom)
	}
	if err := auth.CheckPasswordPolicy(in.Owner.Password); err != nil {
		return out, err
	}
	var teamSize *string
	if v := strings.TrimSpace(in.TeamSize); v != "" {
		if !teamSizeRe.MatchString(v) {
			return out, apperr.Invalid("invalid_team_size", "Give the team size as a number or a range, such as 1 or 2-10.")
		}
		teamSize = &v
	}
	recoveryEmail := auth.NormalizeEmail(in.Owner.RecoveryEmail)
	if recoveryEmail != "" {
		if a, err := mail.ParseAddress(recoveryEmail); err != nil || a.Address != recoveryEmail || recoveryEmail == email || recoveryEmail == hostedEmail {
			return out, apperr.Invalid("invalid_recovery_email", "Enter a personal email address outside the workspace.")
		}
	}
	hash, err := auth.HashPassword(in.Owner.Password)
	if err != nil {
		return out, err
	}

	var t dbgen.Tenant
	ownerID := uuid.Must(uuid.NewV7())
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		if err := q.LockSubdomains(ctx); err != nil {
			return err
		}
		tenantID := uuid.Must(uuid.NewV7())
		taken, err := q.SubdomainTaken(ctx, dbgen.SubdomainTakenParams{Subdomain: sub, ID: tenantID})
		if err != nil {
			return err
		}
		if taken {
			return errSubdomainTaken
		}
		t, err = q.CreateHostedTenant(ctx, dbgen.CreateHostedTenantParams{
			ID: tenantID, Name: name, Plan: in.Plan, QuotaUsers: in.QuotaUsers,
			QuotaStorageBytes: in.QuotaStorageBytes, DailySendLimit: in.DailySendLimit,
			BillingStatus: in.BillingStatus, TrialEndsAt: in.TrialEndsAt, HostedSubdomain: &sub, TeamSize: teamSize,
		})
		if err != nil {
			return err
		}
		if _, err := q.CreateUser(ctx, dbgen.CreateUserParams{
			ID: ownerID, TenantID: t.ID, Email: email,
			DisplayName: strings.TrimSpace(in.Owner.DisplayName), Role: auth.RoleOwner, PasswordHash: hash,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{TenantID: t.ID, Action: audit.TenantSetup, Target: name, IP: op.IP,
			Detail: map[string]any{"operator": op.Name}})
	})
	switch {
	case apperr.IsUniqueViolation(err, "tenants_hosted_subdomain_key"):
		return out, errSubdomainTaken
	case apperr.IsUniqueViolation(err, "users_email_key"):
		return out, apperr.Conflict("email_taken", "That email address is already in use.")
	case err != nil:
		return out, err
	}

	// The rest runs as the owner; if any of it fails, the workspace goes.
	owner := &auth.Identity{TenantID: t.ID, UserID: ownerID, Email: email, Role: auth.RoleOwner, TenantName: name}
	meta := auth.Meta{IP: op.IP}
	err = func() error {
		var err error
		if in.Relay == nil {
			// Before the domain, whose first check asks the relay.
			if _, err = s.relays.AttachPlatform(ctx, t.ID); err != nil {
				return err
			}
		}
		if custom == "" {
			if out.Domain, err = s.domains.AddHosted(ctx, t.ID, domainName); err != nil {
				return err
			}
		} else {
			d, err := s.domains.Add(ctx, owner, custom, meta)
			if err != nil {
				return err
			}
			out.CustomDomain = &d
		}
		_, err = s.dir.CreateMailbox(ctx, owner, directory.CreateMailboxInput{
			Address: email, DisplayName: strings.TrimSpace(in.Owner.DisplayName), Type: directory.TypePersonal, UserID: &ownerID,
		}, meta)
		if err != nil {
			return err
		}
		if in.Relay != nil {
			if _, err = s.relays.Create(ctx, owner, *in.Relay, meta); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		if derr := s.store.System(ctx, func(q *dbgen.Queries) error { return q.DeleteTenant(ctx, t.ID) }); derr != nil {
			s.logger.ErrorContext(ctx, "control: undo provisioning", "tenant_id", t.ID, "error", derr)
		}
		return Provisioned{}, err
	}
	out.Tenant, out.OwnerID, out.OwnerEmail, out.Host = view(t), ownerID, email, domainName
	if recoveryEmail != "" && s.recovery != nil {
		// The workspace exists either way; the owner can set it again later.
		sent, err := s.recovery.SetAtSignUp(ctx, t.ID, ownerID, recoveryEmail)
		if err != nil {
			s.logger.WarnContext(ctx, "control: recovery address", "tenant_id", t.ID, "error", err)
		}
		out.RecoverySent = sent
	}
	if in.SignIn && s.links != nil {
		// Without one the owner signs in with their password.
		token, err := s.links.CreateSignInLink(ctx, t.ID, ownerID)
		if err != nil {
			s.logger.WarnContext(ctx, "control: sign-in link", "tenant_id", t.ID, "error", err)
		} else {
			out.SignInPath = SignInLinkPath + "?" + url.Values{"token": {token}}.Encode()
		}
	}
	s.logger.InfoContext(ctx, "control: workspace provisioned", "tenant_id", t.ID, "operator", op.Name)
	return out, nil
}

// ListInput filters the list of workspaces.
type ListInput struct {
	Query  string
	Status string
	Limit  int
	Offset int
}

// List returns workspaces, newest first, with their usage.
func (s *Service) List(ctx context.Context, in ListInput) ([]Tenant, error) {
	if in.Limit <= 0 || in.Limit > 200 {
		in.Limit = 50
	}
	out := []Tenant{}
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		rows, err := q.ListTenantsPage(ctx, dbgen.ListTenantsPageParams{
			Query: strings.TrimSpace(in.Query), Status: in.Status, Lim: int32(in.Limit), Off: int32(max(in.Offset, 0)),
		})
		if err != nil {
			return err
		}
		for _, t := range rows {
			u, err := q.TenantUsage(ctx, t.ID)
			if err != nil {
				return err
			}
			v := view(t)
			v.Usage = usageOf(u)
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

// Get returns one workspace with its usage.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Tenant, error) {
	var out Tenant
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id)
		if err != nil {
			return apperr.From(err)
		}
		u, err := q.TenantUsage(ctx, id)
		if err != nil {
			return err
		}
		out = view(t)
		out.Usage = usageOf(u)
		return nil
	})
	return out, err
}

// change applies fn to a workspace and records it in the workspace's own
// audit log, where its admins see it.
func (s *Service) change(ctx context.Context, id uuid.UUID, op Operator, action string, detail map[string]any,
	fn func(q *dbgen.Queries, t dbgen.Tenant) (dbgen.Tenant, error)) (Tenant, error) {
	var out Tenant
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id)
		if err != nil {
			return apperr.From(err)
		}
		if t, err = fn(q, t); err != nil {
			return err
		}
		if detail == nil {
			detail = map[string]any{}
		}
		detail["operator"] = op.Name
		if err := audit.Record(ctx, q, audit.Entry{TenantID: id, Action: action, Detail: detail, IP: op.IP}); err != nil {
			return err
		}
		out = view(t)
		return nil
	})
	return out, err
}

// SetPlan changes a workspace's plan and limits.
func (s *Service) SetPlan(ctx context.Context, id uuid.UUID, in PlanInput, op Operator) (Tenant, error) {
	if err := in.check(); err != nil {
		return Tenant{}, err
	}
	return s.change(ctx, id, op, audit.OperatorPlan, map[string]any{"plan": in.Plan},
		func(q *dbgen.Queries, _ dbgen.Tenant) (dbgen.Tenant, error) {
			return q.UpdateTenantPlan(ctx, dbgen.UpdateTenantPlanParams{ID: id, Plan: in.Plan, QuotaUsers: in.QuotaUsers,
				QuotaStorageBytes: in.QuotaStorageBytes, DailySendLimit: in.DailySendLimit})
		})
}

// StatusInput changes a workspace's status.
type StatusInput struct {
	// Status is active, read_only (readable, nothing can change) or
	// suspended (nobody can sign in; mail is still received).
	Status string `json:"status"`
}

// SetStatus suspends a workspace, makes it read-only, or makes it active.
func (s *Service) SetStatus(ctx context.Context, id uuid.UUID, in StatusInput, op Operator) (Tenant, error) {
	if in.Status != auth.TenantActive && in.Status != auth.TenantReadOnly && in.Status != auth.TenantSuspended {
		return Tenant{}, apperr.Invalid("invalid_status", "Status must be active, read_only or suspended.")
	}
	reason := ReasonOperator
	if in.Status == auth.TenantActive {
		reason = ""
	}
	return s.change(ctx, id, op, audit.OperatorStatus, map[string]any{"status": in.Status},
		func(q *dbgen.Queries, cur dbgen.Tenant) (dbgen.Tenant, error) {
			if cur.Status == auth.TenantDeleted {
				return cur, ErrDeleted
			}
			t, err := q.SetTenantStatus(ctx, dbgen.SetTenantStatusParams{ID: id, Status: in.Status, StatusReason: reason})
			if err == nil && in.Status == auth.TenantSuspended {
				err = q.DeleteTenantSessions(ctx, id)
			}
			return t, err
		})
}

// BillingInput is the subscription's state as the billing system reports it.
type BillingInput struct {
	// Status is trialing, active (paid), past_due (a payment failed) or
	// canceled.
	Status      string     `json:"status"`
	TrialEndsAt *time.Time `json:"trial_ends_at"`
}

// SetBilling records the subscription's state. Unpaid workspaces become
// read-only after UnpaidGrace (see EnforceBilling); paying makes a
// workspace that was read-only for that reason active again.
func (s *Service) SetBilling(ctx context.Context, id uuid.UUID, in BillingInput, op Operator) (Tenant, error) {
	switch in.Status {
	case "trialing":
		if in.TrialEndsAt == nil {
			return Tenant{}, apperr.Invalid("trial_end_required", "Give trial_ends_at for a workspace on a trial.")
		}
	case "active", "past_due", "canceled":
	default:
		return Tenant{}, apperr.Invalid("invalid_billing_status", "Status must be trialing, active, past_due or canceled.")
	}
	return s.change(ctx, id, op, audit.OperatorBilling, map[string]any{"billing_status": in.Status},
		func(q *dbgen.Queries, _ dbgen.Tenant) (dbgen.Tenant, error) {
			t, err := q.SetTenantBilling(ctx, dbgen.SetTenantBillingParams{ID: id, BillingStatus: in.Status, TrialEndsAt: in.TrialEndsAt})
			if err != nil {
				return t, err
			}
			if (in.Status == "active" || in.Status == "trialing") && t.Status == auth.TenantReadOnly && t.StatusReason == ReasonUnpaid {
				return q.SetTenantStatus(ctx, dbgen.SetTenantStatusParams{ID: id, Status: auth.TenantActive})
			}
			return t, nil
		})
}

// SetSending pauses or resumes a workspace's sending.
func (s *Service) SetSending(ctx context.Context, id uuid.UUID, pause bool, op Operator) (Tenant, error) {
	action := audit.SendingResumed
	if pause {
		action = audit.SendingPaused
	}
	return s.change(ctx, id, op, action, map[string]any{"reason": ReasonOperator},
		func(q *dbgen.Queries, t dbgen.Tenant) (dbgen.Tenant, error) {
			var err error
			if pause {
				_, err = q.PauseSending(ctx, dbgen.PauseSendingParams{ID: id, Reason: ReasonOperator})
			} else {
				_, err = q.ResumeSending(ctx, id)
			}
			if err != nil {
				return t, err
			}
			return q.GetTenant(ctx, id)
		})
}

// EnforceBilling makes workspaces unpaid for longer than UnpaidGrace
// read-only; it returns how many changed.
func (s *Service) EnforceBilling(ctx context.Context) (int, error) {
	var ids []uuid.UUID
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		before := s.now().Add(-UnpaidGrace)
		ids, err = q.TenantsUnpaidSince(ctx, &before)
		return err
	}); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		_, err := s.change(ctx, id, System, audit.OperatorStatus, map[string]any{"status": auth.TenantReadOnly, "reason": ReasonUnpaid},
			func(q *dbgen.Queries, t dbgen.Tenant) (dbgen.Tenant, error) {
				if t.Status != auth.TenantActive {
					return t, nil
				}
				return q.SetTenantStatus(ctx, dbgen.SetTenantStatusParams{ID: id, Status: auth.TenantReadOnly, StatusReason: ReasonUnpaid})
			})
		if err != nil {
			return n, err
		}
		if err := s.Record(ctx, System, "tenant.read_only_unpaid", &id, nil); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Action is one entry of the operators' log.
type Action struct {
	ID        uuid.UUID       `json:"id"`
	Operator  string          `json:"operator"`
	Action    string          `json:"action"`
	TenantID  *uuid.UUID      `json:"tenant_id"`
	Detail    json.RawMessage `json:"detail"`
	IP        string          `json:"ip"`
	CreatedAt time.Time       `json:"created_at"`
}

// Record writes an entry to the operators' log. Detail must never hold
// secrets.
func (s *Service) Record(ctx context.Context, op Operator, action string, tenantID *uuid.UUID, detail map[string]any) error {
	b := []byte("{}")
	if len(detail) > 0 {
		var err error
		if b, err = json.Marshal(detail); err != nil {
			return err
		}
	}
	return s.store.System(ctx, func(q *dbgen.Queries) error {
		return q.RecordOperatorAction(ctx, dbgen.RecordOperatorActionParams{
			ID: uuid.Must(uuid.NewV7()), Operator: op.Name, Action: action, TenantID: tenantID, Detail: b, Ip: op.IP,
		})
	})
}

// Actions returns the operators' log, newest first, for one workspace or
// all.
func (s *Service) Actions(ctx context.Context, tenantID *uuid.UUID, limit int) ([]Action, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := []Action{}
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		rows, err := q.ListOperatorActions(ctx, dbgen.ListOperatorActionsParams{TenantID: tenantID, Lim: int32(limit)})
		for _, r := range rows {
			out = append(out, Action{ID: r.ID, Operator: r.Operator, Action: r.Action, TenantID: r.TenantID, Detail: r.Detail, IP: r.Ip, CreatedAt: r.CreatedAt})
		}
		return err
	})
	return out, err
}

// useNonce records a request's nonce; false means it was seen before.
func (s *Service) useNonce(ctx context.Context, nonce string) (bool, error) {
	var n int64
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		n, err = q.UseControlNonce(ctx, nonce)
		return err
	})
	return n == 1, err
}

type billingArgs struct{}

func (billingArgs) Kind() string { return "control.billing" }

type billingWorker struct {
	river.WorkerDefaults[billingArgs]
	svc *Service
}

func (w *billingWorker) Work(ctx context.Context, _ *river.Job[billingArgs]) error {
	n, err := w.svc.EnforceBilling(ctx)
	if n > 0 {
		w.svc.logger.InfoContext(ctx, "control: unpaid workspaces made read-only", "count", n)
	}
	if err != nil {
		return err
	}
	if n, err = w.svc.Purge(ctx); n > 0 {
		w.svc.logger.InfoContext(ctx, "control: deleted workspaces purged", "count", n)
	}
	if err != nil {
		return err
	}
	return w.svc.store.System(ctx, func(q *dbgen.Queries) error {
		return q.PurgeControlNonces(ctx, w.svc.now().Add(-2*SignatureWindow))
	})
}

// Register adds the hourly billing job's worker.
func (s *Service) Register(w *river.Workers) { river.AddWorker(w, &billingWorker{svc: s}) }

// Periodic is the hourly job that enforces billing and forgets old nonces.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return billingArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Delete deletes a workspace as its owner would: nobody can sign in, mail
// to it is refused, and it is purged after tenant.PurgeAfter unless
// restored.
func (s *Service) Delete(ctx context.Context, id uuid.UUID, op Operator) (Tenant, error) {
	return s.change(ctx, id, op, audit.WorkspaceDelete, nil, func(q *dbgen.Queries, cur dbgen.Tenant) (dbgen.Tenant, error) {
		if cur.Status == auth.TenantDeleted {
			return cur, nil
		}
		t, err := q.MarkTenantDeleted(ctx, dbgen.MarkTenantDeletedParams{ID: id, Reason: ReasonOperator})
		if err == nil {
			err = q.DeleteTenantSessions(ctx, id)
		}
		return t, err
	})
}

// Restore brings back a deleted workspace that has not been purged yet.
func (s *Service) Restore(ctx context.Context, id uuid.UUID, op Operator) (Tenant, error) {
	return s.change(ctx, id, op, audit.WorkspaceRestore, nil, func(q *dbgen.Queries, cur dbgen.Tenant) (dbgen.Tenant, error) {
		if cur.Status != auth.TenantDeleted {
			return cur, apperr.Conflict("not_deleted", "The workspace is not deleted.")
		}
		return q.RestoreTenant(ctx, id)
	})
}

// Purge removes, with everything they stored, workspaces deleted longer
// ago than tenant.PurgeAfter; it returns how many.
func (s *Service) Purge(ctx context.Context) (int, error) {
	var ids []uuid.UUID
	before := s.now().Add(-tenant.PurgeAfter)
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		ids, err = q.TenantsToPurge(ctx, &before)
		return err
	}); err != nil {
		return 0, err
	}
	for i, id := range ids {
		if err := s.purge(ctx, id); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

func (s *Service) purge(ctx context.Context, id uuid.UUID) error {
	var keys []string
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		keys, err = q.TenantStorageKeys(ctx, id)
		return err
	}); err != nil {
		return err
	}
	// Objects first: if this stops part-way, the next run finds the rest.
	for _, k := range keys {
		if err := s.blobs.Delete(ctx, k); err != nil {
			return err
		}
	}
	s.domains.Unregister(ctx, id)
	if err := s.store.System(ctx, func(q *dbgen.Queries) error { return q.DeleteTenant(ctx, id) }); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "control: workspace purged", "tenant_id", id, "objects", len(keys))
	return s.Record(ctx, System, "tenant.purged", &id, map[string]any{"objects": len(keys)})
}
