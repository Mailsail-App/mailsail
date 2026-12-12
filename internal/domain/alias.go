package domain

import (
	"context"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

const auditAliasOf = "domain.alias_of"

// SetAliasOf makes the domain an alias of another of the workspace's
// domains, so that every address there also works here; nil makes it a
// domain of its own again. A domain alias points straight at a domain of
// its own: it cannot point at another alias, or be pointed at itself.
func (s *Service) SetAliasOf(ctx context.Context, id *auth.Identity, domainID uuid.UUID, target *uuid.UUID, m auth.Meta) (View, error) {
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err := q.GetDomainForUpdate(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		if s.isHosted(d.Name) {
			return apperr.Invalid("hosted_domain", "The workspace's free address can't be an alias of another domain.")
		}
		detail := map[string]any{}
		if target != nil {
			if *target == d.ID {
				return apperr.Invalid("invalid_alias_target", "A domain can't be an alias of itself.")
			}
			t, err := q.GetDomain(ctx, *target)
			if err != nil {
				return apperr.Invalid("invalid_alias_target", "Choose one of this workspace's domains.")
			}
			if t.AliasOf != nil {
				return apperr.Invalid("invalid_alias_target", "%s is itself an alias; choose the domain it stands for.", t.Name)
			}
			n, err := q.CountDomainAliasesOf(ctx, &d.ID)
			if err != nil {
				return err
			}
			if n > 0 {
				return apperr.Invalid("domain_has_aliases", "Other domains are aliases of %s; change them first.", d.Name)
			}
			detail["alias_of"] = t.Name
		}
		if err := q.SetDomainAliasOf(ctx, dbgen.SetDomainAliasOfParams{ID: d.ID, AliasOf: target}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: auditAliasOf, Target: d.Name, Detail: detail, IP: m.IP,
		})
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, id, domainID)
}
