// Package folders creates the standard folders every mailbox has.
package folders

import (
	"context"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Folder roles (RFC 8621 mailbox roles).
const (
	Inbox   = "inbox"
	Drafts  = "drafts"
	Sent    = "sent"
	Archive = "archive"
	Junk    = "junk"
	Trash   = "trash"
	// Scheduled holds messages waiting for a scheduled send; Snoozed holds
	// messages snoozed out of the Inbox.
	Scheduled = "scheduled"
	Snoozed   = "snoozed"
)

// Standard lists the folders a mailbox starts with, in display order.
// Names are stable identifiers; the UI translates them by role.
var Standard = []struct {
	Role string
	Name string
}{
	{Inbox, "Inbox"},
	{Drafts, "Drafts"},
	{Sent, "Sent"},
	{Archive, "Archive"},
	{Junk, "Junk"},
	{Trash, "Trash"},
	{Scheduled, "Scheduled"},
	{Snoozed, "Snoozed"},
}

// Ensure creates any standard folder the mailbox lacks. It is idempotent
// and must run in the mailbox's tenant scope.
func Ensure(ctx context.Context, q *dbgen.Queries, tenantID, mailboxID uuid.UUID) error {
	for i, f := range Standard {
		role := f.Role
		if err := q.CreateFolder(ctx, dbgen.CreateFolderParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, MailboxID: mailboxID,
			Name: f.Name, Role: &role, SortOrder: int32(i),
		}); err != nil {
			return err
		}
	}
	return nil
}
