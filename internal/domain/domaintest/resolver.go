// Package domaintest provides a scriptable DNS resolver for tests.
package domaintest

import (
	"context"
	"net"
	"sync"
)

// Resolver answers from in-memory maps. A name with no entry does not
// exist (NXDOMAIN). Setting Err makes every lookup fail with it.
type Resolver struct {
	mu  sync.Mutex
	mx  map[string][]string
	txt map[string][]string
	Err error
}

// New returns an empty resolver.
func New() *Resolver {
	return &Resolver{mx: map[string][]string{}, txt: map[string][]string{}}
}

// SetMX replaces the MX hosts of name; none removes the record.
func (r *Resolver) SetMX(name string, hosts ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(hosts) == 0 {
		delete(r.mx, name)
		return
	}
	r.mx[name] = hosts
}

// SetTXT replaces the TXT records of name; none removes them.
func (r *Resolver) SetTXT(name string, values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(values) == 0 {
		delete(r.txt, name)
		return
	}
	r.txt[name] = values
}

// AddTXT appends a TXT record to name.
func (r *Resolver) AddTXT(name, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.txt[name] = append(r.txt[name], value)
}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// LookupMX implements domain.Resolver.
func (r *Resolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	hosts, ok := r.mx[name]
	if !ok {
		return nil, notFound(name)
	}
	out := make([]*net.MX, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, &net.MX{Host: h, Pref: 10})
	}
	return out, nil
}

// LookupTXT implements domain.Resolver.
func (r *Resolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	values, ok := r.txt[name]
	if !ok {
		return nil, notFound(name)
	}
	return append([]string(nil), values...), nil
}
