# Contributing to Mailsail

Thank you for helping. Bug reports, fixes, translations and documentation
are all welcome.

## Before you start

- For anything larger than a fix, open an issue first so we can agree on
  the approach.
- Security problems: do not open a public issue; write to the maintainers
  privately (see the repository's security policy).

## The Contributor License Agreement

Mailsail is licensed under the [AGPL-3.0](LICENSE). Contributors sign a
[Contributor License Agreement](CLA.md) once, so the project can keep
distributing their work. You keep the copyright. On your first pull
request a bot asks you to sign by posting this comment:

> I have read the CLA Document and I hereby sign the CLA

## Working on the code

```bash
make test               # Go unit tests
make test-integration   # Go integration tests (needs Docker)
pnpm --dir web test     # web unit tests
pnpm --dir web e2e      # Playwright (needs Docker)
```

- Format Go with `gofmt`; CI also runs `go vet`, staticcheck and
  govulncheck.
- Every behaviour needs a test. Coverage must stay at least 70 % overall
  and 80 % for `mail/`, `jmap/` and `auth/` (`./scripts/coverage.sh`).
- Every interface string goes through i18n. Add it to every file in
  `web/src/locales/`; `pnpm -C web i18n:missing` lists what each language
  still lacks, and the tests fail until none is missing.
- Logs never contain message bodies, attachments, passwords, tokens or
  full recipient lists.
- Update `docs/` with the change.
