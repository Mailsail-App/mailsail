package importer

import (
	"encoding/base64"
	"mime"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/emersion/go-imap/v2"
)

// placement is where an imported message goes: a standard folder by role,
// or a folder path (created when missing) under the top level.
type placement struct {
	Role string
	Path []string
}

func (p placement) key() string {
	if p.Role != "" {
		return "role:" + p.Role
	}
	return "path:" + strings.Join(p.Path, "\x00")
}

// gmailLabels is a Google Takeout message's X-Gmail-Labels header, mapped:
// one folder for the message, its keywords, and whether to skip it.
type gmailLabels struct {
	Place    placement
	Keywords []string
	Skip     bool
}

// Gmail's system labels that pick the folder, strongest first.
var gmailRoles = []struct{ label, role string }{
	{"trash", "trash"}, {"spam", "junk"}, {"drafts", "drafts"}, {"draft", "drafts"},
	{"inbox", "inbox"}, {"sent", "sent"},
}

// mapGmailLabels maps a Takeout label header. The first system label (in
// the order above) or else the first user label picks the folder; every
// other label becomes a keyword. A message without any is archived.
func mapGmailLabels(header string) gmailLabels {
	var out gmailLabels
	labels := splitLabels(header)
	seen := true
	var user []string
	has := map[string]bool{}
	for _, l := range labels {
		lower := strings.ToLower(l)
		has[lower] = true
		switch lower {
		case "unread":
			seen = false
		case "opened", "archived":
		case "starred":
			out.Keywords = append(out.Keywords, "$flagged")
		case "important":
			out.Keywords = append(out.Keywords, "$important")
		case "chat":
			// Hangouts conversations are not mail.
			out.Skip = true
		default:
			if !slices.ContainsFunc(gmailRoles, func(r struct{ label, role string }) bool { return r.label == lower }) {
				user = append(user, l)
			}
		}
	}
	if seen {
		out.Keywords = append(out.Keywords, "$seen")
	}
	for _, r := range gmailRoles {
		if has[r.label] {
			out.Place = placement{Role: r.role}
			break
		}
	}
	if out.Place.Role == "" && len(user) > 0 {
		out.Place = placement{Path: labelPath(user[0])}
		user = user[1:]
	}
	if out.Place.Role == "" && out.Place.Path == nil {
		out.Place = placement{Role: "archive"}
	}
	if out.Place.Role == "drafts" {
		out.Keywords = append(out.Keywords, "$draft")
	}
	for _, l := range user {
		if k := labelKeyword(l); k != "" {
			out.Keywords = append(out.Keywords, k)
		}
	}
	return out
}

// splitLabels splits a comma-separated label list; labels with commas are
// quoted, and non-ASCII ones may be RFC 2047 encoded.
func splitLabels(header string) []string {
	if dec, err := new(mime.WordDecoder).DecodeHeader(header); err == nil {
		header = dec
	}
	var out []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		if l := strings.TrimSpace(cur.String()); l != "" {
			out = append(out, l)
		}
		cur.Reset()
	}
	for _, r := range header {
		switch {
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// labelPath splits a nested label ("Work/Projects") into folder names.
func labelPath(label string) []string {
	var out []string
	for _, p := range strings.Split(label, "/") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, truncate(p, 200))
		}
	}
	if len(out) == 0 {
		return []string{"Imported"}
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// labelKeyword turns a label or folder name into a JMAP keyword: lower
// case, spaces as underscores, and anything outside printable ASCII in
// IMAP's modified UTF-7, so labels in any language survive.
func labelKeyword(label string) string {
	label = strings.ToLower(strings.TrimSpace(label))
	var b strings.Builder
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		units := utf16.Encode(run)
		buf := make([]byte, 0, len(units)*2)
		for _, u := range units {
			buf = append(buf, byte(u>>8), byte(u))
		}
		enc := base64.RawStdEncoding.EncodeToString(buf)
		b.WriteString("&" + strings.ReplaceAll(enc, "/", ",") + "-")
		run = run[:0]
	}
	for _, r := range label {
		switch {
		case r == ' ' || strings.ContainsRune(`()]{%*"\`, r):
			flush()
			b.WriteByte('_')
		case r == '&':
			flush()
			b.WriteString("&-")
		case r > 0x20 && r < 0x7f:
			flush()
			b.WriteRune(r)
		default:
			run = append(run, r)
		}
	}
	flush()
	k := b.String()
	if k == "" || strings.HasPrefix(k, "$") || len(k) > 255 {
		return ""
	}
	return k
}

// flagKeywords maps IMAP flags to JMAP keywords. System flags map to their
// JMAP names; other keywords are kept when valid; \Deleted and \Recent are
// dropped (deleted messages are skipped before this).
func flagKeywords(flags []imap.Flag) []string {
	var out []string
	for _, f := range flags {
		switch strings.ToLower(string(f)) {
		case `\seen`:
			out = append(out, "$seen")
		case `\flagged`:
			out = append(out, "$flagged")
		case `\answered`:
			out = append(out, "$answered")
		case `\draft`:
			out = append(out, "$draft")
		case "$forwarded":
			out = append(out, "$forwarded")
		case "$important":
			out = append(out, "$important")
		default:
			s := string(f)
			if strings.HasPrefix(s, `\`) || strings.HasPrefix(s, "$") {
				continue
			}
			if k := labelKeyword(s); k != "" {
				out = append(out, k)
			}
		}
	}
	return out
}

// folderRoles are common names of standard folders, for servers that do
// not announce SPECIAL-USE.
var folderRoles = map[string]string{
	"inbox": "inbox",
	"sent":  "sent", "sent items": "sent", "sent messages": "sent", "sent mail": "sent", "已发送": "sent", "已发送邮件": "sent",
	"drafts": "drafts", "draft": "drafts", "草稿": "drafts", "草稿箱": "drafts",
	"junk": "junk", "spam": "junk", "junk e-mail": "junk", "junk email": "junk", "bulk mail": "junk", "垃圾邮件": "junk",
	"trash": "trash", "deleted items": "trash", "deleted messages": "trash", "bin": "trash", "已删除": "trash", "已删除邮件": "trash",
	"archive": "archive", "archives": "archive", "all mail": "archive", "归档": "archive",
}

// imapFolder is one folder of the source server and where its mail goes.
type imapFolder struct {
	Name  string    `json:"name"`
	Place placement `json:"-"`
	// Label is true for a Gmail label folder: a message already copied
	// from another folder gets the label as a keyword instead.
	Label bool `json:"label,omitempty"`
	Order int  `json:"-"`
}

// planFolder decides what to do with a listed folder; ok is false for
// folders to leave out (not selectable, or Gmail's virtual views).
func planFolder(l *imap.ListData, gmail bool) (imapFolder, bool) {
	attrs := map[imap.MailboxAttr]bool{}
	for _, a := range l.Attrs {
		attrs[imap.MailboxAttr(strings.ToLower(string(a)))] = true
	}
	low := func(a imap.MailboxAttr) imap.MailboxAttr { return imap.MailboxAttr(strings.ToLower(string(a))) }
	if attrs[low(imap.MailboxAttrNoSelect)] || attrs[low(imap.MailboxAttrNonExistent)] ||
		attrs[low(imap.MailboxAttrFlagged)] || attrs[low(imap.MailboxAttrImportant)] {
		return imapFolder{}, false
	}
	f := imapFolder{Name: l.Mailbox}
	special := map[imap.MailboxAttr]string{
		low(imap.MailboxAttrSent): "sent", low(imap.MailboxAttrDrafts): "drafts", low(imap.MailboxAttrJunk): "junk",
		low(imap.MailboxAttrTrash): "trash", low(imap.MailboxAttrArchive): "archive", low(imap.MailboxAttrAll): "archive",
	}
	// Copy order: standard folders first, so a message in several folders
	// (Gmail labels) lands in the most meaningful one; All Mail last.
	order := map[string]int{"inbox": 0, "sent": 1, "drafts": 2, "junk": 3, "trash": 4, "archive": 6}
	for a, role := range special {
		if attrs[a] {
			f.Place = placement{Role: role}
			f.Order = order[role]
			if a == low(imap.MailboxAttrAll) {
				f.Order = 7
			}
			return f, true
		}
	}
	segs := []string{l.Mailbox}
	if l.Delim != 0 {
		segs = strings.Split(l.Mailbox, string(l.Delim))
	}
	if strings.EqualFold(l.Mailbox, "INBOX") {
		f.Place = placement{Role: "inbox"}
		return f, true
	}
	// Subfolders of INBOX (Courier-style "INBOX.Work") become top-level.
	if len(segs) > 1 && strings.EqualFold(segs[0], "INBOX") {
		segs = segs[1:]
	}
	if gmail && len(segs) > 1 && gmailRoot(segs[0]) != "" {
		segs = segs[1:]
	}
	if len(segs) == 1 {
		if role, ok := folderRoles[strings.ToLower(segs[0])]; ok {
			f.Place = placement{Role: role}
			f.Order = order[role]
			return f, true
		}
	}
	var path []string
	for _, s := range segs {
		if s = strings.TrimSpace(s); s != "" {
			path = append(path, truncate(s, 200))
		}
	}
	if len(path) == 0 {
		return imapFolder{}, false
	}
	f.Place = placement{Path: path}
	f.Label = gmail
	f.Order = 5
	return f, true
}

// gmailRoot returns Gmail's system folder name if name is it or is in it.
func gmailRoot(name string) string {
	for _, root := range []string{"[Gmail]", "[Google Mail]"} {
		if name == root || strings.HasPrefix(name, root+"/") {
			return root
		}
	}
	return ""
}
