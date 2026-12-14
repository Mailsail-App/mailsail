# Releases

Each platform has its own version, tag and notes:

| Platform | Version in | Tag | Notes |
| --- | --- | --- | --- |
| Server (and web app) | `VERSION` | `vX.Y.Z` | `vX.Y.Z.md`, English, the GitHub release page |
| Mac app | `apps/macos/project.yml` | `mac-vX.Y.Z` | `mac/X.Y.Z.json`: GitHub release and the app's update window |
| iOS app | `apps/ios/project.yml` | `ios-vX.Y.Z` | `ios/X.Y.Z.json`: App Store "What's New" |
| Android app | `apps/android/app/build.gradle.kts` | `android-vX.Y.Z` | `android/X.Y.Z.json`: Google Play "What's new" |

While work lands on `dev`, add a line for each change to `next.md`, tagged
with the apps it concerns (`- [mac, ios] …`; untagged lines are the
server's).

`scripts/release.py` keeps it in order:

```sh
scripts/release.py status                 # each platform: version, released or not, changes since
scripts/release.py new mac 1.1.0          # set the version; notes start from next.md's [mac] lines
scripts/release.py check                  # every unreleased version: notes in all 12 languages, within store limits
scripts/release.py notes ios 1.0.2 --format appstore   # text to paste into App Store Connect
```

An app's notes file holds a few short, user-facing lines in each language
the apps speak (`en`, `de`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`,
`tr`, `zh-Hans`, `zh-Hant`); write the English, then translate (Claude
does this well; read it over). `check` refuses a release with a language
missing.

Publishing, after merging to `main`:

- Server: a `VERSION` without a tag is tagged and released (`release.yml`).
- Mac: a version without a `mac-v` tag is tagged, gets its own GitHub
  release with the notes, and the signed app is built into it
  (`mac-release.yml`); mailsail.app's appcast offers it to installed copies
  with the notes in their language.
- Android: the server release uploads to Play's internal track with the
  version's notes in every language (`apps/android/play/release.sh`).
- iOS: upload from Xcode, and paste `--format appstore` into App Store
  Connect.
