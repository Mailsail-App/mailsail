# Google Play

Everything to publish `app.mailsail.android` goes through the Play
Developer Publishing API with a service account, from this folder. The
scripts need only Python 3 and `openssl` (Pillow for the images).

| File | What it does |
| --- | --- |
| `release.sh [track]` | Builds the signed bundle with the next version code Play will take and uploads it to a track |
| `upload.py` | Uploads a bundle to a track (`--status`, `--fraction`, `--notes`); `--next-version-code` |
| `listing.py` | Pushes the store listing in `listing/` in one edit; `--check` checks it offline (CI runs it) |
| `listing/<lang>.json` | Title, short and full description for each of the app's 12 languages |
| `listing/icon.png`, `feature-graphic.png` | 512×512 icon (`apps/scripts/icon.swift`) and 1024×500 graphic (`make_feature_graphic.py`) |
| `listing/<lang>/phone/` | Phone screenshots: `capture_screens.py`, then `make_screenshots.py` with `listing/captions.json` |
| `make-upload-key.sh` | Makes the upload key once |

## Once

1. **The app** exists in Play Console (the API cannot create it), package
   `app.mailsail.android`.
2. **API access.** Use the Play service account the other apps on this
   developer account already use (`stash-play-deploy@…`, its key is
   `stash-android/play-service-account.json` in the Stash project) (Google Cloud project with the *Google
   Play Android Developer API* on, JSON key downloaded). In Play Console →
   *Users and permissions*, invite its e-mail and give it, for Mailsail,
   *Release apps to testing tracks*, *Release to production*, *Manage
   testing tracks* and *Edit store listing*. Keep the JSON key outside the
   repository; the scripts read it from `PLAY_KEY`.
3. **Upload key.** `play/make-upload-key.sh` writes `upload.jks` and
   `keystore.properties` in `apps/android` (both ignored by git). Back both
   up outside this machine. With *Play App Signing* (the default), Google
   keeps the key installs are signed with; this one only proves an upload
   is ours, and Play Console can reset it if it is lost.
4. **Push.** Put the Firebase project's `mailsail.fcm.*` properties in
   `~/.gradle/gradle.properties` (see `../README.md`); without them a
   release build gets no notifications.

## Each release

```sh
PLAY_KEY=~/keys/play.json apps/android/play/release.sh            # internal testing
PLAY_KEY=~/keys/play.json apps/android/play/release.sh production --status inProgress --fraction 0.2
```

The version code is the highest Play has seen plus one, so it never needs
bumping by hand; raise `versionName` in `app/build.gradle.kts` for a
release users should see as new. Until the first release has passed review,
Play takes only drafts: the script falls back to a draft, which is then
rolled out from Play Console.

The Release workflow does the same on every server release (internal
track), once these repository secrets are set: `PLAY_SERVICE_ACCOUNT_JSON`
(the JSON key's contents), `ANDROID_UPLOAD_KEYSTORE` (`base64 -i upload.jks`),
`ANDROID_UPLOAD_KEYSTORE_PASSWORD`, and `MAILSAIL_FCM_PROJECT_ID`,
`MAILSAIL_FCM_APP_ID`, `MAILSAIL_FCM_API_KEY`, `MAILSAIL_FCM_SENDER_ID`.

## Store listing

Edit `listing/*.json` (title 30 characters, short description 80, full
4000), then:

```sh
python3 apps/android/play/listing.py --check
PLAY_KEY=~/keys/play.json python3 apps/android/play/listing.py
```

Screenshots come from the debug build on an emulator against the seeded
test server, whose demo inbox is made-up mail:

```sh
cd apps/android && ./gradlew :app:installDebug && cd ../..
MAILSAIL_E2E_DEMO=1 apps/scripts/with-test-server.sh \
  python3 apps/android/play/capture_screens.py apps/android/play/raw
python3 apps/android/play/make_screenshots.py apps/android/play/raw
```

## In Play Console only

These have no API, or are answered once:

- **App content**: privacy policy `https://mailsail.app/privacy`; ads: none;
  app access: a review account (below); content rating questionnaire
  (an e-mail client: no user-generated content shown to others);
  target audience 18+; news app: no; government app: no; financial
  features: none; health: none.
- **Data safety**: collected, for app functionality only, not shared, not
  for tracking, encrypted in transit, deletable in the app: e-mail address
  and name (account), e-mails and their contents (user content), device
  identifier (the push token, sealed by the relay). No location, contacts,
  photos, analytics or advertising data. Account deletion: in the app
  (Settings → Delete account) and on the web
  (`https://cloud.mailsail.app`, Security → Delete account).
- **Review account**: an account on Mailsail Cloud with some mail, given
  under *App access* with its e-mail and password.
- **Store settings**: category *Communication*. The contact e-mail
  (`support@mailsail.app`) and website go up from `listing/details.json`.
- **Countries** and, for a new personal developer account, the closed
  test with 12 testers for 14 days before production access.

The checks on a real device before promoting a build are in
`docs/testing-m6.md`.
