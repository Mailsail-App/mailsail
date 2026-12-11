# Performance

The spec's targets are for one machine with 2 vCPU and 4 GB running the app
and PostgreSQL. Each has an automated test (`make test-perf`, about
15 minutes, Docker needed); they also run weekly in CI
(`.github/workflows/perf.yml`). GitHub's runners are not the baseline
machine, so read the logged numbers there, not only whether they pass.

| Target | Test | Measured (2026-12-11, laptop, PostgreSQL 16 in Docker) |
| --- | --- | --- |
| 1,000,000 messages in one mailbox: `Email/query` for 50, p95 ≤ 150 ms | `TestPerfMillionMessages` | 6 ms threaded, 4 ms not |
| Same mailbox: full-text search, p95 ≤ 500 ms | `TestPerfMillionMessages` | 281 ms (rare words ~5 ms; words in 140,000 messages ~270 ms) |
| 50 active users, 20,000 mails a day: CPU < 50 % on average | `TestPerfLoad` | 7.2 % of 2 vCPU at 10× the mail rate |
| Idle server process ≤ 150 MB | `TestIdleMemory` | 56 MB resident |

The numbers are timed end to end over HTTP, with the requests the web
client sends (`calculateTotal` included). The search mixes common, ordinary
and rare words, a sender and two-word queries. The load test's CPU figure
counts the whole test process (server and load generator) plus the
database container, so it is an upper bound.

## How it is fast

- **Counts are kept, not counted.** `folder_counts` holds each folder's
  messages, unread messages, threads and unread threads, updated by
  statement-level triggers on `messages` (one update per statement, also
  for bulk changes). Mailbox lists and the message list's total read it.
- **Search can use the text index.** With row-level security PostgreSQL
  will not use an index for a condition that is not leakproof, and the text
  match is not, so a rare word made it read the whole mailbox. Text
  searches run in `search_message_ids` and `search_message_count`, which
  run as the database owner but confine themselves to the caller's
  workspace (the same setting the policies use) and one mailbox, and
  return only ids and counts; reading the messages still goes through the
  policies. Each search is planned with its words, so a rare word uses the
  index and a common one walks the date order.
- Far down a very large list (position 900,000) a page takes about 1.5 s;
  people scroll, and the client asks for the next 50, so this is not a
  target.

## Tuning PostgreSQL

The measurements above use PostgreSQL's defaults (128 MB shared buffers).
On a dedicated 4 GB machine, `shared_buffers = 1GB` and
`effective_cache_size = 3GB` keep more of a large mailbox in memory.
