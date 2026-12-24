# Mailsail for iPhone and iPad

SwiftUI app on top of [MailsailKit](../MailsailKit), which it shares with
the macOS app. It talks only to the Mailsail server it signs in to, over
JMAP and `/api/mobile/v1`, and to the push relay.

## Building

Needs Xcode 27 and [XcodeGen](https://github.com/yonaskolb/XcodeGen)
(`brew install xcodegen`).

```sh
apps/scripts/grdb-sqlcipher.sh   # GRDB with SQLCipher, once
cd apps/ios && xcodegen          # writes Mailsail.xcodeproj
open Mailsail.xcodeproj
```

The project is generated from `project.yml`; edit that, not the project.

A signed build needs the **Communication Notifications** capability on the
app id `app.mailsail.ios`, for the sender's picture on notifications. Xcode
adds it with automatic signing; otherwise turn it on in the developer portal
and renew the provisioning profile.

The share sheet's "Mailsail" is an extension of its own, with the app id
`app.mailsail.ios.ShareExtension` and the Keychain group
`app.mailsail.shared`; without automatic signing it needs its own
provisioning profile, as the notification extension does.

## Testing

```sh
apps/ios/scripts/test.sh                                   # UI tests on a simulator, against a seeded server (Docker)
apps/scripts/with-test-server.sh swift test --package-path apps/MailsailKit   # MailsailKit
```

The UI tests sign in, measure how soon the newest mail of a 100,000-message
mailbox shows (under 3 s), send through the outbox, open settings, try to
delete the account with a wrong password, sign out, get signed out from the
web (the app erases its data), and sign in from the web app's QR-code link.

The simulator does not run Notification Service Extensions for `simctl
push`, so decryption is tested in MailsailKit
(`PushNotificationContent`, with a payload sealed by the server's Go code),
and on a real device by the checklist in `docs/testing-m6.md`.

## What it does

- Sign in with password (and TOTP), or by scanning the QR code under
  Security → Phones and computers in the web app (`mailsail://pair`).
- Newest 50 inbox messages first, then the last 30 days with bodies for
  offline reading; changes after that come incrementally.
- Mail written offline waits in the outbox and goes out when the network
  returns; a retry never sends twice.
- The local cache is an SQLCipher database whose key lives in the
  Keychain (this device only), in a folder protected until first unlock.
- New-mail notifications arrive encrypted; the Notification Service
  Extension decrypts them on the phone.
- Share files, photos, links and text from other apps into a new message.
  The extension sends it itself, with the account's device key.
- Optional Face ID / Touch ID lock; sign out; delete account (Settings).
- Signed out from the web, or the account deleted: the next request gets
  401 and the app erases everything it stored.
- English and Simplified Chinese.
