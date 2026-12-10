package provider

import "context"

// DomainRecord is a DNS record a relay asks for, with the relay's view of
// whether it is in place.
type DomainRecord struct {
	Type     string `json:"type"` // TXT, CNAME, MX
	Host     string `json:"host"`
	Value    string `json:"value"`
	Priority int    `json:"priority,omitempty"`
	Verified bool   `json:"verified"`
}

// DomainStatus is a sending domain as a relay sees it.
type DomainStatus struct {
	Name     string         `json:"name"`
	Verified bool           `json:"verified"`
	Records  []DomainRecord `json:"records"`
}

// DomainChecker is implemented by relays that sign with their own DKIM
// key: the domain must be set up at the relay before mail from it passes
// DKIM and DMARC.
type DomainChecker interface {
	// Domain returns the relay's view of name, or nil if the domain has not
	// been added at the relay.
	Domain(ctx context.Context, name string) (*DomainStatus, error)
}
