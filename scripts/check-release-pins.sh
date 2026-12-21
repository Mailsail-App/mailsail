#!/bin/sh
# Every place that tells people which released Mailsail to install must name
# the version in VERSION, so that a release cannot leave one behind (the
# Deploy to Cloudflare button kept installing 0.0.2 after 0.1.0 was out).
# CI runs this on every push and pull request.
set -eu
cd "$(dirname "$0")/.."
want=$(tr -d ' \n' < VERSION)
errors=$(mktemp)
trap 'rm -f "$errors"' EXIT
v='[0-9]+\.[0-9]+\.[0-9]+'

# check FILE PATTERN: every match of PATTERN in FILE must end in VERSION,
# and there must be at least one.
check() {
  hits=$(grep -Eo "$2" "$1" || true)
  if [ -z "$hits" ]; then
    echo "$1: no released version found (looked for: $2)" >> "$errors"
    return
  fi
  echo "$hits" | while read -r hit; do
    got=$(echo "$hit" | grep -Eo "$v" | tail -1)
    [ "$got" = "$want" ] || echo "$1: names $got, but VERSION is $want: $hit" >> "$errors"
  done
}

check deploy/cloudflare/Dockerfile "^FROM ghcr\.io/mailsail-app/mailsail:$v"
check deploy/helm/mailsail/Chart.yaml "^version: $v"
check deploy/helm/mailsail/Chart.yaml "^appVersion: \"$v\""
check deploy/helm/mailsail/README.md "charts/mailsail --version $v"
check README.md "ghcr\.io/mailsail-app/mailsail:$v"
check README.md "charts/mailsail --version $v"
check README.zh-CN.md "ghcr\.io/mailsail-app/mailsail:$v"
check README.zh-CN.md "charts/mailsail --version $v"
check docs/zenavo.md "ghcr\.io/mailsail-app/mailsail:$v"

if [ -s "$errors" ]; then
  cat "$errors"
  echo "Bump these with VERSION (docs/releasing.md)."
  exit 1
fi
echo "Every release pin names $want."
