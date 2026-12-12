# Mailsail for Android

Kotlin and Jetpack Compose. It talks only to the Mailsail server it signs
in to, over JMAP and `/api/mobile/v1`, and to the push relay.

## Building

Needs JDK 17 and the Android SDK (compileSdk 37).

```sh
cd apps/android
./gradlew :app:assembleDebug
```

Push notifications need a Firebase project for FCM. The official build
passes its (public) client identifiers as Gradle properties, for example in
`~/.gradle/gradle.properties`:

```properties
mailsail.fcm.projectId=…
mailsail.fcm.appId=…
mailsail.fcm.apiKey=…
mailsail.fcm.senderId=…
```

Without them the app works but gets no pushes. The relay holds the FCM
service account, not the app or your server (see `pushrelay/README.md`).

## Testing

```sh
apps/android/scripts/test.sh   # JVM unit tests, then emulator tests against a seeded server (Docker)
```

Start an emulator first (any API 29+ image; use a hardware GPU, as the
software renderer is too slow for the timing checks). The instrumented tests:

- sync core: the newest 50 of a 100,000-message mailbox stored in under 3 s,
  the cache file is encrypted and does not open with another key, the outbox
  sends exactly once, and a device signed out from the web gets 401;
- UI: the same 50 visible within 3 s of signing in, sending, settings,
  account deletion with a wrong password, sign out, signed out from the web
  (the app erases its data), and signing in from the web app's QR-code link.

The JVM tests open a push payload sealed by the server's Go code with the
app's HPKE (Tink), so the two sides stay compatible.

## What it does

- Sign in with password (and TOTP), or by scanning the QR code under
  Security → Phones and computers in the web app (`mailsail://pair`).
- Newest 50 inbox messages first, then the last 30 days with bodies for
  offline reading; changes after that come incrementally.
- Mail written offline waits in the outbox and goes out when the network
  returns; a retry never sends twice (it looks for the Message-ID first).
- The local cache is a Room database on SQLCipher. Its random key is kept
  encrypted by a Keystore key, in no-backup storage; backups and device
  transfer exclude everything.
- New-mail pushes are FCM data messages holding only ciphertext; the app
  decrypts the preview with the device's X25519 key (HPKE). The lock
  screen shows only "New mail".
- Optional fingerprint/face/screen-lock check; sign out; delete account
  (Settings).
- Signed out from the web, or the account deleted: the next request gets
  401 and the app erases everything it stored.
- English and Simplified Chinese.

## Google Play

Release builds, the store listing, screenshots and the Play Console steps
are in [play/README.md](play/README.md):
`PLAY_KEY=… play/release.sh` builds the signed bundle with the next version
code and uploads it to internal testing.
