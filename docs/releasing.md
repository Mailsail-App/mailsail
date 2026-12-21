# Releasing

Work happens on `dev`; `main` holds released code.

- Every push to `dev` that passes CI publishes the image
  `ghcr.io/mailsail-app/mailsail:edge` and `:dev-<short sha>`.
- Add a line to `docs/releases/next.md` with each change worth telling
  self-hosters about.

To release X.Y.Z:

1. On `dev`, rename `docs/releases/next.md` to `docs/releases/vX.Y.Z.md`
   (add the install lines; see an earlier release), start a new empty
   `next.md`, write `X.Y.Z` in `VERSION`, and bump the version in
   `README.md`, `README.zh-CN.md`, `deploy/helm/mailsail/Chart.yaml` and its
   README, `docs/zenavo.md` and the image tag in
   `deploy/cloudflare/Dockerfile` (the Deploy to Cloudflare button uses it).
   The CI job **Release pins match VERSION** (`scripts/check-release-pins.sh`)
   fails until every one of these names the version in `VERSION`, so none
   is left behind. The release fails if `docs/releases/vX.Y.Z.md` is
   missing.
2. Merge `dev` into `main`. Once CI passes on `main`, the Release workflow
   tags `vX.Y.Z` and publishes the image (`X.Y.Z`, `X.Y`, `latest`), the
   push relay image `ghcr.io/mailsail-app/pushrelay`, binaries, the Helm
   chart and the GitHub release.

The same run uploads the Android app to the Play internal testing track
(apps/android/play/README.md), once its secrets are set; promote it to
production in Play Console.

The Mac, iOS and Android apps have versions, tags and notes of their own;
see [releases/README.md](releases/README.md).

A push to `main` whose `VERSION` is already tagged publishes nothing. For a
security fix, fix it on `main` with a patch version, then merge `main` back
into `dev`.

Versions are `0.MINOR.PATCH` before 1.0: a minor release for features, a
patch release for fixes only. Migrations must work with the previous
release's code, so a deploy can be rolled back.
