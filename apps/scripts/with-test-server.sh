#!/bin/sh
# Runs a command against a seeded Mailsail test server (TestE2EServer in
# internal/api; needs Docker for PostgreSQL), then stops the server.
#
#   apps/scripts/with-test-server.sh swift test --package-path apps/MailsailKit
#
# The command sees MAILSAIL_TEST_SERVER (http://127.0.0.1:8765 unless
# MAILSAIL_TEST_ADDR is set). Users: owner@, ana@ and lee@northquay.co
# (lee's inbox holds 100,000 messages); every password is
# "correct horse battery staple".
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
ADDR=${MAILSAIL_TEST_ADDR:-localhost:8765}
WEB=$(mktemp -d)
LOG=$(mktemp)
echo '<!doctype html><title>Mailsail</title>' > "$WEB/index.html"
(cd "$ROOT" && MAILSAIL_E2E_ADDR=$ADDR MAILSAIL_E2E_WEB=$WEB \
  exec go test -tags integration -count=1 -timeout 0 -run '^TestE2EServer$' ./internal/api/) >"$LOG" 2>&1 &
SERVER=$!
cleanup() {
  # go test runs the server as a child: stop both.
  pkill -TERM -P "$SERVER" 2>/dev/null || true
  kill "$SERVER" 2>/dev/null || true
  wait "$SERVER" 2>/dev/null || true
  rm -rf "$WEB"
}
trap cleanup EXIT INT TERM
i=0
until curl -sf "http://$ADDR/api/mobile/v1/info" >/dev/null 2>&1; do
  i=$((i + 1))
  if [ $i -gt 600 ] || ! kill -0 "$SERVER" 2>/dev/null; then
    echo "the test server did not start:" >&2
    tail -30 "$LOG" >&2
    exit 1
  fi
  sleep 0.5
done
echo "test server at http://$ADDR (log: $LOG)"
MAILSAIL_TEST_SERVER="http://$ADDR" "$@"
