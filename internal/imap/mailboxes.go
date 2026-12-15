package imap

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
)

// How Mailsail folders appear over IMAP:
//
//   - the user's own mailbox is at the top: its inbox is INBOX, every other
//     folder sits under its parent, the levels joined by "/";
//   - every other mailbox the user can open (shared ones, other personal
//     ones) is under "Shared Mailboxes/<address>/", with its folders'
//     own names;
//   - a "/" inside a folder name becomes "_", and a name that two folders
//     would share gets " (2)", " (3)", … added.
const (
	delim      = '/'
	sharedRoot = "Shared Mailboxes"
)

var roleAttrs = map[string]imap.MailboxAttr{
	folders.Sent:    imap.MailboxAttrSent,
	folders.Drafts:  imap.MailboxAttrDrafts,
	folders.Trash:   imap.MailboxAttrTrash,
	folders.Junk:    imap.MailboxAttrJunk,
	folders.Archive: imap.MailboxAttrArchive,
}

// mbox is one IMAP mailbox: a folder, or a level above folders that
// cannot be selected (folder is uuid.Nil).
type mbox struct {
	name     string
	acct     *jmap.Account
	folder   uuid.UUID
	parent   *mbox // nil at the top of an account (and for placeholders)
	role     string
	primary  bool
	children bool

	segment     string // the folder's own name, as shown
	total       int64
	unread      int64
	uidNext     int64
	uidValidity int64
}

func (m *mbox) selectable() bool { return m.folder != uuid.Nil }

func (m *mbox) attrs(o *imap.ListOptions) []imap.MailboxAttr {
	var out []imap.MailboxAttr
	if !m.selectable() {
		out = append(out, imap.MailboxAttrNoSelect)
	} else if o == nil || o.ReturnSubscribed || o.SelectSubscribed {
		out = append(out, imap.MailboxAttrSubscribed)
	}
	if m.children {
		out = append(out, imap.MailboxAttrHasChildren)
	} else {
		out = append(out, imap.MailboxAttrHasNoChildren)
	}
	if a, ok := roleAttrs[m.role]; ok && m.primary {
		out = append(out, a)
	}
	return out
}

// tree is every mailbox the user can see, in display order.
type tree struct {
	list    []*mbox
	byName  map[string]*mbox
	primary *jmap.Account
	shared  bool
}

// canonical folds the INBOX part of a name to upper case: INBOX is the one
// name IMAP treats without regard to case.
func canonical(name string) string {
	if len(name) >= 5 && strings.EqualFold(name[:5], "INBOX") && (len(name) == 5 || name[5] == delim) {
		return "INBOX" + name[5:]
	}
	return name
}

func (t *tree) find(name string) *mbox { return t.byName[canonical(name)] }

func (t *tree) add(m *mbox) {
	base := m.name
	for n := 2; t.byName[m.name] != nil; n++ {
		m.name = fmt.Sprintf("%s (%d)", base, n)
		m.segment = m.name[strings.LastIndexByte(m.name, delim)+1:]
	}
	t.byName[m.name] = m
	t.list = append(t.list, m)
}

// prefix is where an account's folders start: "" for the primary one.
func (t *tree) prefix(a *jmap.Account) string {
	if t.primary != nil && a.ID == t.primary.ID {
		return ""
	}
	return sharedRoot + string(delim) + strings.ReplaceAll(a.Address, string(delim), "_") + string(delim)
}

type folderRow struct {
	id          uuid.UUID
	parent      *uuid.UUID
	name        string
	role        *string
	total       int64
	unread      int64
	uidNext     int64
	uidValidity int64
}

// loadTree reads the folders of every account.
func (s *session) loadTree(ctx context.Context) (*tree, error) {
	accts, primary, err := s.srv.o.JMAP.AccountsFor(ctx, s.id)
	if err != nil {
		return nil, err
	}
	t := &tree{byName: map[string]*mbox{}, primary: primary}
	var others []*jmap.Account
	for _, a := range accts {
		if primary == nil || a.ID != primary.ID {
			others = append(others, a)
		}
	}
	sort.Slice(others, func(i, j int) bool { return others[i].Address < others[j].Address })
	order := others
	if primary != nil {
		order = append([]*jmap.Account{primary}, others...)
	}
	for _, a := range order {
		rows, err := s.folders(ctx, a)
		if err != nil {
			return nil, err
		}
		prefix := t.prefix(a)
		if prefix != "" {
			if !t.shared {
				t.shared = true
				t.add(&mbox{name: sharedRoot, segment: sharedRoot, children: true})
			}
			top := strings.TrimSuffix(prefix, string(delim))
			t.add(&mbox{name: top, segment: top[len(sharedRoot)+1:], acct: a, children: true})
		}
		t.addFolders(a, prefix, rows)
	}
	return t, nil
}

func (t *tree) addFolders(a *jmap.Account, prefix string, rows []folderRow) {
	kids := map[uuid.UUID][]folderRow{}
	var roots []folderRow
	known := map[uuid.UUID]bool{}
	for _, r := range rows {
		known[r.id] = true
	}
	for _, r := range rows {
		if r.parent != nil && known[*r.parent] {
			kids[*r.parent] = append(kids[*r.parent], r)
		} else {
			roots = append(roots, r)
		}
	}
	isPrimary := prefix == ""
	var walk func(list []folderRow, parent *mbox, path string)
	walk = func(list []folderRow, parent *mbox, path string) {
		for _, r := range list {
			seg := strings.ReplaceAll(r.name, string(delim), "_")
			if seg == "" {
				seg = "_"
			}
			role := ""
			if r.role != nil {
				role = *r.role
			}
			if isPrimary && parent == nil && role == folders.Inbox {
				seg = "INBOX"
			} else if isPrimary && parent == nil && strings.EqualFold(seg, "INBOX") {
				seg += "_" // only the inbox is INBOX
			} else if isPrimary && parent == nil && seg == sharedRoot {
				seg += "_"
			}
			m := &mbox{
				name: path + seg, segment: seg, acct: a, folder: r.id, parent: parent, role: role, primary: isPrimary,
				children: len(kids[r.id]) > 0, total: r.total, unread: r.unread, uidNext: r.uidNext, uidValidity: r.uidValidity,
			}
			t.add(m)
			walk(kids[r.id], m, m.name+string(delim))
		}
	}
	walk(roots, nil, prefix)
}

// folders lists an account's folders with their counts and counters,
// creating the standard ones for a mailbox that has none yet.
func (s *session) folders(ctx context.Context, a *jmap.Account) ([]folderRow, error) {
	var out []folderRow
	err := s.srv.o.Store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		for attempt := 0; ; attempt++ {
			rows, err := tx.Query(ctx, `SELECT f.id, f.parent_id, f.name, f.role, coalesce(c.total, 0), coalesce(c.unread, 0),
					coalesce(u.uid_next, 1), coalesce(u.uidvalidity, 1)
				FROM folders f LEFT JOIN folder_counts c ON c.folder_id = f.id LEFT JOIN imap_folder_uids u ON u.folder_id = f.id
				WHERE f.mailbox_id = $1 ORDER BY f.sort_order, f.name, f.id`, a.ID)
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (folderRow, error) {
				var f folderRow
				err := r.Scan(&f.id, &f.parent, &f.name, &f.role, &f.total, &f.unread, &f.uidNext, &f.uidValidity)
				return f, err
			})
			if err != nil {
				return err
			}
			if len(out) > 0 || attempt > 0 {
				return nil
			}
			if err := folders.Ensure(ctx, dbgen.New(tx), a.TenantID, a.ID); err != nil {
				return err
			}
		}
	})
	return out, err
}

// split finds where a new mailbox name would go: the account, the deepest
// existing folder above it (nil for the account's top) and the names of
// the levels still to create.
func (t *tree) split(name string) (*jmap.Account, *mbox, []string, error) {
	name = canonical(strings.TrimSuffix(name, string(delim)))
	var acct *jmap.Account
	rest := name
	if strings.HasPrefix(name, sharedRoot+string(delim)) {
		for _, m := range t.list {
			if m.acct != nil && !m.selectable() && strings.HasPrefix(name, m.name+string(delim)) {
				acct, rest = m.acct, name[len(m.name)+1:]
				break
			}
		}
		if acct == nil {
			return nil, nil, nil, noErr(imap.ResponseCodeCannot, "Mailboxes can only be created inside a mailbox you can open")
		}
	} else {
		acct = t.primary
		if acct == nil || name == sharedRoot {
			return nil, nil, nil, noErr(imap.ResponseCodeCannot, "No mailbox to create it in")
		}
	}
	prefix := t.prefix(acct)
	parts := strings.Split(rest, string(delim))
	var parent *mbox
	i := 0
	for ; i < len(parts); i++ {
		m := t.byName[prefix+strings.Join(parts[:i+1], string(delim))]
		if m == nil || !m.selectable() {
			break
		}
		parent = m
	}
	for _, p := range parts[i:] {
		if p == "" {
			return nil, nil, nil, noErr(imap.ResponseCodeCannot, "Mailbox names cannot have empty levels")
		}
	}
	return acct, parent, parts[i:], nil
}
