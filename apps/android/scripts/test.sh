#!/bin/sh
# Unit tests on the JVM, then the instrumented tests (sync core and UI) on
# a running emulator or device against a seeded test server (started here
# unless MAILSAIL_TEST_SERVER is set). The device reaches the server at
# localhost through adb reverse. Pick a device with ANDROID_SERIAL. Extra
# arguments go to Gradle, e.g.
#   -Pandroid.testInstrumentationRunnerArguments.class=app.mailsail.android.PairingTest
set -eu
cd "$(dirname "$0")/.."
if [ -z "${MAILSAIL_TEST_SERVER:-}" ]; then
  exec ../scripts/with-test-server.sh "$0" "$@"
fi
port=$(echo "$MAILSAIL_TEST_SERVER" | sed -E 's|.*:([0-9]+).*|\1|')
adb reverse "tcp:$port" "tcp:$port" >/dev/null
./gradlew :app:testDebugUnitTest :app:connectedDebugAndroidTest \
  -Pandroid.testInstrumentationRunnerArguments.MAILSAIL_TEST_SERVER="http://localhost:$port" "$@"
