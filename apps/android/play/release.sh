#!/bin/sh
# Builds the signed release bundle with the next version code Play will take
# and uploads it to a Play track.
#
#   PLAY_KEY=key.json apps/android/play/release.sh [track] [upload.py options]
#
# track: internal (default), alpha, beta or production. Further options go to
# play/upload.py, e.g. --status inProgress --fraction 0.2, or --notes file.
# Needs the upload key (keystore.properties or MAILSAIL_UPLOAD_KEYSTORE, see
# play/README.md) and, for pushes, the mailsail.fcm.* Gradle properties.
set -eu
cd "$(dirname "$0")/.."
: "${PLAY_KEY:?set PLAY_KEY to the Play service account JSON key}"
TRACK=${1:-internal}
[ $# -gt 0 ] && shift

if [ ! -f keystore.properties ] && [ -z "${MAILSAIL_UPLOAD_KEYSTORE:-}" ]; then
  echo "no upload key: create keystore.properties or set MAILSAIL_UPLOAD_KEYSTORE (play/README.md)" >&2
  exit 1
fi

CODE=$(python3 play/upload.py --next-version-code)
echo "versionCode $CODE"
./gradlew --no-daemon -q :app:bundleRelease -Pmailsail.versionCode="$CODE"
AAB=app/build/outputs/bundle/release/app-release.aab
python3 play/upload.py "$AAB" --track "$TRACK" "$@"
