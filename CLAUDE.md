# Muu — notes for AI coding assistants

This file orients Claude Code (and similar tools) in this repository. The human
documentation is the source of truth: [CONTRIBUTING.md](CONTRIBUTING.md) for how
to work, [ADR-001](docs/adr/ADR-001-arquitectura.md) for the architecture and
[docs/README.md](docs/README.md) for everything else. When this file and those
disagree, they win.

Maintainers may keep a git-ignored `CLAUDE.local.md` with notes about their own
installation; never commit one, and never copy its contents into the repository.

## What this is

A Gmail-class webmail for Mailcow/Dovecot. A Go daemon (`muud`) syncs mailboxes
over IMAP (CONDSTORE/QRESYNC/NOTIFY) into PostgreSQL plus a content-addressed
blob store, and serves standard JMAP (RFC 8620/8621) and SSE to a React +
TypeScript PWA (`web/`). Client logic that needs no browser is in
`packages/core` (`@muu/core`), shared with the mobile app. `muuctl` is the
operator CLI. License: AGPL-3.0.

## Rules that are not negotiable

- **Mailcow is never modified and its mail store on disk is never touched.**
  Everything goes through IMAP, SMTP, Sieve and the Mailcow API.
- **Dovecot is the source of truth for mail.** Mail in the store is a
  rebuildable cache; accounts, credentials, preferences, the outbox and audit
  exist only in Muu (see the 2026-12-16 note in ADR-001).
- **`go-imap` is imported only from `internal/imap`** (enforced by depguard and
  a test). It is vendored with a local patch set under `patches/`.
- **No new dependencies without a reason in the pull request.** The vendor tree
  is checked for reproducibility in CI.
- **Mail HTML has three layers**: server-side sanitizing (`internal/mailhtml`,
  mirrored by `packages/core/src/mail/html/policy.ts` and pinned by test), DOMPurify, and
  a sandboxed iframe without `allow-scripts` under a strict CSP. Do not weaken
  any of them; the edge Caddyfile's CSP is pinned by `web/src/security/*.test.ts`.
- **Never commit secrets, real hostnames, IP addresses or mailbox addresses.**
  Use `example.com`/`example.test` and documentation IP ranges in fixtures.

## Working conventions

- Code, comments, commits, issues and pull requests in **English**.
- Commits: `type(scope): description` (feat, fix, docs, refactor, chore, test),
  one logical change per commit, signed off (DCO; see CONTRIBUTING).
- **Tests first**: a bug fix starts with a failing test; a feature has tests per
  acceptance criterion. CI must be green.
- The working tree mixes CRLF and LF files; preserve each file's line endings.

## Commands

```sh
# Go (needs Go 1.27+; tests that need PostgreSQL read MUU_TEST_DATABASE_URL)
go build ./... && go vet ./...
golangci-lint run ./...
go test -race ./...

# PWA
cd web
npm ci
npm run typecheck   # tsc -b — the real type gate
npm run lint
npx vitest run

# The shared client package (same three checks; run web/'s too after a change)
cd packages/core
npm ci
npm run typecheck && npm run lint && npm run test
```

Deployment is described in [deploy/README.md](deploy/README.md); release images
and signing in [.github/workflows/release.yml](.github/workflows/release.yml).
