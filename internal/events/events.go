// Package events names what happens in a workspace that outside systems
// may want to hear about (outgoing webhooks). Feature modules report
// events to a Sink; they do not know who listens.
package events

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Event types.
const (
	MessageReceived = "message.received"
	MessageSent     = "message.sent"
	MessageBounced  = "message.bounced"
	MailboxCreated  = "mailbox.created"
	MailboxDeleted  = "mailbox.deleted"
	UserCreated     = "user.created"
	UserDeleted     = "user.deleted"
	DomainVerified  = "domain.verified"
	// Test is sent only when an admin asks for a test delivery.
	Test = "webhook.test"
)

// Types lists the event types an endpoint can subscribe to.
var Types = []string{
	MessageReceived, MessageSent, MessageBounced,
	MailboxCreated, MailboxDeleted,
	UserCreated, UserDeleted,
	DomainVerified,
}

// Event is one thing that happened in a workspace.
type Event struct {
	Type string
	// MailboxID, when set, lets endpoints limited to some mailboxes skip
	// events of others.
	MailboxID *uuid.UUID
	// Data is the event's JSON object: ids and metadata, never content.
	Data any
}

// Sink receives events.
type Sink interface {
	// Emit reports an event after the change it describes committed.
	// Failures are logged, not returned: the change already happened.
	Emit(ctx context.Context, tenantID uuid.UUID, ev Event)
	// EmitTx reports an event in the transaction making the change, so
	// both commit or neither does. tx must not be in the application role.
	EmitTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, evs ...Event) error
}

// Emit sends ev to sink when there is one.
func Emit(ctx context.Context, sink Sink, tenantID uuid.UUID, ev Event) {
	if sink != nil {
		sink.Emit(ctx, tenantID, ev)
	}
}
