# Calendars and contacts (CalDAV / CardDAV)

Every user has a calendar and an address book. Both are served over CalDAV
(RFC 4791) and CardDAV (RFC 6352), so phone and desktop apps sync them
both ways with the web client at `/calendar` and `/contacts`.

## Adding an account in an app

Create an **app password** in the web client under **Settings → Devices &
apps → App passwords**, then add
the account in the app with:

| Field | Value |
| --- | --- |
| Server | your Mailsail address, such as `mail.example.com` |
| User name | the email address you sign in with |
| Password | the app password (`msap_…`) |

Apps find the calendars and address books by themselves (RFC 6764
discovery). If one asks for a full URL, use `https://mail.example.com/dav/`.

- **iPhone and iPad**: Settings → Calendar → Accounts → Add Account → Other
  → Add CalDAV Account (and Add CardDAV Account for contacts).
- **macOS**: Calendar → Settings → Accounts → + → Other CalDAV Account,
  account type **Manual**. Contacts → Settings → Accounts → + → Other
  Contacts Account → CardDAV, **Manual**.
- **Thunderbird**: New Calendar → On the Network, enter the email address
  and `https://mail.example.com/`; for contacts, New Address Book →
  CardDAV Address Book with the same address.
- **Android (DAVx⁵)**: Add account → Login with URL and user name, URL
  `https://mail.example.com/`.

Use an app password: API keys are refused for CalDAV and CardDAV.

Calendars also hold tasks (VTODO) and journal entries (VJOURNAL), so apps
that sync tasks over CalDAV keep them here, and apps can ask for free/busy
times with the standard free-busy report.

## Discovery behind a reverse proxy

Pass `/dav/`, `/.well-known/caldav` and `/.well-known/carddav` through to
Mailsail with all request methods (PROPFIND, REPORT, MKCALENDAR, MKCOL,
PROPPATCH) and bodies intact. Apps that only know your mail domain, not the
web client's host name, look for DNS records; add them on the mail domain:

```
_caldavs._tcp.example.com.  3600 IN SRV 0 1 443 mail.example.com.
_caldavs._tcp.example.com.  3600 IN TXT "path=/dav/"
_carddavs._tcp.example.com. 3600 IN SRV 0 1 443 mail.example.com.
_carddavs._tcp.example.com. 3600 IN TXT "path=/dav/"
```

## Sharing

The owner of a calendar can share it with other members of the workspace,
read-only or with editing, from **Share** next to the calendar in the web
client. Shared calendars show up in the members' apps as well. Address
books are personal.

## Invitations

Adding guests to an event sends them an invitation by email through your
relay, from your first mailbox. Changes send updates, and deleting the event
(or removing a guest) sends a cancellation. This works the same whether the
event was made in the web client or in an app (RFC 6638 scheduling).

When an invitation arrives from anyone, Google Calendar and Outlook
included, the message shows a card with **Yes**, **Maybe** and **No**. The
event goes into your calendar, and your answer goes back to the organizer
by email. Answers to your own invitations update the guest list.
Invitations are only acted on when the message passed DMARC (or had no
policy) and is not in Spam.

## Free/busy

In the web client and the iPhone app, the event dialog shows when each guest is busy on the
event's day, next to the time you picked, and **Find a time** moves the
event to the next half hour, Monday to Friday between 8:00 and 18:00 in the
event's time zone, when every guest and room is free, looking up to 14 days
ahead.

Only members of the workspace and rooms can be looked up, and only the
times are shown: never what the events are called or who else is in them.
A member's own calendars count (not subscriptions, and not calendars shared
with them); events marked free and cancelled events do not. Addresses
outside the workspace show as not shared. The API is
`POST /api/v1/calendar/free-busy` with `emails` (up to 50), `from` and `to`
(up to 62 days apart), and optionally `skip_uid`, an event to leave out
when moving it.

## Meeting rooms

Admins add rooms under **Admin → Rooms**: a name, an address on one of the
workspace's domains (such as `boardroom@example.com`), and optionally the
number of seats, where it is and a description. The address cannot be one a
mailbox, alias or group uses.

To book a room, invite its address to an event, in the web client (pick it
under **Room**), the iPhone app (**Add a room**) or in any calendar app. Nothing is emailed to the room: when
the event is saved, the room accepts if it is free for every occurrence in
the next year, and declines otherwise, and its answer shows in the guest
list. Moving the event books it again; removing the room, cancelling or
deleting the event frees it. Two people booking the same time at once get
one acceptance and one decline.

Rooms answer only to organizers inside the workspace: an invitation from
outside to a room's address is not acted on. Deleting a room deletes its
bookings; events that invited it keep it as a guest.

## Reminders

Reminders are standard alarms, so phones and desktop apps show them. The
web client shows them as browser notifications while it is open, once you
turn notifications on in the calendar's sidebar.

## Subscriptions

**Subscribe** adds a public calendar by its `https://` or `webcal://`
address, such as a holiday calendar or another service's sharing link.
Mailsail checks it every hour; it is read-only. Addresses on private
networks are refused.

## Importing from Google

- **Calendar**: in Google Calendar, Settings → Import & export → Export.
  Unzip the download and import each `.ics` file with **Import .ics** in the
  calendar's sidebar. Importing the same file again updates the events
  instead of duplicating them.
- **Contacts**: in Google Contacts, Export → vCard. Import the `.vcf` with
  **Import .vcf** on the Contacts page.

Apps can also copy everything over by themselves once both accounts are
added.

## Blocking senders

**Block sender** in the reader, or **Settings → Blocked senders**, sends
all later mail from an address, or from a whole domain (`example.com`),
straight to Spam. Rules, auto-replies and invitations are skipped for it.

## Booking pages

People outside the workspace can book time with you from a public page,
without signing in. In **Settings → Booking page**:

1. Choose **your link**, such as `harriet`. Links are unique in the
   workspace; on a hosted install they live on the workspace's own address
   (`https://acme.mailsail.app/book/harriet/…`), otherwise on the server's
   public URL.
2. Add a **meeting type**: a name and link (`/book/harriet/intro`), its
   length, the calendar it checks for busy times and writes bookings to,
   weekly hours in a time zone of your choice, free time before and after
   each meeting, the minimum notice, how many days ahead people can book, an
   optional daily limit and optional questions. A type also has a
   description, a location, the interval between offered start times, and
   a switch to take it offline without deleting it.

Visitors see free times in their own time zone: your weekly hours, minus
your busy events (events marked free or canceled do not count) and the
times too soon or too far ahead. Daylight-saving changes on either side are
taken into account.

A booking adds an event to your calendar with the visitor as an attendee,
sends them an invitation (from your first mailbox, like any invitation) with
a private link to cancel or reschedule, and emails you a notice at your
sign-in address. Cancelling removes the event and sends the cancellation;
rescheduling moves it and sends the update. If you delete the event
yourself, the time frees up again.

Against abuse, each client IP address can book, cancel or reschedule ten
times an hour; the form must have been open for at least three seconds and has a hidden field
that bots fill in. Bookings for one person are checked and written one at a
time, so the same slot can never be booked twice.
