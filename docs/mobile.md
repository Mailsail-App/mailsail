# Phone and Mac apps

Mailsail has native apps for iPhone and iPad (`apps/ios`), Android
(`apps/android`) and the Mac (`apps/macos`). They work with any Mailsail
server, self-hosted or not: the app asks for the server's address, the
same one you open in a browser.

## Getting the apps

| Platform | Where | Needs |
| --- | --- | --- |
| iPhone and iPad | [App Store](https://apps.apple.com/app/id6846182663) | iOS 18 or later |
| Android | [Google Play](https://play.google.com/store/apps/details?id=app.mailsail.android) | Android 10 or later |
| Mac | [mailsail.app/download](https://mailsail.app/download) (signed and notarized; updates itself) | macOS 15 or later |

## Signing in

Three ways:

- **Password.** Enter the server address, then your email and password,
  and the code from your authenticator app if your account uses one.
- **QR code.** In Mailsail on the web, open **Settings → Devices & apps**
  and, under **Phones and computers**, select **Sign in an app**. Scan the
  code with the app (or with the phone's camera: it opens a
  `mailsail://pair` link). The code is good for five minutes and only
  once. No password is typed on the phone.
- **Link, on a Mac.** In the same dialog choose **Open in the Mac app**, or
  copy the link and paste it in the Mac app's sign-in window.

Each way the app gets a **device key** of its own. Passkeys and the web
session are not shared with it.

## What the app keeps on the phone

- The newest mail of the inbox at once, then the last 30 days of every
  mailbox, with message bodies, so you can read it offline. Older mail is
  fetched when you open it.
- Older mail as a list is scrolled: 100 messages at a time, until the first
  one of the mailbox.
- Mail you write while offline waits in the outbox and is sent when the
  network returns. A retry never sends a message twice.
- Everything is in an encrypted database (SQLCipher). Its key is random,
  made on the phone, and kept by the system's key store (the iOS Keychain,
  this device only; the Android Keystore). Backups do not include it.
- Optionally, a Face ID / Touch ID (iOS), fingerprint, face or screen
  lock (Android) or Touch ID / password (Mac) check when the app opens:
  Settings in the app. The Mac app asks again after the Mac sleeps or
  locks its screen.
- Sender pictures (a contact's photo, or a brand's BIMI logo; see
  [JMAP](jmap.md#sender-pictures)) are fetched from your server and kept
  in memory only, never on disk; without one the app shows initials.

## Signing a phone out

**Settings → Devices & apps → Phones and computers** in the web app lists every phone and
computer signed in, with its last use. **Sign out** there makes the
phone's next request fail; the app then erases everything it stored and
returns to the sign-in screen, and its push registration is deleted.
Signing out in the app does the same from the phone.

## Deleting your account

**Settings → Delete account** in the iPhone, Android or Mac app deletes your user and your personal mailboxes with
all their mail, after asking for your password. Shared mailboxes stay for
the people who share them. A workspace's only owner cannot delete their
account; they make someone else an owner first, or delete the workspace.

## Calendar

**Calendar** in the apps' menu (on the Mac the calendar button beside
**Settings**, or ⇧⌘K) shows every calendar of the account,
those shared with you and subscriptions included, as a month, a week, a day
or an agenda. You can add, change and delete events, invite people, see
when they are free and book rooms (see [calendars.md](calendars.md)).
Calendars themselves are made, shared and subscribed to in the web client.
The months around today are kept on the device, encrypted like mail, and can
be read without a network.

### Event reminders

The apps notify you before the events in your own calendars, at the times
set in each event. Calendars shared with you, subscriptions and invitations
you declined are left out. Each device schedules its reminders itself from
the events of the next five weeks, so they need no push relay and come
without a network. Turn them off per device in **Settings → Event
reminders**.

An event added elsewhere is picked up when the app is opened or refreshes in
the background: every few hours on Android, when the system allows it on
iOS, and every half hour on a Mac while the app runs. From Android 14 on,
exact alarms must be allowed for reminders to be on time to the minute;
Settings has a link while they are not.

## Notifications

New mail is announced with the sender, subject and first line. That
preview is encrypted on your server **to the phone's own key** (HPKE,
RFC 9180) before it leaves the server. The push relay, Apple and Google
carry only ciphertext; the app decrypts it on the phone. The lock screen
shows only "New mail" on Android and follows iOS's preview setting on
iPhone.

The notification shows the sender's picture: the photo in your contacts, or
the logo of a brand whose mail passed DMARC and that publishes one (BIMI).
The device loads it from your own server with its own key; the sender does
not learn of it. Without one, iPhone and Android show the sender's initial.

Each account has its own notification settings on each device: off, quiet
hours, or quiet weekends. The server keeps the quiet times with the device's
registration, in the device's time zone, and sends nothing in them; mail that
arrives then is not announced later.

### Push relay

Apple and Google deliver notifications only for the app's publisher, so
pushes for the official apps go through the official relay at
`https://push.mailsail.app`. **A self-hosted server needs no Apple or
Google account or keys.** The relay sees an opaque handle (the device
token, sealed with a key only the relay holds) and ciphertext; it stores
nothing. Your server never sees a device token.

To turn pushes off, or to use your own relay for apps you build and sign
yourself, set `push.relays` (see [configuration.md](configuration.md));
the relay's own setup is in [pushrelay/README.md](../pushrelay/README.md).

Your server must be able to reach the relay over HTTPS (outbound port 443).
New mail is pushed within seconds of arriving.

## Privacy

The apps talk only to your server (JMAP and `/api/mobile/v1`) and, for
notifications, to the relay. They contain no analytics, advertising or
crash-reporting SDKs. On Android, Firebase is used only to receive
pushes, with data collection turned off.
