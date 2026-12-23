# The Muu documentation

This directory holds the project's reasoning, not its reference manual. If you
want to *run* Muu, go to [`deploy/README.md`](../deploy/README.md); if you want
to work on the PWA, [`web/README.md`](../web/README.md), and on the logic it
shares with the mobile app,
[`packages/core/README.md`](../packages/core/README.md); if you want to
contribute, [`CONTRIBUTING.md`](../CONTRIBUTING.md).

The project documents at the root of the repository:

| Document | Content |
|---|---|
| [`README.md`](../README.md) | What Muu is, what it does, and its status |
| [`CHANGELOG.md`](../CHANGELOG.md) | What each release contains, and its known limitations |
| [`SECURITY.md`](../SECURITY.md) | Supported versions, how to report a vulnerability, how to verify the release images, and the security invariants |
| [`CONTRIBUTING.md`](../CONTRIBUTING.md) | Development setup, testing policy, commit conventions |
| [`GOVERNANCE.md`](../GOVERNANCE.md) | Who maintains Muu, how decisions are made, how to become a maintainer |
| [`CODE_OF_CONDUCT.md`](../CODE_OF_CONDUCT.md) | The Contributor Covenant 2.1, and how to report a violation |
| [`LICENSE`](../LICENSE) | AGPL-3.0 |
| [`docs/brand.md`](brand.md) | The logo: files, sizes, colours, and why forks need their own |

What lives here is the record of **why the software is shaped the way it is** —
the decisions, the evidence they rest on, the specifications derived from them,
and the audits that checked whether the code actually did what was specified.
It is kept in the repository rather than in a wiki because a decision that
cannot be traced from the code is a decision nobody can safely revisit.

> **A note on language.** Most documents in this directory are written in
> **Spanish**, the working language of the team that started the project.
> Code, comments, commits, issues and every public-facing document (the root
> README, CHANGELOG, CONTRIBUTING, SECURITY, GOVERNANCE, the code of conduct,
> and the deploy and web guides) are in
> **English**. The Gmail canon (`research/06`) is in English because it quotes
> English-language sources throughout. You do not need Spanish to contribute:
> each package's `doc.go` restates its contract in English, and the
> specifications' acceptance criteria are mirrored in test names.

---

## `adr/` — the architecture decision

One document, and it is the one to read first.

- **[ADR-001 — Architecture](adr/ADR-001-arquitectura.md)** *(Spanish)* — Why
  Muu is a sync engine with its own store rather than an IMAP-direct client or
  a migration to a JMAP-native server; the stack; how it integrates with Mailcow
  without touching it; the security posture; and the measurable acceptance
  criteria for "Gmail-class" (§6) that every later document is held to.
  Accepted, and the rest of the repository is downstream of it.

## `research/` — the evidence

Nothing in the specifications is allowed to rest on memory or opinion. This is
where the sourcing lives.

- **[06 — The Gmail canon](research/06-gmail-canon.md)** *(English)* — The most
  important document here. It defines what "Gmail-class" actually means, with
  every claim cited to Google-authored documentation retrieved live on a stated
  date. It carries the three-question filter every feature had to pass, the
  catalogue of core versus secondary behaviour, a register of what could *not*
  be sourced (so it funds no decision), and a kill-list of features from other
  webmails that fail the filter, each with its reason.
- **[07 — The Gmail layout canon](research/07-gmail-layout-canon.md)** *(English)* —
  Where things are on the Gmail web screen, verified against the live product:
  top bar, rail, list, quick settings, the settings page, reader, composer.
- **[08 — The Gmail mobile canon](research/08-gmail-mobile-canon.md)** *(English)* —
  The same method applied to the Gmail apps for Android and iOS, with the
  platform differences, the account and notification model, and the
  maintainers' arbitrations for a native Muu client.
- **[05 — The Gmail-class surface](research/05-gmail-class-surface.md)**
  *(Spanish)* — The earlier study of a modern JMAP client's surface. Superseded
  as a product criterion by 06; it survives as a catalogue of *mechanisms*
  (how a thing is built, once Gmail has decided that it should exist).
- **[00 — Phase 0 synthesis](research/00-sintesis-fase0.md)** *(Spanish)* — The
  audited synthesis of the four founding studies, with the arbitrations and the
  risk register that fed ADR-001.
- **[01 — Competitive landscape](research/01-competitive-landscape.md)**,
  **[02 — JMAP deep dive](research/02-jmap-deep-dive.md)**,
  **[03 — Mailcow integration](research/03-mailcow-integration.md)**,
  **[04 — Sync engine prior art](research/04-sync-engine-prior-art.md)**
  *(Spanish)* — The four phase-0 studies: why no existing webmail fills this
  gap, why standard JMAP and how to subset it, how to authenticate and deploy
  against Mailcow without modifying it, and the lessons of everyone who built a
  mail sync engine before us.

## `specs/` — what was to be built

Two levels. An **L2** specifies one subsystem in enough detail that its
acceptance criteria become test names. The **L3** is the program that spans
them.

- **[L2 — Sync engine](specs/L2-sync-engine.md)** *(Spanish)* — Epics E1–E8:
  the IMAP layer, the store, the parser cascade, initial and incremental sync,
  the watcher, provisioning, observability. Contains the arbitrations about
  volatile state, the hybrid label model, and the two initial-sync paths.
- **[L2 — JMAP server](specs/L2-jmap-server.md)** *(Spanish)* — Epics J1–J4:
  the read-only JMAP surface, HTTP, authentication. Its closing milestone was a
  third-party JMAP client reading real mail through Muu.
- **[L2 — JMAP write](specs/L2-jmap-write.md)** *(Spanish)* — Writes, mailbox
  mutation, submission with an undo window, and SSE push.
- **[L2 — The PWA](specs/L2-pwa.md)** *(Spanish)* — The client: foundations,
  reading, the secure HTML renderer, writing and sending.
- **[L2 — Accounts API and delegated sign-in: the contract](specs/L2-accounts-api-contract.md)**
  *(English)* — The wire contract an external portal builds against: a per-domain
  accounts API behind service-account keys (create / suspend / read-only / export /
  delete, no-oracle 404s, the `{field, reason}` error vocabulary) and delegated
  sign-in (issuer-signed JWT in the URL fragment → Muu session). Published ahead
  of the implementation so consumers can start on a mock; the machine-readable half
  is [openapi-accounts-and-delegated.yaml](specs/openapi-accounts-and-delegated.yaml)
  with a response example for every status. The **operator's** half — issuing and
  rotating service-account keys, the Mailcow write key and its trust boundary,
  configuring issuers, and what the export and deletion clocks really promise —
  is [`deploy/README.md`](../deploy/README.md), "Managing a domain's mailboxes
  from outside".
- **[L2 — Credential lifecycle](specs/L2-credential-lifecycle.md)** — How Muu
  holds the Mailcow app password each account runs on: one minting path, scopes
  derived from the account's state, a registry of every credential, two-step
  retirement, and diagnosis of a refused credential without healing it. Phase A
  is built; phases B (Mailcow OAuth2) and C (sign-in redesign) are specified as
  requirements only. Its live check is a runbook, below.
- **[L2 — Brand administration](specs/L2-brand-admin.md)** — The Settings
  panel through which a domain's own administrator edits their host's brand:
  the role sources (an operator-granted list today; Mailcow domain admins
  designed, not built), the authenticated `/branding/admin` API, and its
  no-oracle and audit rules.
- **[L2 — Device sessions, native sign-in and discovery](specs/L2-device-sessions.md)**
  *(Spanish)* — Epic M1 of the mobile plan, audited and approved to build: muud as
  an OAuth authorization server for native apps (PKCE, DPoP bound to the
  phone's hardware key, refresh rotation with the lost-response case decided),
  the server-rendered sign-in page, one `sessions` table for delegated, device
  and browser sessions with deny-by-default scopes, QR pairing, the devices
  page and remote-wipe signal, and how an app finds the Muu of a mail domain.
  It opens with what the code does today and ends with its own weak points.
  Its "Contrato con M2" section is what the push epic builds on.
- **[L2 — Push and the notification relay](specs/L2-push.md)** *(Spanish)* — Epics
  M2 and M3 of the mobile plan: JMAP `PushSubscription` with VAPID and
  end-to-end encrypted payloads, what triggers a notification and what must
  not, the durable delivery queue, and `muu-relay`, the stateless binary that
  forwards the ciphertext to APNs and FCM. Carries the threat model, the
  contract it needs from device sessions, and the decisions awaiting the
  maintainers. Audited and approved to build.
- **[L3 — The Gmail-class plan](specs/L3-gmail-class-plan.md)** *(Spanish)* —
  The eleven-epic program (E0–E11) that took Muu from "a working webmail" to
  "measured against Gmail". It carries the ten technical arbitrations
  (GC-1…GC-10), the eight product decisions signed off (D-1…D-8), and — §6 —
  everything deliberately **not** built, each item with its size, its reason and
  its risk. Read §6 if you want to know what Muu does not do.
- **[L3 — Muu for the phone](specs/L3-mobile-app-plan.md)** *(Spanish)* — The
  plan for the native Android and iOS app (epics M0–M14): device sessions and
  account discovery, encrypted push through a relay, the app itself, and store
  publication, with the decisions awaiting approval.

## `runbooks/` — what an operator runs by hand

- **[Credential live check](runbooks/credential-live-check.md)** — Rotation,
  retirement and refusal against a real Mailcow, with a dedicated test mailbox.
  Run after deploying and after every Mailcow upgrade.

## `spikes/` — what was tested before it was trusted

Before any product code was written, the four assumptions that would have been
expensive to be wrong about were tested against a real Mailcow. These reports
record the hypotheses, the method and the results — including the results that
changed the plan.

- **[S1 — JMAP over Dovecot](spikes/S1-jmap-sobre-dovecot.md)** *(Spanish)* —
  Can JMAP work over an unmodified Dovecot, third-party client included?
- **[S2 — go-imap against Dovecot](spikes/S2-go-imap-dovecot.md)** *(Spanish)*
  — Do QRESYNC, CONDSTORE, IDLE and NOTIFY behave? (Answer: yes, with a patch
  set we carry; see `upstream/` below.)
- **[S3 — Full-text search benchmark](spikes/S3-benchmark-fts.md)** *(Spanish)*
  — Does PostgreSQL `tsvector`+GIN hold the Gmail-class bar at 5M messages? The
  three configurations it found to be mandatory are enforced by a test.
- **[S4 — The pathological MIME corpus](spikes/S4-corpus-mime.md)** *(Spanish)*
  — 110 deliberately broken messages, committed *before* the parser existed.
  The corpus itself is in [`testdata/mime-corpus/`](../testdata/mime-corpus/).
- **[V1 — Dovecot METADATA](spikes/V1-metadata-dovecot.md)** *(Spanish)* — A
  later verification that corrected an arbitration: it measured the durable
  keyword ceiling at 26 per folder, which is why labels are designed the way
  they are.

## `upstream/` — what we owe back

Notes on the patches Muu carries against its vendored `go-imap/v2`, written so
they can be upstreamed rather than kept.

- [`go-imap-0002-notify.md`](upstream/go-imap-0002-notify.md) — a NOTIFY encoder fix.
- [`go-imap-0003-modified.md`](upstream/go-imap-0003-modified.md) — exposing the
  `MODIFIED` response code.

---

## Reading paths

**"I want to understand the architecture in twenty minutes."**
[ADR-001](adr/ADR-001-arquitectura.md) → the spike results in
[00-sintesis](research/00-sintesis-fase0.md) §4.

**"I want to know what the product does and how good it is."**
[The Gmail canon](research/06-gmail-canon.md) §2 → §6 of the
[L3 plan](specs/L3-gmail-class-plan.md) for what it deliberately does not do.

**"I am about to change code in `internal/X`."**
That package's `doc.go` → the section of its L2 it names → the tests, which
carry the acceptance criteria in their names.
