package tenant

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// SetHostedDomain names the domain whose subdomains are workspaces' web
// addresses on a hosted install, such as acme.mailsail.app.
func (s *Service) SetHostedDomain(domain string) { s.hostedDomain = strings.ToLower(domain) }

// HostWorkspace returns the name of the workspace whose web address is host
// (a single label under the hosted domain), and false when there is none.
func (s *Service) HostWorkspace(ctx context.Context, host string) (string, bool, error) {
	_, name, ok, err := s.hostTenant(ctx, host)
	return name, ok, err
}

// HostTenant is HostWorkspace's workspace id.
func (s *Service) HostTenant(ctx context.Context, host string) (uuid.UUID, bool, error) {
	id, _, ok, err := s.hostTenant(ctx, host)
	return id, ok, err
}

func (s *Service) hostTenant(ctx context.Context, host string) (uuid.UUID, string, bool, error) {
	sub, ok := s.hostedLabel(host)
	if !ok {
		return uuid.Nil, "", false, nil
	}
	var row dbgen.TenantByHostedSubdomainRow
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		row, err = q.TenantByHostedSubdomain(ctx, &sub)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, err
	}
	return row.ID, row.Name, true, nil
}

// HostedDomain is the domain whose subdomains are workspaces' web
// addresses; empty when there is none.
func (s *Service) HostedDomain() string { return s.hostedDomain }

// WebHost is the workspace's own web address (acme.mailsail.app), or ""
// when it has none.
func (s *Service) WebHost(ctx context.Context, tenantID uuid.UUID) (string, error) {
	if s.hostedDomain == "" {
		return "", nil
	}
	var t dbgen.Tenant
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		t, err = q.GetTenant(ctx, tenantID)
		return err
	})
	if err != nil || t.HostedSubdomain == nil {
		return "", err
	}
	return *t.HostedSubdomain + "." + s.hostedDomain, nil
}

// IsWorkspaceHost reports whether host has the shape of a workspace's web
// address, without asking the database.
func (s *Service) IsWorkspaceHost(host string) bool {
	_, ok := s.hostedLabel(host)
	return ok
}

func (s *Service) hostedLabel(host string) (string, bool) {
	if s.hostedDomain == "" {
		return "", false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndexByte(host, ':'); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	sub, ok := strings.CutSuffix(host, "."+s.hostedDomain)
	if !ok || sub == "" || strings.Contains(sub, ".") {
		return "", false
	}
	return sub, true
}
