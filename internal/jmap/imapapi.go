package jmap

import (
	"context"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
)

// What the IMAP server (internal/imap) uses. It changes mail through
// Execute, so that IMAP and JMAP clients share one set of rules (rights,
// snoozing, the change log), and reads stored messages directly.

// AccountsFor lists the accounts the identity may open, as the JMAP API
// sees them (API key limits applied), and the primary one (nil when none).
func (s *Server) AccountsFor(ctx context.Context, id *auth.Identity) (map[uuid.UUID]*Account, *Account, error) {
	accts, err := s.accountsFor(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if len(accts) == 0 {
		return accts, nil, nil
	}
	return accts, primary(id, accts), nil
}

// ReadRaw returns a stored message (or any blob) of a tenant.
func (s *Server) ReadRaw(ctx context.Context, tenantID, blobID uuid.UUID) ([]byte, error) {
	return s.readStored(ctx, tenantID, blobID)
}

// MaxObjectsInSet is how many objects one /set or /import call may name.
const MaxObjectsInSet = maxObjectsInSet
