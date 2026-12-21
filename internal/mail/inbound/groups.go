package inbound

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
)

// Who may send to a group's address.
const (
	PostAnyone    = "anyone"
	PostWorkspace = "workspace"
	PostMembers   = "members"
)

// senderProven reports whether the message's From address is backed by
// SPF, DKIM or DMARC, as forwarding also requires.
func (p *prepared) senderProven() bool {
	a := p.auth
	if p.msg.From == nil || p.msg.From.Email == "" {
		return false
	}
	return a.DMARC == msgauth.Pass || (a.DMARC != msgauth.Fail && (a.DKIM == msgauth.Pass || a.SPF == msgauth.Pass))
}

// groupMailboxes returns the personal mailboxes a message to a group is
// filed in, or none when the group does not take mail from the sender. A
// refusal is in the audit log, so admins can see why mail did not arrive.
func (s *Service) groupMailboxes(ctx context.Context, tx pgx.Tx, p *prepared, groupID uuid.UUID) ([]uuid.UUID, error) {
	var name, address, policy string
	err := tx.QueryRow(ctx, `SELECT name, coalesce(address, ''), who_can_post FROM groups WHERE id = $1`, groupID).Scan(&name, &address, &policy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // deleted since the message was accepted
	}
	if err != nil {
		return nil, err
	}
	sender := ""
	if p.msg.From != nil {
		sender = strings.ToLower(p.msg.From.Email)
	}
	allowed := true
	switch policy {
	case PostWorkspace:
		var ours bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM domains WHERE name = $1)`, msgauth.DomainOf(sender)).Scan(&ours); err != nil {
			return nil, err
		}
		allowed = ours && p.senderProven()
	case PostMembers:
		var member bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
				SELECT 1 FROM group_members gm JOIN users u ON u.id = gm.user_id WHERE gm.group_id = $1 AND lower(u.email) = $2
				UNION ALL
				SELECT 1 FROM group_members gm JOIN mailbox_members mm ON mm.user_id = gm.user_id
				JOIN mailboxes m ON m.id = mm.mailbox_id WHERE gm.group_id = $1 AND m.address = $2)`, groupID, sender).Scan(&member); err != nil {
			return nil, err
		}
		allowed = member && p.senderProven()
	}
	if !allowed {
		s.logger.InfoContext(ctx, "group refused a message", "delivery_id", p.delivery.ID, "group_id", groupID, "policy", policy)
		return nil, audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: p.delivery.TenantID, Action: audit.GroupPostRefused,
			Target: address, Detail: map[string]any{"group": name, "from": sender, "policy": policy, "delivery_id": p.delivery.ID}})
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (gm.user_id) mm.mailbox_id
		FROM group_members gm
		JOIN mailbox_members mm ON mm.user_id = gm.user_id AND mm.permission = 'owner'
		JOIN mailboxes m ON m.id = mm.mailbox_id AND m.type = 'personal'
		JOIN users u ON u.id = gm.user_id AND u.status = 'active'
		WHERE gm.group_id = $1
		ORDER BY gm.user_id, m.created_at`, groupID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
