//go:build integration

package api

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

// The performance acceptance tests need several minutes and a quiet
// machine, so they run only with MAILSAIL_PERF=1 (make test-perf). The
// spec's baseline is one machine with 2 vCPU and 4 GB running the app and
// PostgreSQL; docs/performance.md has the numbers measured.
func perfOnly(t *testing.T) {
	if os.Getenv("MAILSAIL_PERF") != "1" {
		t.Skip("performance test: set MAILSAIL_PERF=1")
	}
}

// vocabulary is what seeded mail is written in: frequent words first, so
// that a skewed pick gives common and rare words like real text.
var vocabulary = strings.Fields(`
the to and of a in for is on that with you this be it are we as at your have from or will by can our
not about all more please team meeting new time project update today week next thanks report review
invoice order account payment schedule call question client budget plan design release draft notes
contract proposal agenda office travel flight hotel booking delivery shipment quote price sales
marketing support ticket issue bug feature deadline launch campaign newsletter offer discount event
conference workshop training interview candidate offer salary holiday vacation party lunch dinner
coffee birthday family photos weekend garden harbour bakery bread recipe kitchen school homework
exam library museum concert ticket football tennis running cycling hiking mountain lake river ocean
island ferry station train airport taxi parking permit insurance claim doctor dentist pharmacy
appointment prescription bank statement transfer receipt refund warranty repair plumber electrician
roof window door paint furniture sofa lamp carpet curtain mirror shelf drawer garage bicycle scooter
quarterly annual forecast revenue margin expenses audit compliance policy security password backup
server database network outage incident postmortem migration upgrade deployment rollback staging
analytics dashboard metrics survey feedback interview roadmap milestone sprint retrospective standup
onboarding offboarding benefits pension payroll timesheet overtime approval signature scan attachment
spreadsheet presentation slides document folder archive calendar reminder invitation confirmation
cancellation reschedule postpone urgent important optional fyi followup reminder overdue pending
approved rejected shipped delivered returned lost found broken fixed tested merged reviewed blocked
amsterdam berlin lisbon madrid paris rome vienna prague warsaw oslo stockholm helsinki dublin london
toronto vancouver montreal boston chicago denver seattle austin miami tokyo osaka seoul taipei
shanghai beijing singapore sydney melbourne auckland nairobi cairo lagos johannesburg santiago lima`)

// seedRealistic adds n messages to the address's inbox in batches: each
// with a subject of 5 and a preview of 25 words drawn with a skew, a
// sender among 2,000 and a reference number shared by about 20 messages.
func (e *env) seedRealistic(address string, n int) {
	e.t.Helper()
	ctx := context.Background()
	e.deliver("From: Seed <seed@example.org>\r\nTo: "+address+"\r\nSubject: seed\r\n\r\nseed\r\n", address)
	const batch = 100_000
	for from := 0; from < n; from += batch {
		size := min(batch, n-from)
		_, err := e.store.Pool().Exec(ctx, `
			WITH box AS (
				SELECT b.id AS mailbox_id, b.tenant_id, f.id AS folder_id, m.raw_blob_id
				FROM mailboxes b JOIN folders f ON f.mailbox_id = b.id AND f.role = 'inbox'
				JOIN messages m ON m.mailbox_id = b.id
				WHERE b.address = $1 LIMIT 1
			), rows AS (
				SELECT g, gen_random_uuid() AS thread_id, now() - make_interval(secs => g * 30) AS at,
					(SELECT string_agg(($4::text[])[1 + floor(cardinality($4::text[]) * power(random(), 2.5))::int], ' ')
					 FROM generate_series(1, 5 + (g % 1) * 0)) AS subject,
					(SELECT string_agg(($4::text[])[1 + floor(cardinality($4::text[]) * power(random(), 2.5))::int], ' ')
					 FROM generate_series(1, 25 + (g % 1) * 0)) AS preview
				FROM generate_series($2::int + 1, $2::int + $3::int) g
			), th AS (
				INSERT INTO threads (id, tenant_id, mailbox_id, subject_norm, last_message_at)
				SELECT r.thread_id, box.tenant_id, box.mailbox_id, r.subject, r.at FROM rows r, box
			)
			INSERT INTO messages (id, tenant_id, mailbox_id, folder_id, thread_id, message_id_hdr, from_addr, from_name, to_addrs,
				subject, preview, size, keywords, received_at, sent_at, raw_blob_id, search_tsv)
			SELECT gen_random_uuid(), box.tenant_id, box.mailbox_id, box.folder_id, r.thread_id, 'perf-' || r.g || '@example.org',
				'sender' || (r.g % 2000) || '@example.org', 'Sender ' || (r.g % 2000), jsonb_build_array(jsonb_build_object('email', $1::text)),
				r.subject || ' ref' || (r.g % 50000), r.preview, 5000,
				CASE WHEN r.g % 3 = 0 THEN '{}'::text[] ELSE '{$seen}'::text[] END, r.at, r.at, box.raw_blob_id,
				to_tsvector('simple', r.subject || ' ref' || (r.g % 50000) || ' Sender ' || (r.g % 2000) || ' ' || r.preview)
			FROM rows r, box`, address, from, size, vocabulary)
		if err != nil {
			e.t.Fatal(err)
		}
	}
	for _, q := range []string{`VACUUM ANALYZE messages`, `VACUUM ANALYZE threads`} {
		if _, err := e.store.Pool().Exec(ctx, q); err != nil {
			e.t.Fatal(err)
		}
	}
}

func p95(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[(len(s)*95+99)/100-1]
}

// Performance acceptance: with 1,000,000 messages in one mailbox, the
// message list's Email/query for 50 answers in p95 ≤ 150 ms and a search
// in p95 ≤ 500 ms. Timed end to end over HTTP, as the web client sends
// them (calculateTotal included).
func TestPerfMillionMessages(t *testing.T) {
	perfOnly(t)
	// MAILSAIL_PERF_DB names a PostgreSQL server of your own to seed into
	// (the database is left there to study query plans).
	server := os.Getenv("MAILSAIL_PERF_DB")
	if server == "" {
		server = testutil.StartPostgres(t).URL
	}
	w := newJMAPWorldOn(t, server)
	start := time.Now()
	w.e.seedRealistic(w.address, 1_000_000)
	t.Logf("seeded 1,000,000 messages in %v", time.Since(start).Round(time.Second))
	inbox := w.owner.roles(w.account)["inbox"]

	query := func(filter map[string]any, collapse bool, position int) (time.Duration, float64) {
		t.Helper()
		start := time.Now()
		res := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": filter,
			"sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}, "collapseThreads": collapse,
			"position": position, "limit": 50, "calculateTotal": true})
		d := time.Since(start)
		if len(res["ids"].([]any)) == 0 {
			t.Fatalf("no results for %v", filter)
		}
		return d, res["total"].(float64)
	}

	// The list: the first pages, as people scroll, threaded and not.
	for _, collapse := range []bool{true, false} {
		query(map[string]any{"inMailbox": inbox}, collapse, 0) // warm up
		var ds []time.Duration
		for i := range 60 {
			d, total := query(map[string]any{"inMailbox": inbox}, collapse, (i%20)*50)
			if total < 1_000_000 {
				t.Fatalf("total %v", total)
			}
			ds = append(ds, d)
		}
		t.Logf("Email/query, collapseThreads=%v: p95 %v", collapse, p95(ds))
		if p95(ds) > 150*time.Millisecond {
			t.Errorf("Email/query, collapseThreads=%v: p95 %v > 150 ms", collapse, p95(ds))
		}
	}
	// Far down the list it is slower; logged, not part of the target.
	d, _ := query(map[string]any{"inMailbox": inbox}, true, 900_000)
	t.Logf("Email/query at position 900,000: %v", d)

	// Searches: common, ordinary and rare words, a sender, two words.
	searches := []string{"meeting", "invoice", "harbour", "lisbon", "ref4242", "Sender 1234", "project update", "flight hotel", "budget", "refund"}
	for _, q := range searches {
		query(map[string]any{"text": q}, true, 0) // warm up
	}
	var ds []time.Duration
	for i := range 60 {
		q := searches[i%len(searches)]
		d, total := query(map[string]any{"text": q}, true, 0)
		if i < len(searches) {
			t.Logf("search %q: %v, %v matches", q, d, total)
		}
		ds = append(ds, d)
	}
	t.Logf("search: p95 %v", p95(ds))
	if p95(ds) > 500*time.Millisecond {
		t.Errorf("search: p95 %v > 500 ms", p95(ds))
	}
}

// newJMAPWorldOn is newJMAPWorld on a database of the test's own.
func newJMAPWorldOn(t *testing.T, serverURL string) *jmapWorld {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxConnect(ctx, serverURL)
	if err != nil {
		t.Fatal(err)
	}
	name := "perf_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Logf("database %s", name)
	e := newEnvOn(t, replaceDB(serverURL, name), t.TempDir())
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200)
	w := &jmapWorld{e: e, owner: owner, address: "harriet@northquay.co"}
	if err := e.store.Pool().QueryRow(ctx, `SELECT id FROM users WHERE email = 'owner@northquay.co'`).Scan(&w.ownerID); err != nil {
		t.Fatal(err)
	}
	var box struct{ ID uuid.UUID }
	owner.post("/admin/mailboxes", map[string]any{"address": w.address, "display_name": "Harriet Chen", "type": "personal", "user_id": w.ownerID}).
		want(200).decode(&box)
	w.account = box.ID.String()
	return w
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// Performance acceptance: 50 active users and 20,000 incoming mails a day
// keep the baseline machine (2 vCPU) below 50 % CPU on average. The app's
// share is this whole test process, load generator included, so the
// figure is an upper bound; the database's comes from its container.
// Mail arrives at 10× the daily rate, so the run can be short.
func TestPerfLoad(t *testing.T) {
	perfOnly(t)
	const users, factor = 50, 10
	duration := 2 * time.Minute
	if v := os.Getenv("MAILSAIL_PERF_SECONDS"); v != "" {
		n, _ := strconv.Atoi(v)
		duration = time.Duration(n) * time.Second
	}
	pg := testutil.StartPostgres(t)
	w := newJMAPWorldOn(t, pg.URL)
	e, owner := w.e, w.owner
	ctx := context.Background()

	type user struct {
		c       *client
		address string
		account string
		inbox   string
	}
	var people []user
	for i := range users {
		address := fmt.Sprintf("user%d@northquay.co", i)
		c, m := e.member(owner, fmt.Sprintf("login%d@northquay.co", i), "member")
		c.ip = fmt.Sprintf("198.51.100.%d", i+1)
		var box struct{ ID uuid.UUID }
		owner.post("/admin/mailboxes", map[string]any{"address": address, "display_name": fmt.Sprintf("User %d", i), "type": "personal", "user_id": m.ID}).
			want(200).decode(&box)
		e.seedRealistic(address, 5_000) // some history each
		people = append(people, user{c: c, address: address, account: box.ID.String(), inbox: c.roles(box.ID.String())["inbox"]})
	}
	recipients := make([]inbound.Recipient, len(people))
	for i, p := range people {
		r, err := e.inbound.Resolve(ctx, p.address)
		if err != nil {
			t.Fatal(err)
		}
		recipients[i] = r
	}
	body := strings.Repeat("A line of an ordinary message about the harbour project and its budget.\r\n", 60)

	var mu sync.Mutex
	var failures []string
	var requests, delivered int
	fail := func(s string) {
		mu.Lock()
		if len(failures) < 10 {
			failures = append(failures, s)
		}
		mu.Unlock()
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	cpu0, db0 := cpuTime(), must(pg.CPUTime(ctx))
	started := time.Now()

	// Incoming mail: Poisson arrivals at factor × 20,000 a day.
	wg.Add(1)
	go func() {
		defer wg.Done()
		rate := float64(20_000*factor) / 86_400
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(time.Duration(rand.ExpFloat64() / rate * float64(time.Second))):
			}
			r := recipients[rand.IntN(len(recipients))]
			raw := fmt.Sprintf("From: Sender %d <sender%d@example.org>\r\nTo: %s\r\nSubject: Load message %d about the harbour\r\nMessage-ID: <load-%d@example.org>\r\nDate: %s\r\n\r\n%s",
				i, i%300, r.Address, i, i, time.Now().Format(time.RFC1123Z), body)
			if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: fmt.Sprintf("sender%d@example.org", i%300), Recipients: []inbound.Recipient{r}}, []byte(raw)); err != nil {
				fail("accept: " + err.Error())
			}
			mu.Lock()
			delivered++
			mu.Unlock()
		}
	}()

	// Each user: the list refreshes every 15 s, a message is opened every
	// 30 s, a search every 2 minutes, a mail sent every 5 minutes.
	for _, p := range people {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(15 * time.Second)
			defer tick.Stop()
			time.Sleep(time.Duration(rand.IntN(15_000)) * time.Millisecond)
			for n := 0; ; n++ {
				res := p.c.post("!/jmap/api", map[string]any{"using": allCaps, "methodCalls": []any{
					[]any{"Email/query", map[string]any{"accountId": p.account, "filter": map[string]any{"inMailbox": p.inbox},
						"sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}, "collapseThreads": true, "limit": 50, "calculateTotal": true}, "q"},
					[]any{"Email/get", map[string]any{"accountId": p.account, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
						"properties": []string{"threadId", "mailboxIds", "keywords", "receivedAt", "from", "subject", "preview"}}, "g"},
					[]any{"Mailbox/get", map[string]any{"accountId": p.account}, "m"},
				}})
				count := 1
				if res.Status != 200 {
					fail(fmt.Sprintf("list: %d %s", res.Status, res.Body))
				}
				if n%2 == 1 {
					r := p.c.post("!/jmap/api", map[string]any{"using": allCaps, "methodCalls": []any{
						[]any{"Email/query", map[string]any{"accountId": p.account, "filter": map[string]any{"inMailbox": p.inbox}, "limit": 1}, "q"},
						[]any{"Email/get", map[string]any{"accountId": p.account, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
							"fetchHTMLBodyValues": true, "properties": []string{"subject", "from", "htmlBody", "textBody", "bodyValues", "attachments"}}, "g"},
					}})
					count++
					if r.Status != 200 {
						fail(fmt.Sprintf("open: %d", r.Status))
					}
				}
				if n%8 == 7 {
					r := p.c.post("!/jmap/api", map[string]any{"using": allCaps, "methodCalls": []any{
						[]any{"Email/query", map[string]any{"accountId": p.account, "filter": map[string]any{"text": "budget"}, "collapseThreads": true, "limit": 50, "calculateTotal": true}, "q"},
					}})
					count++
					if r.Status != 200 {
						fail(fmt.Sprintf("search: %d", r.Status))
					}
				}
				if n%20 == 19 {
					r := p.c.post("/mail/send", map[string]any{"from": p.address, "to": []string{"someone@example.org"}, "subject": "Re: harbour", "text": body})
					count++
					if r.Status != 200 {
						fail(fmt.Sprintf("send: %d %s", r.Status, r.Body))
					}
				}
				mu.Lock()
				requests += count
				mu.Unlock()
				select {
				case <-stop:
					return
				case <-tick.C:
				}
			}
		}()
	}

	time.Sleep(duration)
	cpu1, db1 := cpuTime(), must(pg.CPUTime(ctx))
	wall := time.Since(started)
	close(stop)
	wg.Wait()

	app, dbCPU := cpu1-cpu0, db1-db0
	share := float64(app+dbCPU) / float64(2*wall) * 100
	t.Logf("%v with %d users: %d requests, %d mails in (%.1f/s, %d× the daily rate)", wall.Round(time.Second), users, requests, delivered, float64(delivered)/wall.Seconds(), factor)
	t.Logf("CPU: app %v, database %v → %.1f %% of 2 vCPU", app.Round(time.Millisecond), dbCPU.Round(time.Millisecond), share)
	if len(failures) > 0 {
		t.Errorf("failures: %v", failures)
	}
	if share >= 50 {
		t.Errorf("CPU %.1f %% ≥ 50 %%", share)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func pgxConnect(ctx context.Context, u string) (*pgx.Conn, error) { return pgx.Connect(ctx, u) }

// replaceDB points a connection URL at another database on the server.
func replaceDB(u, name string) string {
	p, err := url.Parse(u)
	if err != nil {
		panic(err)
	}
	p.Path = "/" + name
	return p.String()
}
