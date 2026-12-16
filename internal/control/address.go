package control

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// AddressChangesPerWeek bounds how often a workspace changes its address:
// each new one needs a certificate, of which the hosted domain gets only
// so many.
const AddressChangesPerWeek = 3

var (
	errSubdomainTaken = apperr.Conflict("subdomain_taken", "That subdomain is taken.")
	errAddressOwner   = apperr.New(http.StatusForbidden, "owner_required", "Only an owner can do this.")
	errAddressLimit   = apperr.New(http.StatusTooManyRequests, "address_change_limit", "The address can be changed %d times a week. Try again later.", AddressChangesPerWeek)
)

// SetNameCheck refuses addresses with words the hosted service blocks.
func (s *Service) SetNameCheck(check func(name string) error) { s.checkName = check }

// AddressInput is a workspace's new free subdomain.
type AddressInput struct {
	Subdomain string `json:"subdomain"`
}

// Address is a workspace's web address.
type Address struct {
	Host string `json:"host"`
	// PreviousHost also opens the workspace, until the next change.
	PreviousHost string `json:"previous_host,omitempty"`
}

// ChangeAddress moves the caller's workspace to another free subdomain,
// which no other workspace has or just had. Mailboxes, aliases and sign-in
// addresses on the subdomain move along. The address it leaves keeps
// working, for web and mail, until the next change.
func (s *Service) ChangeAddress(ctx context.Context, id *auth.Identity, in AddressInput, m auth.Meta) (Address, error) {
	if s.hosted == "" {
		return Address{}, apperr.ErrNotFound
	}
	if id.Role != auth.RoleOwner {
		return Address{}, errAddressOwner
	}
	sub, err := cleanSubdomain(in.Subdomain)
	if err != nil {
		return Address{}, err
	}
	if s.checkName != nil {
		if err := s.checkName(sub); err != nil {
			return Address{}, err
		}
	}
	var (
		old     string
		changed bool
		// main is the subdomain's mail domain, if the workspace has one;
		// hasAlias, that the address left still has one standing for it.
		main     *uuid.UUID
		hasAlias bool
	)
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		if err := q.LockSubdomains(ctx); err != nil {
			return err
		}
		t, err := q.GetTenant(ctx, id.TenantID)
		if err != nil {
			return err
		}
		if t.HostedSubdomain == nil {
			return apperr.ErrNotFound
		}
		if old = *t.HostedSubdomain; old == sub {
			return nil
		}
		taken, err := q.SubdomainTaken(ctx, dbgen.SubdomainTakenParams{Subdomain: sub, ID: t.ID})
		if err != nil {
			return err
		}
		if taken {
			return errSubdomainTaken
		}
		n, err := q.CountRecentAudit(ctx, dbgen.CountRecentAuditParams{TenantID: t.ID, Action: audit.WorkspaceAddress})
		if err != nil {
			return err
		}
		if n >= AddressChangesPerWeek {
			return errAddressLimit
		}
		rename := func(from, to string) (*uuid.UUID, error) {
			ids, err := q.RenameHostedDomain(ctx, dbgen.RenameHostedDomainParams{TenantID: t.ID, OldName: from, NewName: to})
			if err != nil {
				return nil, err
			}
			p := dbgen.RenameUsersDomainParams{TenantID: t.ID, OldName: from, NewName: to}
			if err := q.RenameUsersDomain(ctx, p); err != nil || len(ids) == 0 {
				return nil, err
			}
			if err := q.RenameMailboxesDomain(ctx, dbgen.RenameMailboxesDomainParams{DomainID: ids[0], NewName: to}); err != nil {
				return nil, err
			}
			return &ids[0], q.RenameAliasesDomain(ctx, dbgen.RenameAliasesDomainParams{DomainID: ids[0], NewName: to})
		}
		// The mail domain of the address before this one takes over the one
		// being left. It steps aside first, as the new address may be it.
		aside := "moving-" + t.ID.String() + "." + s.hosted
		if t.PreviousSubdomain != nil {
			alias, err := rename(*t.PreviousSubdomain+"."+s.hosted, aside)
			if err != nil {
				return err
			}
			hasAlias = alias != nil
		}
		if main, err = rename(old+"."+s.hosted, sub+"."+s.hosted); err != nil {
			return err
		}
		if hasAlias {
			if _, err := rename(aside, old+"."+s.hosted); err != nil {
				return err
			}
		}
		if err := q.SetTenantSubdomain(ctx, dbgen.SetTenantSubdomainParams{ID: t.ID, Subdomain: &sub, Previous: &old}); err != nil {
			return err
		}
		changed = true
		return audit.Record(ctx, q, audit.Entry{TenantID: t.ID, ActorID: &id.UserID, Action: audit.WorkspaceAddress, Target: sub + "." + s.hosted, IP: m.IP,
			Detail: map[string]any{"from": old + "." + s.hosted}})
	})
	switch {
	case apperr.IsUniqueViolation(err, "users_email_key"):
		return Address{}, apperr.Conflict("email_taken", "That email address is already in use.")
	case apperr.IsUniqueViolation(err):
		return Address{}, errSubdomainTaken
	case err != nil:
		return Address{}, err
	case !changed:
		return Address{Host: sub + "." + s.hosted}, nil
	}
	out := Address{Host: sub + "." + s.hosted, PreviousHost: old + "." + s.hosted}
	if main != nil && !hasAlias {
		// Mail to the old addresses still arrives. The change stands without.
		if err := s.aliasHosted(ctx, id.TenantID, out.PreviousHost, *main); err != nil {
			s.logger.WarnContext(ctx, "control: keep the previous address's mail", "tenant_id", id.TenantID, "error", err)
		}
	}
	s.logger.InfoContext(ctx, "control: workspace address changed", "tenant_id", id.TenantID)
	return out, nil
}

// aliasHosted adds a free subdomain that stands for another of the
// workspace's.
func (s *Service) aliasHosted(ctx context.Context, tenantID uuid.UUID, name string, of uuid.UUID) error {
	v, err := s.domains.AddHosted(ctx, tenantID, name)
	if err != nil {
		return err
	}
	return s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		return q.SetDomainAliasOf(ctx, dbgen.SetDomainAliasOfParams{ID: v.ID, AliasOf: &of})
	})
}

func cleanSubdomain(v string) (string, error) {
	sub := strings.ToLower(strings.TrimSpace(v))
	if !subdomainRe.MatchString(sub) || strings.Contains(sub, "--") || isReserved(sub) {
		return "", apperr.Invalid("invalid_subdomain", "Choose a subdomain of 1 to 32 lowercase letters, digits and single hyphens that is not reserved.")
	}
	return sub, nil
}
