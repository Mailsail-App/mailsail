#!/bin/sh
# Builds the Mac app and runs its UI tests against a seeded test server
# (started here unless MAILSAIL_TEST_SERVER is set). The app is signed ad
# hoc, without the entitlements that need a team; its secrets are then kept
# in memory for the run. Extra arguments go to xcodebuild, e.g.
# -only-testing:MailsailUITests/MailsailUITests/testPairingLink
set -eu
cd "$(dirname "$0")/.."
../scripts/grdb-sqlcipher.sh
xcodegen --quiet
if [ -z "${MAILSAIL_TEST_SERVER:-}" ]; then
  exec ../scripts/with-test-server.sh "$0" "$@"
fi
exec xcodebuild test -project Mailsail.xcodeproj -scheme Mailsail -destination platform=macOS -derivedDataPath build \
  MAILSAIL_ENTITLEMENTS=Local CODE_SIGN_IDENTITY=- \
  MAILSAIL_TEST_SERVER="$MAILSAIL_TEST_SERVER" "$@"
