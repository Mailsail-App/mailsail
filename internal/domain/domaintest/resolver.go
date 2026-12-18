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
	ip  map[string][]net.IPAddr
	ptr map[string][]string
	ns  map[string][]string
	srv map[string][]*net.SRV
	cn  map[string]string
	Err error
	// Hang makes every lookup block until its context ends, like an
	// unreachable DNS server.
	Hang bool
	// Lookups counts queries by name, for tests that check caching.
	Lookups map[string]int
}

// New returns an empty resolver.
func New() *Resolver {
	return &Resolver{mx: map[string][]string{}, txt: map[string][]string{}, ip: map[string][]net.IPAddr{}, ptr: map[string][]string{}, ns: map[string][]string{}, srv: map[string][]*net.SRV{}, cn: map[string]string{}, Lookups: map[string]int{}}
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
func (r *Resolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if err := r.hang(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["MX "+name]++
	if r.Err != nil {
		return nil, r.Err
	}
	hosts, ok := r.mx[trimDot(name)]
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
func (r *Resolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if err := r.hang(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["TXT "+name]++
	if r.Err != nil {
		return nil, r.Err
	}
	values, ok := r.txt[trimDot(name)]
	if !ok {
		return nil, notFound(name)
	}
	return append([]string(nil), values...), nil
}

// SetIP replaces the A/AAAA addresses of name.
func (r *Resolver) SetIP(name string, addrs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(addrs) == 0 {
		delete(r.ip, name)
		return
	}
	out := make([]net.IPAddr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, net.IPAddr{IP: net.ParseIP(a)})
	}
	r.ip[name] = out
}

// SetPTR replaces the reverse names of addr.
func (r *Resolver) SetPTR(addr string, names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ptr[addr] = names
}

// LookupIPAddr implements the address lookup SPF needs.
func (r *Resolver) LookupIPAddr(ctx context.Context, name string) ([]net.IPAddr, error) {
	if err := r.hang(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["A "+name]++
	if r.Err != nil {
		return nil, r.Err
	}
	addrs, ok := r.ip[trimDot(name)]
	if !ok {
		return nil, notFound(name)
	}
	return append([]net.IPAddr(nil), addrs...), nil
}

// LookupAddr implements reverse lookups.
func (r *Resolver) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	if err := r.hang(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	names, ok := r.ptr[addr]
	if !ok {
		return nil, notFound(addr)
	}
	return append([]string(nil), names...), nil
}

func trimDot(name string) string {
	if len(name) > 0 && name[len(name)-1] == '.' {
		return name[:len(name)-1]
	}
	return name
}

func (r *Resolver) hang(ctx context.Context) error {
	r.mu.Lock()
	hang := r.Hang
	r.mu.Unlock()
	if !hang {
		return nil
	}
	<-ctx.Done()
	return &net.DNSError{Err: "i/o timeout", IsTimeout: true, IsTemporary: true}
}

// SetNS replaces the nameservers of name; none removes them.
func (r *Resolver) SetNS(name string, hosts ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(hosts) == 0 {
		delete(r.ns, name)
		return
	}
	r.ns[name] = hosts
}

// LookupNS implements domain.NSResolver.
func (r *Resolver) LookupNS(ctx context.Context, name string) ([]*net.NS, error) {
	if err := r.hang(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["NS "+name]++
	if r.Err != nil {
		return nil, r.Err
	}
	hosts, ok := r.ns[trimDot(name)]
	if !ok {
		return nil, notFound(name)
	}
	out := make([]*net.NS, len(hosts))
	for i, h := range hosts {
		out[i] = &net.NS{Host: h}
	}
	return out, nil
}

// SetSRV replaces the SRV records of name, each "priority weight port
// target"; none removes them.
func (r *Resolver) SetSRV(name string, records ...*net.SRV) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(records) == 0 {
		delete(r.srv, trimDot(name))
		return
	}
	r.srv[trimDot(name)] = records
}

// LookupSRV implements domain.SRVResolver, for names looked up directly
// (empty service and proto).
func (r *Resolver) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if err := r.hang(ctx); err != nil {
		return "", nil, err
	}
	if service != "" || proto != "" {
		name = "_" + service + "._" + proto + "." + name
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["SRV "+name]++
	if r.Err != nil {
		return "", nil, r.Err
	}
	recs, ok := r.srv[trimDot(name)]
	if !ok {
		return "", nil, notFound(name)
	}
	return name, append([]*net.SRV(nil), recs...), nil
}

// SetCNAME makes name an alias of target; "" removes it.
func (r *Resolver) SetCNAME(name, target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if target == "" {
		delete(r.cn, trimDot(name))
		return
	}
	r.cn[trimDot(name)] = trimDot(target)
}

// LookupCNAME implements domain.CNAMEResolver.
func (r *Resolver) LookupCNAME(ctx context.Context, name string) (string, error) {
	if err := r.hang(ctx); err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Lookups["CNAME "+name]++
	if r.Err != nil {
		return "", r.Err
	}
	if c, ok := r.cn[trimDot(name)]; ok {
		return c + ".", nil
	}
	return "", notFound(name)
}
