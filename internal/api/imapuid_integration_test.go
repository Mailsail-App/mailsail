//go:build integration

package api

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// uids returns the UIDs of a folder's messages, lowest first, with the
// highest MODSEQ and the folder's next UID.
func (e *env) uids(folder string) (uids []int64, maxModseq, next int64) {
	e.t.Helper()
	ctx := context.Background()
	rows, err := e.store.Pool().Query(ctx, `SELECT uid, modseq FROM messages WHERE folder_id = $1 ORDER BY uid`, folder)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var u, m int64
		if err := rows.Scan(&u, &m); err != nil {
			e.t.Fatal(err)
		}
		uids = append(uids, u)
		maxModseq = max(maxModseq, m)
	}
	if err := e.store.Pool().QueryRow(ctx, `SELECT uid_next FROM imap_folder_uids WHERE folder_id = $1`, folder).Scan(&next); err != nil {
		e.t.Fatal(err)
	}
	return uids, maxModseq, next
}

// Every message has a UID in its folder that only grows: new mail and
// moved mail get the next one, a keyword change moves MODSEQ on, and
// numbers handed out in bulk or by concurrent writers never repeat.
func TestIMAPUIDs(t *testing.T) {
	w := newJMAPWorld(t)
	e, c := w.e, w.owner
	for i := range 3 {
		e.deliver(fmt.Sprintf("From: bob@example.org\r\nTo: harriet@northquay.co\r\nSubject: S%d\r\n\r\nBody\r\n", i), w.address)
	}
	roles := c.roles(w.account)
	inbox, archive := roles["inbox"], roles["archive"]
	got, _, next := e.uids(inbox)
	if fmt.Sprint(got) != "[1 2 3]" || next < 4 {
		t.Fatalf("inbox uids %v next %d", got, next)
	}
	var validity int64
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT uidvalidity FROM imap_folder_uids WHERE folder_id = $1`, archive).Scan(&validity); err != nil || validity < 1_700_000_000 {
		t.Fatalf("an empty folder has a UIDVALIDITY: %d %v", validity, err)
	}

	ids := c.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox}, "sort": []any{map[string]any{"property": "receivedAt", "isAscending": true}}})["ids"].([]any)
	_, before, _ := e.uids(inbox)
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[0].(string): map[string]any{"keywords/$seen": true}}})
	var uid, modseq int64
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT uid, modseq FROM messages WHERE id = $1`, ids[0]).Scan(&uid, &modseq); err != nil {
		t.Fatal(err)
	}
	if uid != 1 || modseq <= before {
		t.Errorf("after a keyword change: uid %d modseq %d (was at most %d)", uid, modseq, before)
	}

	// Moving gives a new UID in the folder moved to; moving back does not
	// reuse the old one.
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[1].(string): map[string]any{"mailboxIds": map[string]any{archive: true}}}})
	if got, _, _ := e.uids(archive); fmt.Sprint(got) != "[1]" {
		t.Errorf("archive uids %v", got)
	}
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[1].(string): map[string]any{"mailboxIds": map[string]any{inbox: true}}}})
	if got, _, _ := e.uids(inbox); len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] <= 3 {
		t.Errorf("inbox uids after moving back %v", got)
	}

	// One statement filing many messages, and writers racing each other.
	e.seedBulk(w.address, 3000)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.deliver(fmt.Sprintf("From: bob@example.org\r\nTo: harriet@northquay.co\r\nSubject: Race %d\r\n\r\nBody\r\n", i), w.address)
		}()
	}
	wg.Wait()
	var top int64
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got, top, next = e.uids(inbox); len(got) >= 3+1+3000+8 || time.Now().After(deadline) {
			break
		}
	}
	if len(got) != 3+1+3000+8 {
		t.Fatalf("%d messages", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i] == got[i-1] {
			t.Fatalf("uid %d twice", got[i])
		}
	}
	var modseqNext int64
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT modseq_next FROM imap_folder_uids WHERE folder_id = $1`, inbox).Scan(&modseqNext); err != nil {
		t.Fatal(err)
	}
	if got[len(got)-1] >= next || top >= modseqNext {
		t.Errorf("uid next %d / modseq next %d are not above uid %d / modseq %d", next, modseqNext, got[len(got)-1], top)
	}
}
