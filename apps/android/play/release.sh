#!/bin/sh
# Builds the signed release bundle with the next version code Play will take
# and uploads it to a Play track.
#
#   PLAY_KEY=key.json apps/android/play/release.sh [track] [upload.py options]
#
# track: internal (default), alpha, beta or production. Further options go to
# play/upload.py, e.g. --status inProgress --fraction 0.2, or --notes file.
# Without --notes, the notes of this version (docs/releases/android/X.Y.Z.json,
# see scripts/release.py) go to Play in every language.
# Needs the upload key (keystore.properties or MAILSAIL_UPLOAD_KEYSTORE, see
# play/README.md) and, for pushes, the mailsail.fcm.* Gradle properties
# (~/.gradle/gradle.properties, or MAILSAIL_FCM_PROJECT_ID, _APP_ID, _API_KEY
# and _SENDER_ID in the environment).
set -eu
cd "$(dirname "$0")/.."
: "${PLAY_KEY:?set PLAY_KEY to the Play service account JSON key}"
TRACK=${1:-internal}
[ $# -gt 0 ] && shift

if [ ! -f keystore.properties ] && [ -z "${MAILSAIL_UPLOAD_KEYSTORE:-}" ]; then
  echo "no upload key: create keystore.properties or set MAILSAIL_UPLOAD_KEYSTORE (play/README.md)" >&2
  exit 1
fi

set -- --track "$TRACK" "$@"
FCM=""
[ -n "${MAILSAIL_FCM_APP_ID:-}" ] && FCM="-Pmailsail.fcm.projectId=$MAILSAIL_FCM_PROJECT_ID -Pmailsail.fcm.appId=$MAILSAIL_FCM_APP_ID -Pmailsail.fcm.apiKey=$MAILSAIL_FCM_API_KEY -Pmailsail.fcm.senderId=$MAILSAIL_FCM_SENDER_ID"
if [ -z "$FCM" ] && ! grep -qs '^mailsail.fcm.appId=.' "${GRADLE_USER_HOME:-$HOME/.gradle}/gradle.properties"; then
  echo "warning: no mailsail.fcm.* properties; this build will get no pushes" >&2
fi

case " $* " in
*" --notes "*) ;;
*)
  NAME=$(sed -n 's/^ *versionName *= *"\(.*\)"/\1/p' app/build.gradle.kts | head -1)
  if [ -f "../../docs/releases/android/$NAME.json" ]; then
    NOTES=$(mktemp -t notes).json
    python3 ../../scripts/release.py notes android "$NAME" --format play > "$NOTES"
    set -- "$@" --notes "$NOTES"
  fi
  ;;
esac

CODE=$(python3 play/upload.py --next-version-code)
echo "versionCode $CODE"
# shellcheck disable=SC2086 # one argument per property
./gradlew --no-daemon -q :app:bundleRelease -Pmailsail.versionCode="$CODE" $FCM
AAB=app/build/outputs/bundle/release/app-release.aab
python3 play/upload.py "$AAB" "$@"
