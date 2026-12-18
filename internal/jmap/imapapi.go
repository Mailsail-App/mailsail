package jmap

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
)

// What the IMAP and SMTP submission servers (internal/imap,
// internal/submission) use. They change and send mail through JMAP
// methods, so that every client shares one set of rules (rights, snoozing,
// sending limits, the change log), and read stored messages directly.

// CallError is a JMAP method error.
type CallError struct {
	Type        string
	Description string
}

func (e *CallError) Error() string {
	if e.Description == "" {
		return e.Type
	}
	return e.Type + ": " + e.Description
}

// Call runs one mail method as the user and returns its arguments; a
// method error is a *CallError.
func (s *Server) Call(ctx context.Context, id *auth.Identity, method string, args any) (json.RawMessage, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	resp, prob := s.Execute(ctx, id, &Request{
		Using:       []string{CapCore, CapMail, CapSubmission},
		MethodCalls: []Invocation{{Name: method, Args: raw, CallID: "0"}},
	})
	if prob != nil {
		return nil, fmt.Errorf("%s: %s", method, prob.Detail)
	}
	if len(resp.MethodResponses) != 1 {
		return nil, fmt.Errorf("%s: %d responses", method, len(resp.MethodResponses))
	}
	out := resp.MethodResponses[0]
	if out.Name == "error" {
		var e struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal(out.Args, &e)
		return nil, &CallError{Type: e.Type, Description: e.Description}
	}
	return out.Args, nil
}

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
