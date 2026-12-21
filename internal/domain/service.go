package domain

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/mailapps"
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
	relays   RelayDomains
	// hosted is the domain whose subdomains the hosted service hands out
	// (acme.mailsail.app); those are verified by the service, not checked.
	hosted string
	// hostedReceiveOnly: free subdomains cannot send.
	hostedReceiveOnly bool
	// cf is the Cloudflare OAuth client for one-step DNS setup; nil when
	// none is configured.
	cf *Cloudflare
	// events hears about newly verified domains (webhooks).
	events events.Sink
	// webHost serves the domains' MTA-STS policies ("" leaves MTA-STS out).
	webHost string
	// spfInclude replaces the relay's own name in SPF records.
	spfInclude string
	// mailApps is how mail apps reach this server, for their records.
	mailApps mailapps.Settings
}

// SetEvents reports domains as they become verified (webhooks).
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

// SetHostedDomain names the domain whose subdomains the hosted service hands
// out to workspaces. Its own wildcard records cover them, so they are never
// checked or marked failing, and the domain list marks them hosted.
func (s *Service) SetHostedDomain(name string) { s.hosted = strings.ToLower(name) }

// SetHostedReceiveOnly says that free subdomains only receive mail.
func (s *Service) SetHostedReceiveOnly() { s.hostedReceiveOnly = true }

func (s *Service) isHosted(name string) bool {
	return s.hosted != "" && strings.HasSuffix(strings.ToLower(name), "."+s.hosted)
}

// RelayDomains asks a sending relay about a domain (the relay package).
type RelayDomains interface {
	RelayDomain(ctx context.Context, p dbgen.SenderProvider, name string) (*provider.DomainStatus, error)
	RegisterDomain(ctx context.Context, p dbgen.SenderProvider, name, selector string, pkcs8Key []byte) (*provider.DomainStatus, bool, error)
	RemoveDomain(ctx context.Context, p dbgen.SenderProvider, name string) error
}

// SetSPFInclude makes domains' SPF records include name in place of the
// relay's own (see Sending.Include).
func (s *Service) SetSPFInclude(name string) { s.spfInclude = strings.ToLower(name) }

// SetRelays lets domain checks ask the sending relay about its own records.
func (s *Service) SetRelays(r RelayDomains) { s.relays = r }

// RelayStatus is what the sending relay last said about the domain.
type RelayStatus struct {
	ProviderID uuid.UUID               `json:"provider_id"`
	Kind       string                  `json:"kind"`
	Verified   bool                    `json:"verified"`
	Records    []provider.DomainRecord `json:"records"`
	CheckedAt  time.Time               `json:"checked_at"`
	// Registered is true when this server added the domain to the relay
	// (SES), so deleting the domain removes it there too.
	Registered bool `json:"registered,omitempty"`
}

// storedRelayStatus is the stored relay status if it is about snd's relay.
func storedRelayStatus(d dbgen.Domain, snd Sending) *RelayStatus {
	var rs RelayStatus
	if len(d.RelayStatus) == 0 || json.Unmarshal(d.RelayStatus, &rs) != nil || rs.ProviderID != snd.ProviderID {
		return nil
	}
	return &rs
}

// sendingOf returns the workspace's default sending relay.
func (s *Service) sendingOf(ctx context.Context, q *dbgen.Queries) (Sending, *dbgen.SenderProvider, error) {
	p, err := q.DefaultSender(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.noRelay(), nil, nil
	}
	if err != nil {
		return Sending{}, nil, err
	}
	return Sending{ProviderID: p.ID, Kind: p.Kind, Include: s.spfInclude}, &p, nil
}

func (s *Service) noRelay() Sending { return Sending{Include: s.spfInclude} }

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
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	VerifiedAt    *time.Time `json:"verified_at"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	CreatedAt     time.Time  `json:"created_at"`
	Receiving     bool       `json:"receiving"`
	Sending       bool       `json:"sending"`
	// Verifying is true while a new domain's required records are all in
	// place and only the sending relay has yet to verify it.
	Verifying bool         `json:"verifying"`
	Records   []RecordView `json:"records"`
	// SendingRelay is the kind of the workspace's sending relay ("" if none).
	SendingRelay string `json:"sending_relay"`
	// Relay is what a relay that signs with its own key (Resend, Postmark)
	// last said about the domain; nil when it has not been asked or keeps
	// no such list.
	Relay *RelayStatus `json:"relay"`
	// MailElsewhere lists the mail servers the domain's MX records point at
	// when they are not this server: the domain already receives mail
	// there, and changing the MX moves all new mail here.
	MailElsewhere []string `json:"mail_elsewhere"`
	// Hosted is true for the free subdomain the hosted service gave the
	// workspace: it needs no DNS from the workspace and is not listed.
	Hosted bool `json:"hosted"`
	// Reporting are the optional records for deliverability reports:
	// MTA-STS and TLS-RPT. They never affect the domain's status.
	Reporting []RecordView `json:"reporting"`
	// MailApps are the optional records that let mail apps set
	// themselves up (SRV, autoconfig, autodiscover); empty while IMAP is
	// off. They never affect the domain's status.
	MailApps []RecordView `json:"mail_apps"`
	// MTASTSMode is the mode of the policy served for the domain.
	MTASTSMode string `json:"mta_sts_mode"`
	// AliasOf is the domain this one is an alias of: mail to an address
	// here with no mailbox or alias of its own goes to the same address
	// there. Nil for a domain of its own.
	AliasOf *uuid.UUID `json:"alias_of"`
	// DNSHost names the service hosting the domain's DNS when Mailsail can
	// add the records there for the admin ("cloudflare"); only on a
	// single domain's view.
	DNSHost string `json:"dns_host,omitempty"`
}

func (s *Service) view(d dbgen.Domain, checks []dbgen.DomainDnsCheck, snd Sending) View {
	byType := map[string]dbgen.DomainDnsCheck{}
	for _, c := range checks {
		byType[c.RecordType] = c
	}
	v := View{
		Hosted: s.isHosted(d.Name),
		ID:     d.ID, Name: d.Name, Status: d.Status, VerifiedAt: d.VerifiedAt,
		LastCheckedAt: d.LastCheckedAt, CreatedAt: d.CreatedAt, SendingRelay: snd.Kind,
		MTASTSMode: d.MtaStsMode, Reporting: []RecordView{}, MailApps: []RecordView{}, AliasOf: d.AliasOf,
	}
	// A status from an earlier relay says nothing about this one.
	rs := storedRelayStatus(d, snd)
	if !snd.OwnDKIM() {
		v.Relay = rs
	}
	if s.hosted != "" {
		// The hosted service's relay is its own business.
		v.SendingRelay = ""
	}
	pass := map[string]bool{}
	for _, rec := range s.allRecords(d, snd) {
		rv := RecordView{Record: rec, Status: StatusMissing}
		// A check made against another relay's expectation is stale.
		if c, ok := byType[rec.Type]; ok && c.Expected == rec.Expected {
			checkedAt := c.CheckedAt
			rv.Status, rv.Observed, rv.CheckedAt = c.Status, c.Observed, &checkedAt
		}
		if isReporting(rec.Type) {
			v.Reporting = append(v.Reporting, rv)
			continue
		}
		if isMailApp(rec.Type) {
			v.MailApps = append(v.MailApps, rv)
			continue
		}
		pass[rec.Type] = rv.Status == StatusPass
		v.Records = append(v.Records, rv)
	}
	v.Receiving = pass[TypeMX]
	v.MailElsewhere = []string{}
	for _, rv := range v.Records {
		if rv.Type == TypeMX && rv.Status == StatusMismatch {
			v.MailElsewhere = elsewhere(rv.Observed, s.mailHost)
		}
	}
	v.Sending = pass[TypeSPF] && (pass[TypeDKIM] || !snd.OwnDKIM()) && (v.Relay == nil || v.Relay.Verified)
	if snd.Registers() && rs != nil && !rs.Verified && !v.Hosted {
		// Registered with the relay, which has not verified it yet.
		v.Sending = false
		v.Verifying = v.Status == Pending && !recordsMissing(v)
	}
	if v.Hosted && s.hostedReceiveOnly {
		v.Sending = false
	}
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
	return s.view(d, nil, s.noRelay()), nil
}

// List returns the workspace's domains with their record status.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]View, error) {
	out := []View{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		domains, err := q.ListDomains(ctx)
		if err != nil {
			return err
		}
		snd, _, err := s.sendingOf(ctx, q)
		if err != nil {
			return err
		}
		for _, d := range domains {
			if d.AliasOf != nil && s.isHosted(d.Name) {
				continue // the workspace's address before its last change
			}
			checks, err := q.ListDomainDNSChecks(ctx, d.ID)
			if err != nil {
				return err
			}
			out = append(out, s.view(d, checks, snd))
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
		snd, _, err := s.sendingOf(ctx, q)
		if err != nil {
			return err
		}
		checks, err := q.ListDomainDNSChecks(ctx, d.ID)
		v = s.view(d, checks, snd)
		return err
	})
	if err == nil {
		s.setDNSHost(ctx, &v)
	}
	return v, err
}

// CheckNow is Check for an admin looking at the domain's page, with what
// Get adds for it.
func (s *Service) CheckNow(ctx context.Context, id *auth.Identity, domainID uuid.UUID) (View, error) {
	v, err := s.Check(ctx, id.TenantID, domainID)
	if err == nil {
		s.setDNSHost(ctx, &v)
	}
	return v, err
}

// setDNSHost fills in DNSHost while any record is still to be set. The
// status alone does not tell: a domain stays active when a new relay
// changes the records it should have, until the next check.
func (s *Service) setDNSHost(ctx context.Context, v *View) {
	if s.cf != nil && !v.Hosted && (v.Status != Active || recordsMissing(*v) || reportingMissing(*v)) {
		v.DNSHost = s.dnsHost(ctx, v.Name)
	}
}

// Delete removes a domain that no mailbox uses any more.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, domainID uuid.UUID, m auth.Meta) error {
	var (
		d     dbgen.Domain
		relay *dbgen.SenderProvider
		snd   Sending
	)
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		d, err = q.GetDomainForUpdate(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		if snd, relay, err = s.sendingOf(ctx, q); err != nil {
			return err
		}
		n, err := q.CountDomainMailboxes(ctx, d.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("domain_has_mailboxes", "Delete this domain's mailboxes and groups first.")
		}
		if _, err := q.DeleteDomain(ctx, d.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DomainDelete, Target: d.Name, IP: m.IP,
		})
	})
	if err != nil {
		return err
	}
	s.unregister(ctx, d, snd, relay)
	return nil
}

// unregister takes a domain off the relay this server registered it with.
func (s *Service) unregister(ctx context.Context, d dbgen.Domain, snd Sending, relay *dbgen.SenderProvider) {
	if rs := storedRelayStatus(d, snd); rs != nil && rs.Registered && relay != nil && s.relays != nil {
		if err := s.relays.RemoveDomain(ctx, *relay, d.Name); err != nil {
			s.logger.WarnContext(ctx, "domain delete: remove from the relay", "domain", d.Name, "relay", relay.Kind, "error", err)
		}
	}
}

// Unregister takes all of a workspace's domains off the relay they were
// registered with, before the workspace is erased. Failures are logged.
func (s *Service) Unregister(ctx context.Context, tenantID uuid.UUID) {
	var (
		domains []dbgen.Domain
		relay   *dbgen.SenderProvider
		snd     Sending
	)
	if err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) (err error) {
		if domains, err = q.ListDomains(ctx); err != nil {
			return err
		}
		snd, relay, err = s.sendingOf(ctx, q)
		return err
	}); err != nil {
		s.logger.WarnContext(ctx, "remove a workspace's domains from the relay", "tenant_id", tenantID, "error", err)
		return
	}
	for _, d := range domains {
		s.unregister(ctx, d, snd, relay)
	}
}

// Check looks up the domain's records now, stores the results and updates
// the domain's status.
func (s *Service) Check(ctx context.Context, tenantID, domainID uuid.UUID) (View, error) {
	var (
		d     dbgen.Domain
		snd   Sending
		relay *dbgen.SenderProvider
	)
	if err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) (err error) {
		if d, err = q.GetDomain(ctx, domainID); err != nil {
			return apperr.From(err)
		}
		snd, relay, err = s.sendingOf(ctx, q)
		return err
	}); err != nil {
		return View{}, err
	}
	if s.isHosted(d.Name) {
		// The hosted service's wildcard records cover it: keep it active.
		if err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
			return q.SetDomainStatus(ctx, dbgen.SetDomainStatusParams{ID: d.ID, Status: Active, Verified: true})
		}); err != nil {
			return View{}, err
		}
		d.Status = Active
		return s.view(d, nil, snd), nil
	}

	// DNS lookups and relay calls happen outside any transaction.
	lookupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r := s.checkResolver(lookupCtx, d.Name)
	records := s.allRecords(d, snd)
	results := make([]Result, len(records))
	requiredPass, lookupError := true, false
	for i, rec := range records {
		rr := r
		if rec.Type == TypeMTASTSHost || isMailApp(rec.Type) {
			rr = s.resolver // needs address, CNAME or SRV lookups
		}
		results[i] = CheckRecord(lookupCtx, rr, rec, s.mailHost)
		if rec.Required {
			requiredPass = requiredPass && results[i].Status == StatusPass
			lookupError = lookupError || results[i].Status == StatusError
		}
	}
	// A relay that signs with its own key must have verified the domain
	// before mail from it passes DKIM and DMARC.
	var relayStatus []byte
	if relay != nil && !snd.OwnDKIM() && s.relays != nil {
		st, err := s.relays.RelayDomain(lookupCtx, *relay, d.Name)
		switch {
		case err != nil:
			s.logger.WarnContext(ctx, "domain check: ask the relay", "domain_id", d.ID, "relay", snd.Kind, "error", err)
			requiredPass, lookupError = false, true
			relayStatus = d.RelayStatus
		case st != nil:
			requiredPass = requiredPass && st.Verified
			relayStatus, _ = json.Marshal(RelayStatus{ProviderID: relay.ID, Kind: relay.Kind, Verified: st.Verified, Records: st.Records, CheckedAt: time.Now().UTC()})
		}
	}

	// A relay that sends only for registered domains (SES) gets the domain
	// with its DKIM key once the key's record is published, and verifies
	// it against that record.
	if relay != nil && snd.Registers() && s.relays != nil && !s.isHosted(d.Name) {
		relayStatus = d.RelayStatus
		prev := storedRelayStatus(d, snd)
		if dkimPublished(records, results) {
			st, created, err := s.register(lookupCtx, d, *relay)
			switch {
			case errors.Is(err, provider.ErrNoDomainAccess):
				// Its credentials cannot manage domains: they are set up at
				// the relay by hand, and Mailsail cannot tell.
				relayStatus = nil
			case err != nil:
				s.logger.WarnContext(ctx, "domain check: register with the relay", "domain_id", d.ID, "relay", snd.Kind, "error", err)
				if d.VerifiedAt == nil {
					requiredPass, lookupError = false, true
				}
			case st != nil:
				relayStatus, _ = json.Marshal(RelayStatus{
					ProviderID: relay.ID, Kind: relay.Kind, Verified: st.Verified, Records: st.Records,
					CheckedAt: time.Now().UTC(), Registered: created || (prev != nil && prev.Registered),
				})
				// A new domain waits for the relay; one already in use keeps
				// receiving while the relay catches up.
				if d.VerifiedAt == nil {
					requiredPass = requiredPass && st.Verified
				}
			}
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

	var (
		v           View
		newVerified bool
	)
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
		if err := q.SetDomainRelayStatus(ctx, dbgen.SetDomainRelayStatusParams{ID: cur.ID, RelayStatus: relayStatus}); err != nil {
			return err
		}
		if verify && cur.VerifiedAt == nil {
			newVerified = true
			if err := audit.Record(ctx, q, audit.Entry{TenantID: tenantID, Action: audit.DomainVerified, Target: cur.Name}); err != nil {
				return err
			}
		}
		updated, err := q.GetDomain(ctx, cur.ID)
		if err != nil {
			return err
		}
		checks, err := q.ListDomainDNSChecks(ctx, cur.ID)
		v = s.view(updated, checks, snd)
		return err
	})
	if apperr.IsUniqueViolation(err, "domains_verified_name_key") {
		// Lost a race: another workspace verified the same name first.
		return s.getByTenant(ctx, tenantID, domainID)
	}
	if err == nil && newVerified {
		events.Emit(ctx, s.events, tenantID, events.Event{Type: events.DomainVerified, Data: map[string]any{
			"domain_id": v.ID, "name": v.Name, "verified_at": v.VerifiedAt,
		}})
	}
	return v, err
}

// recordsMissing reports whether a required record is not in place.
func recordsMissing(v View) bool {
	for _, r := range v.Records {
		if r.Required && r.Status != StatusPass {
			return true
		}
	}
	return false
}

// reportingMissing reports whether an optional reporting record is not in
// place yet, which one-step DNS setup could add.
func reportingMissing(v View) bool {
	for _, r := range v.Reporting {
		if r.Status != StatusPass {
			return true
		}
	}
	return false
}

// register hands the domain and its DKIM key to the relay.
func (s *Service) register(ctx context.Context, d dbgen.Domain, relay dbgen.SenderProvider) (*provider.DomainStatus, bool, error) {
	key, err := s.box.Open(d.DkimPrivateKeyEnc, "dkim:"+d.ID.String())
	if err != nil {
		return nil, false, err
	}
	return s.relays.RegisterDomain(ctx, relay, d.Name, d.DkimSelector, key)
}

// dkimPublished reports whether the domain's DKIM record checked out.
func dkimPublished(records []Record, results []Result) bool {
	for i, rec := range records {
		if rec.Type == TypeDKIM {
			return results[i].Status == StatusPass
		}
	}
	return false
}

// allRecords are the domain's records, required and optional, then the
// reporting ones.
func (s *Service) allRecords(d dbgen.Domain, snd Sending) []Record {
	out := append(ExpectedRecords(d.Name, s.mailHost, d.DkimSelector, d.DkimPublicKey, snd), s.reportingRecords(d)...)
	return append(out, s.mailAppRecords(d)...)
}

func (s *Service) getByTenant(ctx context.Context, tenantID, domainID uuid.UUID) (View, error) {
	return s.Get(ctx, &auth.Identity{TenantID: tenantID}, domainID)
}

// CheckDue re-checks every domain whose next check is due: every 5 minutes
// during a domain's first 24 hours, hourly after that, and more often while
// only the relay's verification is missing. It returns how many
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

// AddHosted adds a subdomain of the hosted service's own mail domain to a
// workspace, verified at once: the operator's DNS already points every
// subdomain at this server (wildcard MX and SPF), and publishes the DKIM
// record returned in the view.
func (s *Service) AddHosted(ctx context.Context, tenantID uuid.UUID, name string) (View, error) {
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
	var d dbgen.Domain
	err = s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		d, err = q.CreateDomain(ctx, dbgen.CreateDomainParams{
			ID: domainID, TenantID: tenantID, Name: name, DkimSelector: dkimSelector,
			DkimPrivateKeyEnc: sealed, DkimPublicKey: base64.StdEncoding.EncodeToString(public),
		})
		if err != nil {
			return err
		}
		if err := q.SetDomainStatus(ctx, dbgen.SetDomainStatusParams{ID: d.ID, Status: "active", Verified: true}); err != nil {
			return err
		}
		d, err = q.GetDomain(ctx, d.ID)
		return err
	})
	if apperr.IsUniqueViolation(err) {
		return View{}, apperr.Conflict("domain_in_use", "That domain is already in use.")
	}
	if err != nil {
		return View{}, err
	}
	return s.view(d, nil, s.noRelay()), nil
}

// elsewhere returns the MX hosts in observed (as the check stores them:
// comma-separated) other than mailHost. A null MX (".") accepts no mail,
// so it is left out.
func elsewhere(observed, mailHost string) []string {
	out := []string{}
	for _, h := range strings.Split(observed, ",") {
		h = strings.TrimSpace(h)
		if h != "" && h != "." && !strings.EqualFold(h, mailHost) {
			out = append(out, h)
		}
	}
	return out
}
