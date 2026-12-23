# Changelog

All notable changes to Muu are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
What counts as the public API for versioning purposes: the JMAP surface
(standard and `https://github.com/GrupoNU/muu/ns/*` vendor capabilities), the configuration
environment variables, the `muuctl` commands, and the on-disk formats an
operator manages (`branding.json`, the database through its migrations).
Features marked **experimental** are excluded from that promise until they are
declared stable.

## [1.0.0] - Unreleased

The first release. Muu is a Gmail-class webmail for existing Mailcow and
Dovecot installations: a Go daemon (`muud`) that mirrors your mailboxes into
its own store and serves standard JMAP, and a React/TypeScript PWA in front of
it. Your Mailcow is never modified.

### Added

#### Distribution

- Two container images, `ghcr.io/gruponu/muu` (`muud` and `muuctl`) and
  `ghcr.io/gruponu/muu-web` (the Caddy edge serving the PWA), for
  `linux/amd64` and `linux/arm64`, signed with cosign (keyless) and shipped
  with an SBOM and build provenance. See [SECURITY.md](SECURITY.md) for how to
  verify them.

#### Sync engine

- Mirrors Dovecot mailboxes over IMAP into PostgreSQL 17 (metadata and a
  full-text index) plus content-addressed, reference-counted blobs for the raw
  messages. Muu's store is a cache: everything in it can be rebuilt from the
  server.
- Initial sync with crash recovery and checkpoints, incremental sync over
  CONDSTORE/QRESYNC, and a NOTIFY watcher that observes every folder of an
  account over one connection. New mail reaches the store in well under a
  second.
- A reconciler that detects and repairs divergence between the store and the
  server, and reports what it cannot repair.
- A MIME parser cascade (go-message, then enmime, then the raw message) that
  survives a committed corpus of 110 pathological messages, plus a decoder for
  TNEF (`winmail.dat`) attachments.
- Server-side conversation threading over the References / In-Reply-To graph,
  with a normalized-subject fallback.

#### JMAP server

- JMAP core (RFC 8620): session, batching with back-references, result
  references, upload and download, standard request errors.
- JMAP Mail (RFC 8621): `Mailbox`, `Email`, `Thread`, `Identity`,
  `EmailSubmission`, `SearchSnippet` and `VacationResponse`, with reads and
  writes.
- Sending with an **undo window**: submissions go through a transactional
  outbox, are delivered over SMTP and appended to Sent exactly once; a
  cancelled submission is never transmitted.
- Push over Server-Sent Events (`EventSource`).
- JMAP Sieve (RFC 9661) over ManageSieve, and JMAP Quota (RFC 9425) carried
  from IMAP QUOTA.
- Vendor capabilities for what RFC 8621 does not cover: per-account
  preferences (`https://github.com/GrupoNU/muu/ns/prefs`), snooze and mute
  (`https://github.com/GrupoNU/muu/ns/triage`), and the filter, forwarding and
  forwarding-address model above Sieve (`https://github.com/GrupoNU/muu/ns/filters`).
  A client that never opts in sees a plain RFC 8620/8621 server.
- A JMAP conformance suite run in CI, cited clause by clause to the RFCs, with
  every gap listed as an explicit skip and its reason.

#### Webmail (PWA)

- A layout that follows Gmail's: top bar with centered search and settings,
  collapsible navigation rail, list and reading pane with a draggable divider,
  a floating composer card, quick settings panel, and a full settings page with
  search.
- On a phone, the menu button opens the folders and labels as a drawer over the
  list, with Settings at its foot, and Compose floats at the bottom right. Back, Escape, a tap outside or
  choosing a folder closes the drawer.
- Conversation view (can be turned off), with older messages collapsed, quoted
  text trimmed, and inline reply and forward at the foot of the conversation.
- Triage: archive, delete to Trash, star, read/unread, move, labels, report
  spam / not spam, block sender, unsubscribe, hover actions, and `z` to undo
  the last action.
- **Snooze** (a real IMAP move to a `Snoozed` folder, so other clients see it),
  **mute**, and **schedule send**.
- Search with Gmail's operators (`from:`, `to:`, `subject:`,
  `has:attachment`, `is:unread`, `in:`, `before:`/`after:`,
  `older_than:`/`newer_than:`, `OR`, `-` negation, quoted phrases),
  highlighted snippets, an advanced search panel, and visible refusal of
  operators that are not supported.
- Server-side filters, vacation responder and verified forwarding, compiled to
  Sieve on your own Dovecot. Scripts Muu did not write are preserved byte for
  byte.
- Labels stored as IMAP keywords, so other mail clients see them.
- The full Gmail keyboard map, matched by physical key position
  (`KeyboardEvent.code`) rather than by the character a layout produces.
- Installable PWA with real offline use: read and search what you have seen,
  write replies that wait in an Outbox and send themselves when the connection
  returns. Foreground notifications.
- Preferences stored on the server, so they follow the user between devices:
  reading pane, density, theme, undo-send window, remote images, signature,
  language (English and Spanish), and more.

#### Per-domain branding

- Each hostname can carry its own name, logo (with a dark-theme variant),
  icon, login image, colors and support, privacy and terms links, set with
  `muuctl branding`.
- The accent palette is derived from the brand's primary color with WCAG AA
  contrast guaranteed in both themes.
- Per-host PWA manifest, install icons and favicon (16 and 32 px), generated by
  `muud`. In the app, a host with a name and no logo shows its initial, never
  Muu's mark.
- **Brand admin panel**: a domain's administrator can edit their own host's
  brand from Settings, once an operator grants it (`muuctl branding grant`).
- **One host per mail domain**: `muuctl branding set -domains` binds mail
  domains to a host. A host that declares domains admits only their
  mailboxes; a host that declares none admits only domains no host claims;
  with no binding anywhere nothing changes. Enforced after the credentials are
  proven on every authenticated request (login, JMAP, push, blobs, the brand
  panel, delegated sessions); the webmail signs a wrong-host session out and
  links to the right address. A domain claimed by two hosts is refused on all
  of them and logged. Counted in `muu_auth_wrong_host_total{reason}`. On a
  host that declares domains, the JMAP Session advertises that host in its
  URLs, not the single `MUU_JMAP_EXTERNAL_URL`.
- A legal footer with the link to the source code of the running build, as
  the AGPL requires.

#### Security

- Three independent layers of HTML sanitization: `bluemonday` on the server
  for every HTML body served over JMAP (so third-party clients are protected
  too), DOMPurify in the client, and a sandboxed iframe without
  `allow-scripts` under a `default-src 'none'` Content Security Policy.
- A strict Content Security Policy for the application shell.
- Remote images are fetched only through an image proxy with HMAC-signed,
  account-bound URLs and SSRF protection on every redirect hop. Images are
  suppressed on mail the spam filter flagged.
- Links are never rewritten, read receipts are never sent automatically, and
  no third party is contacted to identify a sender (BIMI or initials only).
- **Credential lifecycle**: the user's password is never stored by the server.
  Muu runs each account on a Mailcow app password it mints itself, through
  one code path, with scopes derived from the account's state, a registry of
  every credential, two-step retirement, and diagnosis — not silent repair —
  of a credential Mailcow refuses. Stored credentials are encrypted with
  AES-256-GCM under a master key held outside the database, with key rotation.
- Sign-in throttling per client and account plus a global budget of failed
  logins, so Muu never gets its own address banned by Mailcow's fail2ban;
  real client IPs behind a trusted proxy (`MUU_TRUSTED_PROXIES`); offline mail
  wiped from the browser on sign-out.

#### Accounts API and delegated sign-in (experimental)

- **Experimental, off by default.** An accounts API that lets an external
  system manage the mailboxes of one domain — create, read, update, suspend,
  resume, read-only retention, export, delete — authenticated by
  service-account keys bound to that domain (`muuctl service-account`).
  Enabled only by configuring a Mailcow write key.
- **Experimental, off by default.** Delegated sign-in: a configured external
  issuer signs a short-lived JWT that Muu exchanges for a session, restricted
  to the mail domains declared for that issuer. Enabled only by configuring
  `MUU_DELEGATED_ISSUERS`.
- The contract is published in
  [`docs/specs/L2-accounts-api-contract.md`](docs/specs/L2-accounts-api-contract.md)
  with an OpenAPI 3.1 description.

#### Operations

- `muuctl`, the operator CLI: master key generation and rotation, account
  provisioning, listing, disabling and credential rotation, branding, brand
  admins, and service accounts.
- Prometheus metrics on a separate listener (sync lag and health, watcher
  state, HTTP and JMAP method latency, SSE connections, submissions, Sieve,
  snooze and mute, credential state, accounts API and delegated sessions,
  build info) and a `/healthz` endpoint.
- Database migrations embedded in `muud` and applied at startup.

### Known limitations

- **Validated against one stack.** The sync engine was validated against
  Dovecot 2.3.21.1 as shipped by Mailcow. Mailcow 2026-11a and newer is
  supported (2026-11b is the tested version); older releases work only for
  mailboxes whose IMAP, SMTP and Sieve switches are all on. Other Dovecot
  deployments are untested.
- **Onboarding is per mailbox.** Each account is provisioned by an operator
  with `muuctl account add` (or by the experimental accounts API). There is
  no bulk import and no self-service sign-up.
- **Sign-in sends the mailbox password with each request.** The PWA keeps it
  in the tab's `sessionStorage` (never on disk, cleared on sign-out and when
  the browser closes) and the server validates it against Dovecot. Server-side
  sessions and "Sign in with Mailcow" (OAuth2) are planned.
- **Labels are limited to 26 per folder**, the durable IMAP keyword budget of
  Maildir, shared with the flags other mail clients set. Folders have no such
  limit.
- **Deleting a folder is slow** (seconds rather than milliseconds) because
  IMAP requires the folder to be released first.
- **One-click unsubscribe (RFC 8058) is partial**: the `mailto:` and link
  paths work; the server-side one-click POST is not built.
- **Not built:** Web Push (notifications need an open tab), multiple accounts
  in one session, mailbox delegation, S/MIME, the AI-dependent Gmail
  features (importance markers and inbox categories), and Mailcow domain
  administrators as an automatic source of brand admins. The full list, with
  reasons, is §6 of the [L3 plan](docs/specs/L3-gmail-class-plan.md).
- **JMAP gaps**, each recorded as an explicit skip in the conformance suite:
  `Email/queryChanges` always answers `cannotCalculateChanges`; a thread that
  disappears because its last message was destroyed is not reported by
  `Thread/changes`; `Mailbox/query` does not filter by name or sort as a tree;
  `EmailSubmission/query` does not filter by identity, email or thread; one
  account per credential.
- **The experimental APIs have not been exercised by a third-party issuer or
  portal in production.** Their contract may change in a minor release.

[1.0.0]: https://github.com/GrupoNU/muu/releases/tag/v1.0.0
