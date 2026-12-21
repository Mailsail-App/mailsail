// Package policy keeps a workspace's security policies: two-step sign-in
// for everyone, whether files may be shared by public link, whether people
// may delegate their mailbox, and rules that stop outgoing mail carrying
// sensitive content (data loss prevention).
package policy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Detectors a content rule can use.
const (
	DetectCreditCard = "credit_card" // card numbers that pass the Luhn check
	DetectCNID       = "cn_id"       // Chinese resident ID numbers with a valid check digit
	DetectUSSSN      = "us_ssn"      // US social security numbers
	DetectKeyword    = "keyword"     // any of the comma-separated words, ignoring case
	DetectRegex      = "regex"       // a regular expression (RE2)
)

// Scopes of a content rule.
const (
	ScopeExternal = "external" // only mail with a recipient outside the workspace
	ScopeAll      = "all"
)

// Limits on content rules.
const (
	MaxRules   = 50
	maxPattern = 500
)

// Rule stops a message whose subject, text or attachment names match.
type Rule struct {
	Name     string `json:"name"`
	Detector string `json:"detector"`
	// Pattern is the words (keyword) or expression (regex).
	Pattern string `json:"pattern,omitempty"`
	// Scope is "external" (the default) or "all".
	Scope string `json:"scope"`
}

// Policies are a workspace's security policies.
type Policies struct {
	// Require2FA makes everyone turn on two-step sign-in or add a passkey
	// before they can use the workspace (people who sign in through the
	// identity provider have theirs there).
	Require2FA bool `json:"require_2fa"`
	// ExternalLinks lets people share files by public link.
	ExternalLinks bool `json:"external_links"`
	// Delegation lets people give others access to their mailbox.
	Delegation bool `json:"delegation"`
	// Rules stop outgoing mail with sensitive content.
	Rules     []Rule     `json:"dlp_rules"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// Defaults apply to a workspace that has set nothing.
func Defaults() Policies { return Policies{ExternalLinks: true, Delegation: true, Rules: []Rule{}} }

type compiled struct {
	Policies
	matchers []func(string) bool
	at       time.Time
}

// Service reads and changes policies.
type Service struct {
	store *db.Store
	now   func() time.Time
	mu    sync.Mutex
	cache map[uuid.UUID]*compiled
	// ssoRequired tells whether a workspace signs its people in only
	// through its identity provider; nil means never.
	ssoRequired func(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// SetSSOPolicy tells the service which workspaces sign people in only
// through their identity provider, whose own two-step sign-in then counts
// for the app passwords and keys people make.
func (s *Service) SetSSOPolicy(f func(ctx context.Context, tenantID uuid.UUID) (bool, error)) {
	s.mu.Lock()
	s.ssoRequired = f
	s.mu.Unlock()
}

// New creates the service.
func New(st *db.Store) *Service {
	return &Service{store: st, now: time.Now, cache: map[uuid.UUID]*compiled{}}
}

// cacheFor is how long a process trusts its copy of a workspace's
// policies; changes made here apply at once.
const cacheFor = 30 * time.Second

var (
	// ErrSecondFactor is returned while someone must set up two-step
	// sign-in before doing anything else.
	ErrSecondFactor = auth.ErrSecondFactor
	// ErrLinksOff is returned for public links where they are not allowed.
	ErrLinksOff = apperr.New(http.StatusForbidden, "links_off", "Your workspace does not allow sharing files by public link.")
)

func (s *Service) load(ctx context.Context, tenantID uuid.UUID) (*compiled, error) {
	s.mu.Lock()
	c := s.cache[tenantID]
	s.mu.Unlock()
	if c != nil && s.now().Sub(c.at) < cacheFor {
		return c, nil
	}
	p := Defaults()
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var raw []byte
		var at time.Time
		err := tx.QueryRow(ctx, `SELECT require_2fa, external_links, delegation, dlp_rules, updated_at FROM security_policies`).
			Scan(&p.Require2FA, &p.ExternalLinks, &p.Delegation, &raw, &at)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p.UpdatedAt = &at
		return json.Unmarshal(raw, &p.Rules)
	})
	if err != nil {
		return nil, err
	}
	c, err = compile(p)
	if err != nil {
		return nil, err
	}
	c.at = s.now()
	s.mu.Lock()
	s.cache[tenantID] = c
	s.mu.Unlock()
	return c, nil
}

func compile(p Policies) (*compiled, error) {
	c := &compiled{Policies: p}
	for _, r := range p.Rules {
		m, err := matcher(r)
		if err != nil {
			return nil, err
		}
		c.matchers = append(c.matchers, m)
	}
	return c, nil
}

// Get returns the workspace's policies.
func (s *Service) Get(ctx context.Context, id *auth.Identity) (Policies, error) {
	c, err := s.load(ctx, id.TenantID)
	if err != nil {
		return Policies{}, err
	}
	return c.Policies, nil
}

// Put replaces the workspace's policies.
func (s *Service) Put(ctx context.Context, id *auth.Identity, in Policies, m auth.Meta) (Policies, error) {
	if len(in.Rules) > MaxRules {
		return Policies{}, apperr.Invalid("too_many_rules", "A workspace can have at most %d content rules.", MaxRules)
	}
	if in.Rules == nil {
		in.Rules = []Rule{}
	}
	for i, r := range in.Rules {
		r.Name = strings.TrimSpace(r.Name)
		r.Pattern = strings.TrimSpace(r.Pattern)
		if r.Scope == "" {
			r.Scope = ScopeExternal
		}
		if r.Name == "" || len([]rune(r.Name)) > 100 {
			return Policies{}, apperr.Invalid("invalid_rule", "Give every content rule a name of up to 100 characters.")
		}
		if r.Scope != ScopeExternal && r.Scope != ScopeAll {
			return Policies{}, apperr.Invalid("invalid_rule", "A content rule applies to external mail or to all mail.")
		}
		if len(r.Pattern) > maxPattern {
			return Policies{}, apperr.Invalid("invalid_rule", "The rule %q is too long.", r.Name)
		}
		if _, err := matcher(r); err != nil {
			return Policies{}, apperr.Invalid("invalid_rule", "The rule %q: %s", r.Name, err.Error())
		}
		in.Rules[i] = r
	}
	if in.Require2FA {
		// Whoever turns it on must not lock themselves out.
		ok, err := s.hasSecondFactor(ctx, id)
		if err != nil {
			return Policies{}, err
		}
		if !ok {
			return Policies{}, apperr.Conflict("set_up_two_factor_first", "Turn on two-step sign-in for your own account first.")
		}
	}
	raw, err := json.Marshal(in.Rules)
	if err != nil {
		return Policies{}, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO security_policies (tenant_id, require_2fa, external_links, delegation, dlp_rules)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id) DO UPDATE SET require_2fa = EXCLUDED.require_2fa, external_links = EXCLUDED.external_links,
				delegation = EXCLUDED.delegation, dlp_rules = EXCLUDED.dlp_rules, updated_at = now()`,
			id.TenantID, in.Require2FA, in.ExternalLinks, in.Delegation, raw); err != nil {
			return err
		}
		names := make([]string, len(in.Rules))
		for i, r := range in.Rules {
			names[i] = r.Name
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.PolicyChange,
			Detail: map[string]any{"require_2fa": in.Require2FA, "external_links": in.ExternalLinks, "delegation": in.Delegation, "dlp_rules": names},
			IP:     m.IP})
	})
	if err != nil {
		return Policies{}, err
	}
	s.mu.Lock()
	delete(s.cache, id.TenantID)
	s.mu.Unlock()
	return s.Get(ctx, id)
}

// SecondFactor returns ErrSecondFactor while the caller must set up
// two-step sign-in: the workspace requires it, they have neither a code
// generator nor a passkey, and they did not sign in through the
// workspace's identity provider. It applies to every way in: web sessions,
// app passwords (IMAP, SMTP, CalDAV, CardDAV, JMAP), API keys, approved
// apps (MCP) and phone or desktop apps.
func (s *Service) SecondFactor(ctx context.Context, id *auth.Identity) error {
	c, err := s.load(ctx, id.TenantID)
	if err != nil || !c.Require2FA {
		return err
	}
	ok, err := s.hasSecondFactor(ctx, id)
	if err == nil && !ok {
		return ErrSecondFactor
	}
	return err
}

func (s *Service) hasSecondFactor(ctx context.Context, id *auth.Identity) (bool, error) {
	if id.TOTPEnabled {
		return true, nil
	}
	s.mu.Lock()
	ssoRequired := s.ssoRequired
	s.mu.Unlock()
	if id.SessionID == uuid.Nil && id.Role != auth.RoleOwner && ssoRequired != nil {
		// An app password or key, which has no session to tell how its
		// owner signed in. Where the workspace requires single sign-on,
		// everyone but owners signs in through the identity provider, and
		// owners keep their password, so they are held to the policy.
		sso, err := ssoRequired(ctx, id.TenantID)
		if err != nil || sso {
			return sso, err
		}
	}
	var ok bool
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM credentials WHERE user_id = $1 AND kind = 'passkey')
			OR EXISTS (SELECT 1 FROM sessions WHERE id = $2 AND method = 'sso')`, id.UserID, id.SessionID).Scan(&ok)
	})
	return ok, err
}

// DelegationAllowed reports whether the workspace lets people delegate.
func (s *Service) DelegationAllowed(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	c, err := s.load(ctx, tenantID)
	if err != nil {
		return false, err
	}
	return c.Delegation, nil
}

// LinksAllowed reports whether the workspace allows public file links.
func (s *Service) LinksAllowed(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	c, err := s.load(ctx, tenantID)
	if err != nil {
		return false, err
	}
	return c.ExternalLinks, nil
}

// Outgoing is a message about to be sent.
type Outgoing struct {
	UserID     uuid.UUID
	Recipients []string
	Subject    string
	Text       string
	// Names are the attachments' file names.
	Names []string
}

// CheckOutgoing refuses a message that matches a content rule. The
// refusal is in the audit log, without the content.
func (s *Service) CheckOutgoing(ctx context.Context, tenantID uuid.UUID, msg Outgoing) error {
	c, err := s.load(ctx, tenantID)
	if err != nil || len(c.Rules) == 0 {
		return err
	}
	external, err := s.hasExternal(ctx, tenantID, msg.Recipients)
	if err != nil {
		return err
	}
	content := msg.Subject + "\n" + msg.Text + "\n" + strings.Join(msg.Names, "\n")
	for i, r := range c.Rules {
		if r.Scope == ScopeExternal && !external {
			continue
		}
		if !c.matchers[i](content) {
			continue
		}
		if err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
			return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: &msg.UserID, Action: audit.PolicyBlocked,
				Target: r.Name, Detail: map[string]any{"recipients": len(msg.Recipients)}})
		}); err != nil {
			return err
		}
		return apperr.New(http.StatusUnprocessableEntity, "blocked_by_policy",
			"This message was not sent because of your workspace's rule: %s", r.Name)
	}
	return nil
}

// hasExternal reports whether any recipient is outside the workspace's
// domains.
func (s *Service) hasExternal(ctx context.Context, tenantID uuid.UUID, rcpts []string) (bool, error) {
	domains := map[string]bool{}
	for _, r := range rcpts {
		if i := strings.LastIndexByte(r, '@'); i >= 0 {
			domains[strings.ToLower(r[i+1:])] = true
		}
	}
	list := make([]string, 0, len(domains))
	for d := range domains {
		list = append(list, d)
	}
	var ours int
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM domains WHERE name = ANY ($1)`, list).Scan(&ours)
	})
	return ours < len(list), err
}

func matcher(r Rule) (func(string) bool, error) {
	switch r.Detector {
	case DetectCreditCard:
		return hasCardNumber, nil
	case DetectCNID:
		return hasCNID, nil
	case DetectUSSSN:
		re := regexp.MustCompile(`\b(\d{3})-(\d{2})-(\d{4})\b`)
		return func(s string) bool {
			for _, m := range re.FindAllStringSubmatch(s, -1) {
				if m[1] != "000" && m[1] != "666" && m[1][0] != '9' && m[2] != "00" && m[3] != "0000" {
					return true
				}
			}
			return false
		}, nil
	case DetectKeyword:
		var words []string
		for _, w := range strings.Split(r.Pattern, ",") {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
				words = append(words, w)
			}
		}
		if len(words) == 0 {
			return nil, errors.New("list at least one word")
		}
		return func(s string) bool {
			s = strings.ToLower(s)
			for _, w := range words {
				if strings.Contains(s, w) {
					return true
				}
			}
			return false
		}, nil
	case DetectRegex:
		if r.Pattern == "" {
			return nil, errors.New("enter an expression")
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, errors.New("the expression is not valid")
		}
		return re.MatchString, nil
	}
	return nil, errors.New("unknown detector")
}

// hasCardNumber finds 13 to 19 digits, optionally grouped by spaces or
// dashes, that pass the Luhn check.
func hasCardNumber(s string) bool {
	var digits []byte
	flush := func() bool {
		ok := len(digits) >= 13 && len(digits) <= 19 && luhn(digits)
		digits = digits[:0]
		return ok
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits = append(digits, c)
		case (c == ' ' || c == '-') && len(digits) > 0 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
		default:
			if flush() {
				return true
			}
		}
	}
	return flush()
}

func luhn(d []byte) bool {
	sum, double := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if double {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}

var cnIDPattern = regexp.MustCompile(`(?:^|[^0-9])([1-9]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[0-9Xx])(?:$|[^0-9])`)

// hasCNID finds an 18-character resident ID number whose check
// character is right (GB 11643).
func hasCNID(s string) bool {
	weights := []int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	const check = "10X98765432"
	for _, m := range cnIDPattern.FindAllStringSubmatch(s, -1) {
		id := m[1]
		sum := 0
		for i := range 17 {
			sum += int(id[i]-'0') * weights[i]
		}
		if check[sum%11] == byte(unicode.ToUpper(rune(id[17]))) {
			return true
		}
	}
	return false
}

// SignOut ends a member's sessions everywhere and signs out their phones
// and desktop apps (app passwords for mail apps stay). Only an owner may
// sign out an owner.
func (s *Service) SignOut(ctx context.Context, id *auth.Identity, userID uuid.UUID, m auth.Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return apperr.From(err)
		}
		if u.Role == auth.RoleOwner && id.Role != auth.RoleOwner {
			return apperr.New(http.StatusForbidden, "owner_only", "Only an owner can do this to an owner.")
		}
		if err := q.DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		if _, err := q.DeleteUserCredentialsOfKinds(ctx, dbgen.DeleteUserCredentialsOfKindsParams{UserID: userID, Kinds: []string{"device_key"}}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserSignOut, Target: u.Email, IP: m.IP})
	})
}

// Match reports whether text matches the rule (false for an invalid rule).
func Match(r Rule, text string) bool {
	m, err := matcher(r)
	return err == nil && m(text)
}
