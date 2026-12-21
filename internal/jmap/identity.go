package jmap

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var identityProps = []string{"id", "name", "email", "replyTo", "bcc", "textSignature", "htmlSignature", "mayDelete"}

// identity is an address the account can send from: its own (id = the
// mailbox id), an alias (id = the alias id), or either of those at a domain
// alias of their domain (id derived from theirs and the alias domain's),
// unless the alias domain gives that address to someone of its own; and,
// for a personal mailbox, the address of each group its owner belongs to
// that lets members send as it (id derived from the group's and the
// mailbox's).
type identity struct {
	ID            uuid.UUID
	Email         string
	Name          string
	ReplyTo       []emailAddress
	Bcc           []emailAddress
	TextSignature string
	HTMLSignature string
}

func loadIdentities(ctx context.Context, tx pgx.Tx, a *Account) ([]identity, error) {
	rows, err := tx.Query(ctx, `SELECT x.id, x.address, coalesce(nullif(s.name, ''), x.name), s.reply_to, s.bcc,
			coalesce(s.text_signature, ''), coalesce(s.html_signature, '')
		FROM (
			SELECT m.id, m.address, m.display_name AS name, 0 AS ord FROM mailboxes m WHERE m.id = $1
			UNION ALL
			SELECT a.id, a.address, mb.display_name, 1 FROM aliases a JOIN mailboxes mb ON mb.id = a.mailbox_id
			WHERE a.mailbox_id = $1 AND NOT a.is_catch_all
			UNION ALL
			SELECT domain_alias_identity_id(src.id, d.id), split_part(src.address, '@', 1) || '@' || d.name, src.name, 2
			FROM (
				SELECT m.id, m.address, m.domain_id, m.display_name AS name FROM mailboxes m WHERE m.id = $1
				UNION ALL
				SELECT a.id, a.address, a.domain_id, mb.display_name FROM aliases a JOIN mailboxes mb ON mb.id = a.mailbox_id
				WHERE a.mailbox_id = $1 AND NOT a.is_catch_all
			) src JOIN domains d ON d.alias_of = src.domain_id AND d.verified_at IS NOT NULL
			WHERE NOT EXISTS (SELECT 1 FROM mailboxes o WHERE o.domain_id = d.id AND o.address = split_part(src.address, '@', 1) || '@' || d.name)
			  AND NOT EXISTS (SELECT 1 FROM aliases o WHERE o.domain_id = d.id AND NOT o.is_catch_all AND o.address = split_part(src.address, '@', 1) || '@' || d.name)
			UNION ALL
			SELECT domain_alias_identity_id(g.id, mm.mailbox_id), g.address, g.name, 3
			FROM groups g JOIN group_members gm ON gm.group_id = g.id
			JOIN mailbox_members mm ON mm.user_id = gm.user_id AND mm.permission = 'owner' AND mm.mailbox_id = $1
			JOIN mailboxes pm ON pm.id = mm.mailbox_id AND pm.type = 'personal'
			WHERE g.members_send AND g.address IS NOT NULL
		) x LEFT JOIN identity_settings s ON s.id = x.id
		ORDER BY x.ord, x.address`, a.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (identity, error) {
		var i identity
		var rt, bcc []byte
		err := r.Scan(&i.ID, &i.Email, &i.Name, &rt, &bcc, &i.TextSignature, &i.HTMLSignature)
		_ = json.Unmarshal(rt, &i.ReplyTo)
		_ = json.Unmarshal(bcc, &i.Bcc)
		return i, err
	})
}

func (i identity) json() map[string]any {
	var rt, bcc any
	if len(i.ReplyTo) > 0 {
		rt = i.ReplyTo
	}
	if len(i.Bcc) > 0 {
		bcc = i.Bcc
	}
	return map[string]any{"id": i.ID.String(), "name": i.Name, "email": i.Email, "replyTo": rt, "bcc": bcc,
		"textSignature": i.TextSignature, "htmlSignature": i.HTMLSignature, "mayDelete": false}
}

func (s *Server) identityGet(c *call) (any, error) {
	var args getArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	want, err := wanted(args.Properties, identityProps, set(identityProps))
	if err != nil {
		return nil, err
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	err = c.tx(a, func(tx pgx.Tx) error {
		list, err := loadIdentities(c.ctx, tx, a)
		if err != nil {
			return err
		}
		if resp.State, err = currentState(c.ctx, tx, a.ID, "Identity"); err != nil {
			return err
		}
		byID := map[string]identity{}
		for _, i := range list {
			byID[i.ID.String()] = i
		}
		if args.IDs == nil {
			for _, i := range list {
				resp.List = append(resp.List, pick(i.json(), want))
			}
			return nil
		}
		for _, raw := range *args.IDs {
			if i, ok := byID[c.ref(raw)]; ok {
				resp.List = append(resp.List, pick(i.json(), want))
			} else {
				resp.NotFound = append(resp.NotFound, raw)
			}
		}
		return nil
	})
	return resp, err
}

func (s *Server) identityChanges(c *call) (any, error) {
	return s.standardChanges(c, "Identity")
}

type identityInput struct {
	Name          *string         `json:"name"`
	Email         *string         `json:"email"`
	ReplyTo       *[]emailAddress `json:"replyTo"`
	Bcc           *[]emailAddress `json:"bcc"`
	TextSignature *string         `json:"textSignature"`
	HTMLSignature *string         `json:"htmlSignature"`
	MayDelete     *bool           `json:"mayDelete"`
	ID            *string         `json:"id"`
}

const maxSignature = 64 << 10

func (s *Server) identitySet(c *call) (any, error) {
	var args setArgs
	a, resp, err := c.beginSet(&args, "Identity")
	if err != nil {
		return nil, err
	}
	for cid := range args.Create {
		resp.NotCreated[cid] = setErr("forbiddenFrom", "addresses are added by a workspace admin")
	}
	if args.Destroy != nil {
		for _, id := range *args.Destroy {
			resp.NotDestroyed[id] = setErr("forbidden", "addresses are removed by a workspace admin")
		}
	}
	err = c.tx(a, func(tx pgx.Tx) error {
		list, err := loadIdentities(c.ctx, tx, a)
		if err != nil {
			return err
		}
		byID := map[string]identity{}
		for _, i := range list {
			byID[i.ID.String()] = i
		}
		for rawID, raw := range args.Update {
			cur, ok := byID[c.ref(rawID)]
			if !ok {
				resp.NotUpdated[rawID] = setErr("notFound", "no such identity")
				continue
			}
			var in identityInput
			if se := decodeStrict(raw, &in); se != nil {
				resp.NotUpdated[rawID] = se
				continue
			}
			if se := applyIdentity(&cur, in); se != nil {
				resp.NotUpdated[rawID] = se
				continue
			}
			rt, _ := json.Marshal(cur.ReplyTo)
			bcc, _ := json.Marshal(cur.Bcc)
			if len(cur.ReplyTo) == 0 {
				rt = nil
			}
			if len(cur.Bcc) == 0 {
				bcc = nil
			}
			if _, err := tx.Exec(c.ctx, `INSERT INTO identity_settings (id, tenant_id, mailbox_id, name, reply_to, bcc, text_signature, html_signature, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, reply_to = EXCLUDED.reply_to, bcc = EXCLUDED.bcc,
					text_signature = EXCLUDED.text_signature, html_signature = EXCLUDED.html_signature, updated_at = EXCLUDED.updated_at`,
				cur.ID, a.TenantID, a.ID, cur.Name, rt, bcc, cur.TextSignature, cur.HTMLSignature, time.Now()); err != nil {
				return err
			}
			resp.Updated[rawID] = nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.finishSet(a, resp, "Identity")
}

func applyIdentity(cur *identity, in identityInput) *SetError {
	if in.ID != nil && *in.ID != cur.ID.String() {
		return invalidProps("the id cannot change", "id")
	}
	if in.Email != nil && !strings.EqualFold(*in.Email, cur.Email) {
		return invalidProps("the address cannot change", "email")
	}
	if in.MayDelete != nil && *in.MayDelete {
		return invalidProps("set by the server", "mayDelete")
	}
	if in.Name != nil {
		if len(*in.Name) > 200 || !headerSafe(*in.Name) {
			return invalidProps("the name is not valid", "name")
		}
		cur.Name = strings.TrimSpace(*in.Name)
	}
	for _, f := range []struct {
		in   *[]emailAddress
		out  *[]emailAddress
		prop string
	}{{in.ReplyTo, &cur.ReplyTo, "replyTo"}, {in.Bcc, &cur.Bcc, "bcc"}} {
		if f.in == nil {
			continue
		}
		if _, ok := toGomail(*f.in); !ok || len(*f.in) > 20 {
			return invalidProps("not a valid address list", f.prop)
		}
		*f.out = *f.in
	}
	if in.TextSignature != nil {
		if len(*in.TextSignature) > maxSignature {
			return invalidProps("the signature is too long", "textSignature")
		}
		cur.TextSignature = *in.TextSignature
	}
	if in.HTMLSignature != nil {
		if len(*in.HTMLSignature) > maxSignature {
			return invalidProps("the signature is too long", "htmlSignature")
		}
		cur.HTMLSignature = *in.HTMLSignature
	}
	return nil
}
