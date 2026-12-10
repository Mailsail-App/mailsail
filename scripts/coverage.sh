#!/usr/bin/env bash
# Runs unit + integration tests with coverage and enforces the thresholds
# from the spec: >= 70% overall, >= 80% for mail/, jmap/ and auth/.
# Needs Docker (integration tests use testcontainers).
set -euo pipefail
cd "$(dirname "$0")/.."

profile="${COVERPROFILE:-coverage.out}"
# Test helpers are not product code.
pkgs=$(go list -tags integration ./... | grep -v -e /internal/testutil -e /storagetest -e /domaintest -e /internal/db/dbgen | paste -sd, -)

go test -tags integration -count=1 -coverpkg="$pkgs" -coverprofile="$profile" ./...

check() { # check <label> <minimum> <path regex>
  local label=$1 min=$2 pattern=$3
  awk -v label="$label" -v min="$min" -v pattern="$pattern" '
    NR > 1 && $1 ~ pattern {
      # Blocks repeat once per test binary: count each once, covered if any hit.
      stmts[$1] = $2
      if ($3 > 0) hit[$1] = 1
    }
    END {
      for (b in stmts) { total += stmts[b]; if (b in hit) covered += stmts[b] }
      if (total == 0) { printf "%-10s no code yet\n", label; exit 0 }
      pct = 100 * covered / total
      printf "%-10s %5.1f%% (minimum %d%%)\n", label, pct, min
      if (pct < min) { print "FAIL: " label " coverage below minimum" > "/dev/stderr"; exit 1 }
    }' "$profile"
}

check overall 70 '.'
check mail/   80 '/internal/mail/'
check jmap/   80 '/internal/jmap/'
check auth/   80 '/internal/auth/'
