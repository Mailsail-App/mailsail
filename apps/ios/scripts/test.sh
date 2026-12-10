#!/bin/sh
# Builds the iOS app and runs its UI tests on a simulator against a seeded
# test server (started here unless MAILSAIL_TEST_SERVER is set).
# SIMULATOR is a simulator name or UDID (default: iPhone 18 Pro). Extra
# arguments go to xcodebuild, e.g. -only-testing:MailsailUITests/MailsailUITests/testPairingLink
set -eu
cd "$(dirname "$0")/.."
../scripts/grdb-sqlcipher.sh
xcodegen --quiet
DEST="platform=iOS Simulator,name=${SIMULATOR:-iPhone 18 Pro}"
case "${SIMULATOR:-}" in *-*-*-*-*) DEST="platform=iOS Simulator,id=$SIMULATOR" ;; esac
if [ -z "${MAILSAIL_TEST_SERVER:-}" ]; then
  exec ../scripts/with-test-server.sh "$0" "$@"
fi
exec xcodebuild test -project Mailsail.xcodeproj -scheme Mailsail -destination "$DEST" -derivedDataPath build \
  MAILSAIL_TEST_SERVER="$MAILSAIL_TEST_SERVER" "$@"
