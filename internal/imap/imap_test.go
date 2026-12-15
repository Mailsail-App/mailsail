package imap

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/jmap"
)

func TestKeywordMapping(t *testing.T) {
	for flag, want := range map[imap.Flag]string{
		`\Seen`: "$seen", `\SEEN`: "$seen", `\Deleted`: "$deleted", `\Recent`: "", `\Other`: "",
		"$Forwarded": "$forwarded", "Junk": "$junk", "NonJunk": "$notjunk", "Work": "work",
		"$snoozed": "", "bad(name": "", "": "",
	} {
		if got := keyword(flag); got != want {
			t.Errorf("keyword(%q) = %q, want %q", flag, got, want)
		}
	}
	got := flags([]string{"$seen", "$flagged", "$junk", "work", "$snoozed"})
	if fmt.Sprint(got) != `[\Seen \Flagged $Junk work $snoozed]` {
		t.Errorf("flags = %v", got)
	}
}

func TestApplyStore(t *testing.T) {
	cur := []string{"$seen", "$snoozed", "work"}
	cases := []struct {
		op          imap.StoreFlagsOp
		list        []imap.Flag
		add, remove string
	}{
		{imap.StoreFlagsAdd, []imap.Flag{imap.FlagSeen, imap.FlagFlagged}, "[$flagged]", "[]"},
		{imap.StoreFlagsDel, []imap.Flag{imap.FlagSeen, imap.FlagDraft}, "[]", "[$seen]"},
		// FLAGS replaces everything but what Mailsail keeps for itself.
		{imap.StoreFlagsSet, []imap.Flag{imap.FlagAnswered}, "[$answered]", "[$seen work]"},
		{imap.StoreFlagsSet, []imap.Flag{"$snoozed"}, "[]", "[$seen work]"},
	}
	for _, c := range cases {
		add, remove := applyStore(cur, c.op, c.list)
		if fmt.Sprint(add) != c.add || fmt.Sprint(remove) != c.remove {
			t.Errorf("%v %v: add %v remove %v", c.op, c.list, add, remove)
		}
	}
}

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"inbox": "INBOX", "Inbox/Work": "INBOX/Work", "INBOXES": "INBOXES", "Sent": "Sent", "inbox2/x": "inbox2/x",
	} {
		if got := canonical(in); got != want {
			t.Errorf("canonical(%q) = %q", in, got)
		}
	}
}

func TestTreeNames(t *testing.T) {
	str := func(s string) *string { return &s }
	own := &jmap.Account{ID: uuid.New(), Address: "harriet@northquay.co"}
	team := &jmap.Account{ID: uuid.New(), Address: "team@northquay.co"}
	inbox, work, shared := uuid.New(), uuid.New(), uuid.New()
	tr := &tree{byName: map[string]*mbox{}, primary: own}
	tr.addFolders(own, "", []folderRow{
		{id: inbox, name: "Inbox", role: str("inbox")},
		{id: work, parent: &inbox, name: "Work/Clients"},
		{id: uuid.New(), name: "Sent", role: str("sent")},
		{id: uuid.New(), name: "inbox"}, // not the inbox
		{id: uuid.New(), name: sharedRoot},
		{id: uuid.New(), name: "Sent"}, // a second folder with the same name
	})
	tr.addFolders(team, tr.prefix(team), []folderRow{{id: shared, name: "Inbox", role: str("inbox")}})
	var names []string
	for _, m := range tr.list {
		names = append(names, m.name)
	}
	want := "[INBOX INBOX/Work_Clients Sent inbox_ Shared Mailboxes_ Sent (2) Shared Mailboxes/team@northquay.co/Inbox]"
	if fmt.Sprint(names) != want {
		t.Errorf("names %v\nwant  %v", names, want)
	}
	if m := tr.find("inbox/work_clients"); m != nil {
		t.Errorf("only INBOX ignores case: %v", m.name)
	}
	if m := tr.find("Inbox/Work_Clients"); m == nil || m.folder != work {
		t.Errorf("find INBOX child: %v", m)
	}
	if !tr.find("INBOX").children || tr.find("Sent").children {
		t.Error("children")
	}
	sent := tr.find("Sent")
	if attrs := sent.attrs(nil); fmt.Sprint(attrs) != `[\Subscribed \HasNoChildren \Sent]` {
		t.Errorf("Sent attrs %v", attrs)
	}
	// Placeholders for the levels above shared folders are added by
	// loadTree; split finds where a new name goes.
	tr.add(&mbox{name: sharedRoot, children: true})
	tr.add(&mbox{name: sharedRoot + "/team@northquay.co", acct: team, children: true})
	acct, parent, levels, err := tr.split("INBOX/Work_Clients/2026/Q1")
	if err != nil || acct != own || parent.folder != work || fmt.Sprint(levels) != "[2026 Q1]" {
		t.Errorf("split: %v %v %v %v", acct, parent, levels, err)
	}
	acct, parent, levels, err = tr.split("Shared Mailboxes/team@northquay.co/Projects")
	if err != nil || acct != team || parent != nil || fmt.Sprint(levels) != "[Projects]" {
		t.Errorf("split shared: %v %v %v %v", acct, parent, levels, err)
	}
	if _, _, _, err := tr.split("Shared Mailboxes/nobody@example.org/X"); err == nil {
		t.Error("created in a mailbox the user cannot open")
	}
	if _, _, _, err := tr.split("A//B"); err == nil {
		t.Error("empty level")
	}
}

func TestResolve(t *testing.T) {
	v := &view{uids: []imap.UID{2, 5, 9, 12}, gone: map[imap.UID]bool{9: true}}
	got := func(set imap.NumSet) string {
		var out []string
		for _, e := range v.resolve(set) {
			out = append(out, fmt.Sprintf("%d:%d", e.seq, e.uid))
		}
		return fmt.Sprint(out)
	}
	if s := got(imap.SeqSet{{Start: 2, Stop: 0}}); s != "[2:5 4:12]" {
		t.Errorf("2:* = %s", s)
	}
	if s := got(imap.UIDSet{{Start: 3, Stop: 10}}); s != "[2:5]" {
		t.Errorf("UID 3:10 = %s", s)
	}
	if s := got(imap.UIDSet{{Start: 0, Stop: 0}}); s != "[4:12]" {
		t.Errorf("UID * = %s", s)
	}
	if s := got(imap.SeqSet{{Start: 9, Stop: 20}}); s != "[]" {
		t.Errorf("out of range = %s", s)
	}
	v.searchRes = imap.UIDSetNum(2, 12)
	if s := got(imap.SearchRes()); s != "[1:2 4:12]" {
		t.Errorf("$ = %s", s)
	}
	if v.seq(9) != 3 || v.seq(10) != 0 {
		t.Error("seq")
	}
}

func writeCert(t *testing.T, dir, name string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A renewed certificate is served without a restart.
func TestTLSConfigReloads(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "old.example")
	cfg, err := TLSConfig(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	name := func() string {
		c, err := cfg.GetCertificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(c.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return leaf.Subject.CommonName
	}
	if n := name(); n != "old.example" {
		t.Fatal(n)
	}
	writeCert(t, dir, "new.example")
	later := time.Now().Add(time.Minute)
	_ = os.Chtimes(filepath.Join(dir, "cert.pem"), later, later)
	if n := name(); n != "old.example" {
		t.Errorf("checked again within the minute: %s", n)
	}
	certCheck = 0
	defer func() { certCheck = time.Minute }()
	if n := name(); n != "new.example" {
		t.Errorf("after renewal: %s", n)
	}
	if _, err := TLSConfig(filepath.Join(dir, "missing.pem"), filepath.Join(dir, "key.pem")); err == nil {
		t.Error("a missing certificate loaded")
	}
}

type fakeAuth struct{}

func (fakeAuth) VerifyAppPassword(_ context.Context, email, secret string, _ auth.Meta) (*auth.Identity, error) {
	if secret == "slow" {
		return nil, auth.ErrRateLimited
	}
	return nil, auth.ErrInvalidCredentials
}

// Without TLS there is no signing in; after STARTTLS there is, and a
// wrong password says so.
func TestSignInNeedsTLS(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "imap.example")
	cfg, err := TLSConfig(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Auth: fakeAuth{}, TLS: cfg})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	c, err := imapclient.DialInsecure(ln.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	caps := c.Caps()
	if !caps.Has(imap.CapStartTLS) || !caps.Has(imap.CapLoginDisabled) {
		t.Errorf("plain caps: %v", caps)
	}
	if err := c.Login("a@b.c", "msap_x").Wait(); err == nil {
		t.Error("signed in without TLS")
	}

	sc, err := imapclient.DialStartTLS(ln.Addr().String(), &imapclient.Options{TLSConfig: &tls.Config{InsecureSkipVerify: true}}) //nolint:gosec // test certificate
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	if !sc.Caps().Has(imap.Cap("AUTH=PLAIN")) {
		t.Errorf("TLS caps: %v", sc.Caps())
	}
	err = sc.Login("a@b.c", "msap_wrong").Wait()
	if err == nil || !strings.Contains(err.Error(), "AUTHENTICATIONFAILED") {
		t.Errorf("wrong password: %v", err)
	}
	if err := sc.Login("a@b.c", "slow").Wait(); err == nil || !strings.Contains(err.Error(), "UNAVAILABLE") {
		t.Errorf("rate limited: %v", err)
	}
}

// A connection that stays silent is closed.
func TestIdleTimeout(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := IdleTimeout(raw).(idleListener); !ok {
		t.Fatal("IdleTimeout does not wrap the listener")
	}
	ln := idleListener{raw, 50 * time.Millisecond}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		buf := make([]byte, 8)
		n, _ := c.Read(buf) // within the timeout
		if string(buf[:n]) != "hi" {
			done <- fmt.Errorf("read %q", buf[:n])
			return
		}
		_, err = c.Read(buf) // nothing more comes
		done <- err
	}()
	c, err := net.Dial("tcp", raw.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("hi"))
	select {
	case err := <-done:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Errorf("silent connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the silent connection stayed open")
	}
}
