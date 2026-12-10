package importer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// errLogin means the server refused the user name or password.
var errLogin = errors.New("login refused")

// imapSource is an open, signed-in connection to the source server.
type imapSource struct {
	c     *imapclient.Client
	gmail bool
}

func (s *Service) connectIMAP(ctx context.Context, host string, port int, security, username, password string) (*imapSource, error) {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, err := s.dial(dctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	// Bounds every command of this run; renewed by keepAlive.
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	tlsConf := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if s.tlsRoots != nil {
		tlsConf.RootCAs = s.tlsRoots
	}
	opts := &imapclient.Options{TLSConfig: tlsConf}
	var c *imapclient.Client
	switch security {
	case "starttls":
		c, err = imapclient.NewStartTLS(conn, opts)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("starttls: %w", err)
		}
	default:
		tc := tls.Client(conn, tlsConf)
		if err := tc.HandshakeContext(dctx); err != nil {
			conn.Close()
			return nil, fmt.Errorf("tls: %w", err)
		}
		c = imapclient.New(tc, opts)
	}
	src := &imapSource{c: c}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	go func() {
		<-c.Closed()
		stop()
	}()
	src.keepAlive(conn)
	if err := c.Login(username, password).Wait(); err != nil {
		c.Close()
		var ie *imap.Error
		if errors.As(err, &ie) && ie.Type == imap.StatusResponseTypeNo {
			return nil, errLogin
		}
		return nil, fmt.Errorf("login: %w", err)
	}
	caps := c.Caps()
	src.gmail = caps.Has("X-GM-EXT-1")
	return src, nil
}

// keepAlive moves the connection's deadline forward while it is in use.
func (src *imapSource) keepAlive(conn net.Conn) {
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-src.c.Closed():
				return
			case <-t.C:
				_ = conn.SetDeadline(time.Now().Add(time.Minute))
			}
		}
	}()
}

func (src *imapSource) close() {
	_ = src.c.Logout().Wait()
	src.c.Close()
}

// imapCursor is how far an IMAP import got.
type imapCursor struct {
	Planned bool              `json:"planned"`
	Folders []imapFolderState `json:"folders"`
}

type imapFolderState struct {
	imapFolder
	Role        string   `json:"role,omitempty"`
	Path        []string `json:"path,omitempty"`
	UIDValidity uint32   `json:"uidvalidity"`
	LastUID     uint32   `json:"last_uid"`
	Done        bool     `json:"done"`
}

func (f *imapFolderState) place() placement { return placement{Role: f.Role, Path: f.Path} }

// plan lists the source folders in copy order and counts their messages.
func (src *imapSource) plan() ([]imapFolderState, int, error) {
	opts := &imap.ListOptions{}
	if src.c.Caps().Has(imap.CapSpecialUse) {
		opts.ReturnSpecialUse = true
	}
	list, err := src.c.List("", "*", opts).Collect()
	if err != nil {
		return nil, 0, fmt.Errorf("list folders: %w", err)
	}
	// Gmail announces itself with X-GM-EXT-1, and always has a [Gmail]
	// folder ([Google Mail] in some countries).
	for _, l := range list {
		if gmailRoot(l.Mailbox) != "" {
			src.gmail = true
		}
	}
	var folders []imapFolder
	for _, l := range list {
		if f, ok := planFolder(l, src.gmail); ok {
			folders = append(folders, f)
		}
	}
	slices.SortStableFunc(folders, func(a, b imapFolder) int { return a.Order - b.Order })
	var out []imapFolderState
	total := 0
	for _, f := range folders {
		st, err := src.c.Status(f.Name, &imap.StatusOptions{NumMessages: true}).Wait()
		if err != nil {
			return nil, 0, fmt.Errorf("status %q: %w", f.Name, err)
		}
		if st.NumMessages != nil {
			total += int(*st.NumMessages)
		}
		out = append(out, imapFolderState{imapFolder: f, Role: f.Place.Role, Path: f.Place.Path})
	}
	return out, total, nil
}

// imapBatch is how many messages are fetched at once.
const imapBatch = 25

// sink receives what an import reads: file stores a message, done
// records an outcome (after the cursor moved past it), and more says
// whether this run may go on.
type sink interface {
	file(item) (outcome, error)
	done(outcome) error
	more() bool
}

// copyFolder copies one folder's messages after LastUID, in UID order.
// finished is false when the run stopped before the end of the folder.
func (src *imapSource) copyFolder(f *imapFolderState, out sink) (finished bool, err error) {
	sel, err := src.c.Select(f.Name, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		var ie *imap.Error
		if errors.As(err, &ie) {
			// The folder is gone since planning: nothing left to copy.
			return true, nil
		}
		return false, fmt.Errorf("select %q: %w", f.Name, err)
	}
	if sel.UIDValidity != f.UIDValidity {
		// UIDs were reassigned: start over; duplicates are skipped.
		f.UIDValidity, f.LastUID = sel.UIDValidity, 0
	}
	if sel.NumMessages == 0 {
		return true, nil
	}
	var set imap.UIDSet
	set.AddRange(imap.UID(f.LastUID+1), 0)
	found, err := src.c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{set}}, nil).Wait()
	if err != nil {
		return false, fmt.Errorf("search %q: %w", f.Name, err)
	}
	var uids []imap.UID
	for _, u := range found.AllUIDs() {
		// "n:*" includes the last message even when its UID is below n.
		if uint32(u) > f.LastUID {
			uids = append(uids, u)
		}
	}
	slices.Sort(uids)
	label := ""
	if f.Label {
		label = labelKeyword(strings.Join(f.Path, "/"))
	}
	for len(uids) > 0 {
		batch := uids[:min(imapBatch, len(uids))]
		uids = uids[len(batch):]
		// Sizes and flags first, so oversized messages are never downloaded.
		meta, err := src.c.Fetch(imap.UIDSetNum(batch...), &imap.FetchOptions{UID: true, Flags: true, RFC822Size: true, InternalDate: true}).Collect()
		if err != nil {
			return false, fmt.Errorf("fetch %q: %w", f.Name, err)
		}
		slices.SortFunc(meta, func(a, b *imapclient.FetchMessageBuffer) int { return int(a.UID) - int(b.UID) })
		deleted := func(m *imapclient.FetchMessageBuffer) bool { return slices.Contains(m.Flags, imap.FlagDeleted) }
		var want []imap.UID
		for _, m := range meta {
			if m.RFC822Size <= MaxMessageBytes && !deleted(m) {
				want = append(want, m.UID)
			}
		}
		bodies := map[imap.UID][]byte{}
		if len(want) > 0 {
			got, err := src.c.Fetch(imap.UIDSetNum(want...), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
			if err != nil {
				return false, fmt.Errorf("fetch %q: %w", f.Name, err)
			}
			for _, m := range got {
				if len(m.BodySection) > 0 {
					bodies[m.UID] = m.BodySection[0].Bytes
				}
			}
		}
		for _, m := range meta {
			var o outcome
			switch {
			case deleted(m):
				o = skipped
			case bodies[m.UID] == nil:
				o = rejected
			default:
				o, err = out.file(item{Raw: bodies[m.UID], Place: f.place(), Keywords: flagKeywords(m.Flags), Received: m.InternalDate, Label: label})
				if err != nil {
					return false, err
				}
			}
			f.LastUID = uint32(m.UID)
			if err := out.done(o); err != nil {
				return false, err
			}
		}
		// Checked after a batch, so every run makes progress.
		if len(uids) > 0 && !out.more() {
			return false, nil
		}
	}
	return true, nil
}
