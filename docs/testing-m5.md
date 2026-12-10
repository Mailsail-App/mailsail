# M5 verification

Every item on M5's acceptance list has an automated test; the protocol
items are also checked by hand on real devices with the checklist below.

```sh
make test              # Go unit tests: recurrence, time zones, iTIP, feeds
make test-integration  # Go: CalDAV/CardDAV, scheduling, imports, isolation (needs Docker)
pnpm --dir web test    # web client: calendar layout and time zones, reminders, translations
make e2e               # Playwright: calendar, invitations, contacts against a full server
```

The DAV tests replay the request sequences of Apple Calendar, Thunderbird
and DAVx⁵ (with their user agents), and run a
third-party client library ([go-webdav](https://github.com/emersion/go-webdav))
against the server. Apple's CalDAVTester is not run.

| Acceptance criterion | Test |
| --- | --- |
| Discovery (`/.well-known/caldav`, `/.well-known/carddav`, current-user-principal, home sets) and sign-in with an app password | `TestCalDAVAppleCalendar` (Apple's discovery sequence), `TestDAVInteropGoWebDAV` |
| Two-way sync: PUT / GET / DELETE with ETags and If-Match, sync-collection, ctag | `TestCalDAVAppleCalendar`, `TestCardDAVSync`, `TestDAVInteropGoWebDAV` |
| Conformance: calendar-query with time ranges and expansion, calendar-multiget, free-busy, MKCALENDAR, extended MKCOL, PROPPATCH, errors and preconditions | `TestCalDAVRecurrenceQueries`, `TestCalDAVAppleCalendar`, `TestDAVAccessAndSharing` |
| Recurring events with exceptions and single-occurrence edits look the same in the web and in apps | `TestExpandAcrossDST`, `TestToDoAndOverridesOnly`, `TestEventsAPI` (an occurrence edited and deleted through the web API, read back over CalDAV); in the browser: `web/e2e/calendar.spec.ts` |
| Times across time zones | `TestZones`, `TestExpandAcrossDST` (New York weekly event across the DST change), `TestAllDayAndEndless`; layout in the browser's zone: `web/src/calendar/model.test.ts` |
| An external invitation shows Yes / Maybe / No; the reply goes through the relay in a form Google Calendar accepts | `TestSchedulingInvitee` (a Google Calendar invitation; the REPLY's method, the guest's answer and Google's UID checked at the relay), `TestAttendeeReplies`, `TestOccurrenceReply`; in the browser: `web/e2e/calendar.spec.ts` |
| Invitations sent from the web and from apps, updates and cancellations | `TestSchedulingOrganizer`, `TestOrganizerRequestAndUpdates`, `TestMergeAndCancel` |
| Importing Google `.ics` and `.vcf` exports | `TestImportsAndContactsAPI` (Google's own export format; importing twice updates), `web/e2e/calendar.spec.ts` |
| Contact management | `TestImportsAndContactsAPI`, `TestCardDAVSync`, `web/e2e/calendar.spec.ts` |
| Sharing calendars in the workspace | `TestDAVAccessAndSharing` |
| Blocking senders | `TestBlockedSenders` |
| Reminders | `TestEventsAPI` (VALARM round trip), `web/src/calendar/reminders.test.ts` |
| Calendar subscriptions | `TestCalendarSubscriptions`, `TestFeedURL`, `TestSplitFeed` |
| Tenant isolation for every new table and route | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering` |

## On real devices

Before a release, add an account in each app as described in
[calendars.md](calendars.md), against a server reachable over HTTPS, and
check:

| | iOS / macOS Calendar & Contacts | Thunderbird | DAVx⁵ |
| --- | --- | --- | --- |
| Account added with only the host name and an app password | ☐ | ☐ | ☐ |
| Calendars and address book appear, shared calendars too | ☐ | ☐ | ☐ |
| An event made in the app shows in the web client within a minute | ☐ | ☐ | ☐ |
| An event made in the web client shows in the app after a refresh | ☐ | ☐ | ☐ |
| A weekly event with one moved and one deleted occurrence looks the same in both | ☐ | ☐ | ☐ |
| An event in another time zone shows at the right local time | ☐ | ☐ | ☐ |
| A guest added in the app gets an invitation email | ☐ | ☐ | ☐ |
| A contact edited in the app changes in the web client and back | ☐ | ☐ | ☐ |

And with Google Calendar: invite a Mailsail address from Google, answer
**Yes** in Mailsail, and check that the guest's status changes in Google;
then invite a Gmail address from Mailsail and answer in Gmail.
