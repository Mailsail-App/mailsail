package domain

import (
	"context"
	"net"
	"strings"
	"time"
)

// freshResolver answers from the domain's own nameservers, so a record
// added a moment ago is seen even where a resolver still caches the
// earlier "no such record"; when they cannot be asked it falls back.
type freshResolver struct {
	auth, fallback Resolver
}

func (f freshResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if mx, err := f.auth.LookupMX(ctx, name); err == nil && len(mx) > 0 {
		return mx, nil
	}
	return f.fallback.LookupMX(ctx, name)
}

func (f freshResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if txt, err := f.auth.LookupTXT(ctx, name); err == nil && len(txt) > 0 {
		return txt, nil
	}
	return f.fallback.LookupTXT(ctx, name)
}

// checkResolver is the resolver to check name's records with: on the
// system resolver, one that asks name's nameservers first.
func (s *Service) checkResolver(ctx context.Context, name string) Resolver {
	sys, ok := s.resolver.(*net.Resolver)
	if !ok {
		return s.resolver // tests and custom resolvers are used as they are
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for n := name; strings.Contains(n, "."); n = n[strings.Index(n, ".")+1:] {
		ns, err := sys.LookupNS(ctx, n)
		if err != nil || len(ns) == 0 {
			continue
		}
		host := strings.TrimSuffix(ns[0].Host, ".")
		d := net.Dialer{Timeout: 3 * time.Second}
		auth := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, net.JoinHostPort(host, "53"))
		}}
		return freshResolver{auth: auth, fallback: s.resolver}
	}
	return s.resolver
}
