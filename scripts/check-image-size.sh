#!/usr/bin/env bash
# Builds the multi-arch image (amd64 + arm64) and fails if either
# architecture exceeds the compressed size limit (default 60 MB).
set -euo pipefail
cd "$(dirname "$0")/.."

limit_mb="${IMAGE_SIZE_LIMIT_MB:-60}"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

docker buildx build --platform linux/amd64,linux/arm64 \
  --output "type=oci,dest=$out/image.tar" "$@" .
tar -xf "$out/image.tar" -C "$out"

python3 - "$out" "$limit_mb" <<'PY'
import json, sys
root, limit = sys.argv[1], float(sys.argv[2])
load = lambda digest: json.load(open(f"{root}/blobs/sha256/{digest.split(':')[1]}"))
index = load(json.load(open(f"{root}/index.json"))["manifests"][0]["digest"])
seen, ok = set(), True
for m in index["manifests"]:
    p = m.get("platform", {})
    if p.get("os") != "linux":
        continue  # attestation manifests
    manifest = load(m["digest"])
    mb = (sum(l["size"] for l in manifest["layers"]) + manifest["config"]["size"]) / 1e6
    seen.add(p["architecture"])
    verdict = "ok" if mb <= limit else "TOO LARGE"
    ok &= mb <= limit
    print(f"linux/{p['architecture']}: {mb:.1f} MB compressed (limit {limit:.0f} MB) {verdict}")
if seen != {"amd64", "arm64"}:
    sys.exit(f"expected amd64 and arm64, got {sorted(seen)}")
sys.exit(0 if ok else 1)
PY
