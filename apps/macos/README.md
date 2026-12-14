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

## Releasing

The Mac app is downloaded from GitHub, not the App Store: signed with
Developer ID, notarized and stapled, in a signed and notarized disk image,
`Mailsail-<version>.dmg`. mailsail.app/download links to the newest one.

It has its own version (`MARKETING_VERSION` in `project.yml`), released as
the tag `mac-vX.Y.Z` with its own GitHub release, apart from the server's
`vX.Y.Z`. Its notes are `docs/releases/mac/X.Y.Z.json`, in each of the
app's languages; installed copies show them in the update window.

```sh
scripts/release.py status            # what the Mac app has unreleased
scripts/release.py new mac 1.1.0     # set the version, start the notes from next.md
scripts/release.py check mac 1.1.0   # every language there
```

Merge to `main` and the Mac release workflow (`mac-release.yml`) tags the
version, opens its release with the notes and builds the app into it.

On a Mac with the team's Developer ID Application certificate, and Xcode
signed in to that team (it makes the Developer ID provisioning profiles):

```sh
xcrun notarytool store-credentials mailsail   # once: Apple ID + app-specific password, or an API key
MAILSAIL_TEAM_ID=<team> MAILSAIL_NOTARY_PROFILE=mailsail apps/macos/scripts/release.sh
MAILSAIL_UPLOAD=1 ...                          # the same, then attach it to the release mac-vVERSION
MAILSAIL_SKIP_NOTARIZE=1 ...                   # sign only, to check a build
```

The version is `MARKETING_VERSION` in `project.yml`; the build number is
the commit count, so it only grows (Sparkle compares it). The script fails if push is not signed for
production or Apple does not accept the app, and prints Apple's log.

The Mac release workflow does the same for each new Mac version once these
repository secrets are set; until then it skips the build:

| Secret | What |
| --- | --- |
| `APPLE_TEAM_ID` | The team id |
| `MACOS_CERTIFICATE_P12`, `MACOS_CERTIFICATE_PASSWORD` | The Developer ID Application certificate with its private key, exported as .p12, base64 |
| `ASC_KEY_P8`, `ASC_KEY_ID`, `ASC_ISSUER_ID` | An App Store Connect API key (base64 .p8), for notarizing and the provisioning profiles |
| `SPARKLE_PRIVATE_KEY` | Sparkle's private key, from `generate_keys --account mailsail -x <file>` |
| `MACOS_PROFILE_APP`, `MACOS_PROFILE_EXTENSION` | The Developer ID provisioning profiles of `app.mailsail.mac` and `app.mailsail.mac.NotificationService`, base64. Xcode makes them on the first local release (in `~/Library/Developer/Xcode/UserData/Provisioning Profiles`, named "Mac Team Direct Provisioning Profile"); with them CI needs no profile access for its API key |

### Updates

The app updates itself with [Sparkle](https://sparkle-project.org): it
reads https://mailsail.app/appcast.xml, which mailsail.app builds from the
newest GitHub release that has a `Mailsail-<version>.dmg` and its
`.dmg.json` (version, build number, size, EdDSA signature and the release
notes in each language, written by the release script). Mailsail → Check for Updates… checks now; Settings
turns the daily check off. Debug builds never check.

The disk image is signed with an EdDSA key whose public half is
`MAILSAIL_SPARKLE_PUBLIC_KEY` in `project.yml`. The private half lives in
the releasing Mac's keychain (Sparkle's `generate_keys --account mailsail`,
in `apps/macos/build/dd/SourcePackages/artifacts/sparkle/Sparkle/bin`) and
in the `SPARKLE_PRIVATE_KEY` secret. Without it, installed copies get no
further updates, so keep a backup.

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
- English, German, Spanish, French, Italian, Japanese, Korean, Brazilian
  Portuguese, Russian, Turkish, and Simplified and Traditional Chinese.
