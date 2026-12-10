package domain

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/idna"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// Domain statuses.
const (
	Pending = "pending" // added, DNS not verified yet
	Active  = "active"  // required records pass; the domain can be used
	Failing = "failing" // was active, but a required record no longer passes
)

const dkimSelector = "ms1"

// Service manages a tenant's domains.
type Service struct {
	store    *db.Store
	box      *secretbox.Box
	resolver Resolver
	mailHost string
	logger   *slog.Logger
	dkimBits int
}

// New creates the service. mailHost is where the domains' MX records must
// point: this server's public mail hostname.
func New(store *db.Store, box *secretbox.Box, resolver Resolver, mailHost string, logger *slog.Logger) *Service {
	return &Service{store: store, box: box, resolver: resolver, mailHost: strings.ToLower(mailHost), logger: logger, dkimBits: 2048}
}

// RecordView is an expected record with the result of its last check.
type RecordView struct {
	Record
	Status    string     `json:"status"`
	Observed  string     `json:"observed"`
	CheckedAt *time.Time `json:"checked_at"`
}

// View is a domain as the API returns it.
type View struct {
	ID            uuid.UUID    `json:"id"`
	Name          string       `json:"name"`
	Status        string       `json:"status"`
	VerifiedAt    *time.Time   `json:"verified_at"`
	LastCheckedAt *time.Time   `json:"last_checked_at"`
	CreatedAt     time.Time    `json:"created_at"`
	Receiving     bool         `json:"receiving"`
	Sending       bool         `json:"sending"`
	Records       []RecordView `json:"records"`
}

func (s *Service) view(d dbgen.Domain, checks []dbgen.DomainDnsCheck) View {
	byType := map[string]dbgen.DomainDnsCheck{}
	for _, c := range checks {
		byType[c.RecordType] = c
	}
	v := View{
		ID: d.ID, Name: d.Name, Status: d.Status, VerifiedAt: d.VerifiedAt,
		LastCheckedAt: d.LastCheckedAt, CreatedAt: d.CreatedAt,
	}
	pass := map[string]bool{}
	for _, rec := range ExpectedRecords(d.Name, s.mailHost, d.DkimSelector, d.DkimPublicKey) {
		rv := RecordView{Record: rec, Status: StatusMissing}
		if c, ok := byType[rec.Type]; ok {
			checkedAt := c.CheckedAt
			rv.Status, rv.Observed, rv.CheckedAt = c.Status, c.Observed, &checkedAt
		}
		pass[rec.Type] = rv.Status == StatusPass
		v.Records = append(v.Records, rv)
	}
	v.Receiving = pass[TypeMX]
	v.Sending = pass[TypeSPF] && pass[TypeDKIM]
	return v
}

// NormalizeName validates a domain name and returns its lower-case ASCII form.
func NormalizeName(name string) (string, error) {
	invalid := apperr.Invalid("invalid_domain", "Enter a domain name such as example.com.")
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	ascii, err := idna.Lookup.ToASCII(name)
	if err != nil {
		return "", invalid
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) > 253 || !strings.Contains(ascii, ".") || net.ParseIP(ascii) != nil {
		return "", invalid
	}
	for _, label := range strings.Split(ascii, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", invalid
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return "", invalid
			}
		}
	}
	return ascii, nil
}

// Add registers a domain for the caller's workspace and generates its DKIM
// key. The domain stays pending until its DNS records check out.
func (s *Service) Add(ctx context.Context, id *auth.Identity, name string, m auth.Meta) (View, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return View{}, err
	}
	key, err := rsa.GenerateKey(rand.Reader, s.dkimBits)
	if err != nil {
		return View{}, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return View{}, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return View{}, err
	}
	domainID := uuid.Must(uuid.NewV7())
	sealed, err := s.box.Seal(private, "dkim:"+domainID.String())
	if err != nil {
		return View{}, err
	}

	// Verified by another workspace already? Then this one can never
	// activate it; say so now rather than leave it pending forever.
	var taken bool
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		taken, err = q.IsDomainVerifiedElsewhere(ctx, dbgen.IsDomainVerifiedElsewhereParams{Name: name, ID: domainID})
		return err
	}); err != nil {
		return View{}, err
	}
	errInUse := apperr.Conflict("domain_in_use", "That domain is already in use.")
	if taken {
		return View{}, errInUse
	}

	var d dbgen.Domain
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err = q.CreateDomain(ctx, dbgen.CreateDomainParams{
			ID: domainID, TenantID: id.TenantID, Name: name, DkimSelector: dkimSelector,
			DkimPrivateKeyEnc: sealed, DkimPublicKey: base64.StdEncoding.EncodeToString(public),
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DomainAdd, Target: name, IP: m.IP,
		})
	})
	if apperr.IsUniqueViolation(err) {
		return View{}, errInUse
	}
	if err != nil {
		return View{}, err
	}
	// First check right away so the UI shows real results, not placeholders.
	if v, err := s.Check(ctx, id.TenantID, d.ID); err == nil {
		return v, nil
	}
	return s.view(d, nil), nil
}

// List returns the workspace's domains with their record status.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]View, error) {
	out := []View{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		domains, err := q.ListDomains(ctx)
		if err != nil {
			return err
		}
		for _, d := range domains {
			checks, err := q.ListDomainDNSChecks(ctx, d.ID)
			if err != nil {
				return err
			}
			out = append(out, s.view(d, checks))
		}
		return nil
	})
	return out, err
}

// Get returns one domain.
func (s *Service) Get(ctx context.Context, id *auth.Identity, domainID uuid.UUID) (View, error) {
	var v View
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err := q.GetDomain(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		checks, err := q.ListDomainDNSChecks(ctx, d.ID)
		v = s.view(d, checks)
		return err
	})
	return v, err
}

// Delete removes a domain that no mailbox uses any more.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, domainID uuid.UUID, m auth.Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err := q.GetDomainForUpdate(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		n, err := q.CountDomainMailboxes(ctx, d.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("domain_has_mailboxes", "Delete this domain's mailboxes first.")
		}
		if _, err := q.DeleteDomain(ctx, d.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DomainDelete, Target: d.Name, IP: m.IP,
		})
	})
}

// Check looks up the domain's records now, stores the results and updates
// the domain's status.
func (s *Service) Check(ctx context.Context, tenantID, domainID uuid.UUID) (View, error) {
	var d dbgen.Domain
	if err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) (err error) {
		d, err = q.GetDomain(ctx, domainID)
		return apperr.From(err)
	}); err != nil {
		return View{}, err
	}

	// DNS lookups happen outside any transaction.
	lookupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	records := ExpectedRecords(d.Name, s.mailHost, d.DkimSelector, d.DkimPublicKey)
	results := make([]Result, len(records))
	requiredPass, lookupError := true, false
	for i, rec := range records {
		results[i] = CheckRecord(lookupCtx, s.resolver, rec, s.mailHost)
		if rec.Required {
			requiredPass = requiredPass && results[i].Status == StatusPass
			lookupError = lookupError || results[i].Status == StatusError
		}
	}

	var elsewhere bool
	if requiredPass {
		if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
			elsewhere, err = q.IsDomainVerifiedElsewhere(ctx, dbgen.IsDomainVerifiedElsewhereParams{Name: d.Name, ID: d.ID})
			return err
		}); err != nil {
			return View{}, err
		}
	}

	var v View
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		cur, err := q.GetDomainForUpdate(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		for i, rec := range records {
			if err := q.UpsertDomainDNSCheck(ctx, dbgen.UpsertDomainDNSCheckParams{
				DomainID: cur.ID, TenantID: tenantID, RecordType: rec.Type, Host: rec.Host,
				Expected: rec.Expected, Observed: truncate(results[i].Observed, 2000),
				Ok: results[i].Status == StatusPass, Status: results[i].Status,
			}); err != nil {
				return err
			}
		}
		status, verify := cur.Status, false
		switch {
		case requiredPass && !elsewhere:
			status, verify = Active, true
		case lookupError:
			// A resolver hiccup is not evidence the records are wrong.
		case cur.VerifiedAt != nil:
			status = Failing
		default:
			status = Pending
		}
		if err := q.SetDomainStatus(ctx, dbgen.SetDomainStatusParams{ID: cur.ID, Status: status, Verified: verify}); err != nil {
			return err
		}
		if verify && cur.VerifiedAt == nil {
			if err := audit.Record(ctx, q, audit.Entry{TenantID: tenantID, Action: audit.DomainVerified, Target: cur.Name}); err != nil {
				return err
			}
		}
		updated, err := q.GetDomain(ctx, cur.ID)
		if err != nil {
			return err
		}
		checks, err := q.ListDomainDNSChecks(ctx, cur.ID)
		v = s.view(updated, checks)
		return err
	})
	if apperr.IsUniqueViolation(err, "domains_verified_name_key") {
		// Lost a race: another workspace verified the same name first.
		return s.getByTenant(ctx, tenantID, domainID)
	}
	return v, err
}

func (s *Service) getByTenant(ctx context.Context, tenantID, domainID uuid.UUID) (View, error) {
	return s.Get(ctx, &auth.Identity{TenantID: tenantID}, domainID)
}

// CheckDue re-checks every domain whose next check is due: every 5 minutes
// during a domain's first 24 hours, hourly after that. It returns how many
// were checked.
func (s *Service) CheckDue(ctx context.Context) (int, error) {
	var due []dbgen.ListDomainsDueForCheckRow
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		due, err = q.ListDomainsDueForCheck(ctx, 100)
		return err
	}); err != nil {
		return 0, err
	}
	for _, d := range due {
		if _, err := s.Check(ctx, d.TenantID, d.ID); err != nil {
			s.logger.WarnContext(ctx, "domain check failed", "domain_id", d.ID, "error", err)
		}
	}
	return len(due), nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// SetDKIMKeyBits overrides the DKIM key size. For tests, where generating
// 2048-bit keys repeatedly is slow.
func (s *Service) SetDKIMKeyBits(bits int) { s.dkimBits = bits }
