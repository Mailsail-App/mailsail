# Mailsail for Mac

SwiftUI app on top of [MailsailKit](../MailsailKit), the core it shares
with the iPhone app, and of `../AppleShared`, the views both apps use. It
talks only to the Mailsail server it signs in to, over JMAP and
`/api/mobile/v1`, and to the push relay. New-mail notifications are
decrypted by the same Notification Service Extension as on iOS
(`../ios/NotificationService`).

## Building

Needs Xcode 27 and [XcodeGen](https://github.com/yonaskolb/XcodeGen)
(`brew install xcodegen`).

```sh
apps/scripts/grdb-sqlcipher.sh   # GRDB with SQLCipher, once
cd apps/macos && xcodegen        # writes Mailsail.xcodeproj
open Mailsail.xcodeproj
```

The project is generated from `project.yml`; edit that, not the project.

### Signing

A release build needs your team (`DEVELOPMENT_TEAM`): the app and its
extension share secrets through a Keychain access group, and push needs
the `aps-environment` entitlement. Both need a provisioning profile.

Without a team, build with `MAILSAIL_ENTITLEMENTS=Local CODE_SIGN_IDENTITY=-`:
the app is signed ad hoc, sandboxed, with network access only. Such a
build cannot use the Keychain, so a debug build keeps its secrets in
memory and you sign in again after each launch. It gets no pushes.

## Testing

```sh
apps/macos/scripts/test.sh       # UI tests against a seeded server (Docker)
```

macOS asks an administrator to allow UI automation the first time (and,
unless that is turned off, once per login session). Run the tests at the
Mac to answer that prompt; `automationmodetool` shows the setting.

The UI tests sign in, measure how soon the newest mail of a 100,000-message
mailbox shows (under 3 s), send from a compose window through the outbox,
read the message in Sent, open Settings, try to delete the account with a
wrong password, sign out, get signed out from the web (the app erases its
data), and sign in with the web app's sign-in link.

## What it does

- A main window with mailboxes, the message list and the reader; a
  window for each message being written; Settings (⌘,).
- Sign in with password (and TOTP), or with the link under Security →
  Phones and computers → Sign in an app in the web app: choose **Open in
  the Mac app** (`mailsail://pair`), or paste the link.
- Menus and shortcuts: New Message ⌘N, Get New Mail ⇧⌘N, Reply ⌘R, Mark
  as Read/Unread ⇧⌘U, Flag ⇧⌘L, Move to Trash ⌘⌫; right-click a message
  for the same.
- Newest 50 inbox messages first, then the last 30 days with bodies for
  offline reading; mail written offline waits in the outbox and goes out
  once, when the network returns.
- The local cache is an SQLCipher database in the app's sandbox whose key
  lives in the Keychain (this Mac only).
- Optional Touch ID (or password) lock, asked again after the Mac sleeps,
  locks its screen or the app is hidden; sign out; delete account.
- Signed out from the web, or the account deleted: the next request gets
  401 and the app erases everything it stored.
- English and Simplified Chinese.
