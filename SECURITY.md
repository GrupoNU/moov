# Security Policy

Moov Mail handles email: message content, credentials, and the connection to a
production mail server. A vulnerability here is not abstract. We take reports
seriously and we would rather hear from you early than read about it later.

## Supported versions

| Version | Supported |
|---|---|
| Latest `1.x` minor release (patch releases included) | Yes — security fixes |
| Older `1.x` minor releases | No — upgrade to the latest minor |
| `main` between releases | Fixes land here first; not a supported deployment target |
| Pre-1.0 commits | No |

Moov is maintained by a small team, and we would rather promise less and keep
it. **Security fixes are published as a patch release on the latest minor
release line, and nowhere else.** We do not back-port to earlier minors: within
1.x, a minor release does not break the configuration or the stored data of the
previous one, so upgrading to the latest minor is the supported path.

If that ever changes — a longer support window for a specific minor, or a 2.x
line running alongside 1.x — this table will say so before it happens.

**Report against a release tag** (or the commit hash, if you build from source).
The version of a running `moovd` is printed by `moovd -version` and exported as
the `moov_build_info` metric.

### Verifying the release images

Every release publishes two images, `ghcr.io/gruponu/moov` (`moovd` and
`moovctl`) and `ghcr.io/gruponu/moov-web` (the Caddy edge with the PWA), for
`linux/amd64` and `linux/arm64`. Both are signed with
[Sigstore cosign](https://docs.sigstore.dev/) in keyless mode: there is no
long-lived signing key to steal, and the signing identity is this repository's
release workflow running on a version tag. An SBOM and a build-provenance
attestation are attached to each image.

Verify an image before you run it:

```sh
cosign verify ghcr.io/gruponu/moov:<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/GrupoNU/moov/\.github/workflows/.+@refs/tags/v'
```

The same command, with `moov-web`, verifies the edge image. A signature from
any other identity — another repository, a branch rather than a tag, a fork —
is not ours. Pin images by digest in production once verified.

### Continuous scanning

Independently of reports, `main` and every pull request are checked
automatically (see `.github/workflows/`):

- **govulncheck** — fails when a known Go vulnerability is *reachable* from
  Moov's code, standard library included; it also runs weekly against an
  unchanged tree, so a newly published advisory surfaces without a commit.
- **npm audit** — fails on a high or critical advisory in the dependencies the
  PWA ships to the browser (`--omit=dev`), weekly as well.
- **CodeQL** — static analysis of the Go server and the TypeScript PWA, with
  the `security-extended` query suite.
- **Dependabot** — weekly update proposals for Go modules, npm packages, GitHub
  Actions and container images. `github.com/emersion/go-imap` is excluded on
  purpose: it carries local patches and is moved by hand.

Every GitHub Action is pinned to a full commit SHA, and each CI job is granted
only the permissions it needs.

## Reporting a vulnerability

**Please do not open a public issue or pull request for a security
vulnerability.**

Report it privately through **GitHub Security Advisories**:

1. Go to https://github.com/GrupoNU/moov/security/advisories
2. Click **Report a vulnerability**
3. Describe the issue

This creates a private advisory visible only to you and the maintainers, where
we can discuss, prepare a fix and coordinate disclosure. It also lets us credit
you properly and request a CVE when one is warranted.

If GitHub Security Advisories is not available to you for any reason, write to
**security@gruponu.com** with `[moov]` in the subject.

### What to include

The more of this you can provide, the faster the fix:

- What kind of issue it is, and what an attacker gains.
- Which component: sync engine, JMAP layer, PWA, accounts API, delegated
  sign-in, brand administration, image proxy, release images, deployment
  configuration.
- The affected release (or commit, if you build from source).
- Step-by-step reproduction, ideally with a minimal proof of concept.
- Any configuration required for the issue to be exploitable.
- Whether it is already public anywhere.

If you have a suggested fix, it is welcome — but please send it privately rather
than as a public pull request, since a fix commit often discloses the bug.

## What to expect

| Stage | Target |
|---|---|
| Acknowledgement of your report | within 3 business days |
| Initial assessment (severity, whether we can reproduce it) | within 7 business days |
| Fix or a concrete mitigation plan | depends on severity; critical issues take priority over all other work |

We will keep you updated as the fix progresses, tell you when it ships, and
credit you in the advisory unless you prefer to stay anonymous.

## Disclosure

We follow coordinated disclosure. We ask that you give us a reasonable window to
ship a fix before publishing — 90 days is our default, shorter if a fix lands
sooner, and we will tell you if a specific issue genuinely needs longer. If a
vulnerability is being exploited in the wild, tell us and we will move
immediately.

We publish an advisory when the fix is released, describing the issue and its
impact so that operators can judge their own exposure.

## Scope

**In scope** — anything in this repository:

- The sync engine, the JMAP layer, the PWA and their dependencies as we use them.
- Credential handling: the app-password provisioning and rotation flow,
  encryption at rest, key handling.
- Anything that lets one account read or modify another account's mail, or
  lets a service account, a delegated-sign-in issuer or a brand admin act
  outside the domain or host it was granted.
- The accounts API, delegated sign-in and the brand administration API,
  including when they are switched off (a disabled feature must be
  indistinguishable from an absent one).
- The release images and their signatures: an image published under
  `ghcr.io/gruponu/` that does not verify as described above, or that
  contains something its SBOM does not declare.
- HTML sanitization bypasses, script execution in rendered mail, and the image
  proxy (SSRF, request smuggling).
- Injection into IMAP, SMTP or Sieve commands.
- Configuration we ship that is insecure by default.

**Out of scope:**

- Vulnerabilities in Mailcow, Dovecot, Postfix or Rspamd themselves — report
  those to their own projects. If Moov's *use* of them is what creates the
  problem, that is in scope and we want to hear it.
- Attacks requiring an already-compromised server or physical access.
- `docker-compose.dev.yml` and other files explicitly marked as
  development-only, whose weak credentials are deliberate and documented.
- Missing hardening headers with no demonstrated impact, and automated-scanner
  output with no analysis attached.
- Social engineering of maintainers or users.

## Security properties we intend to hold

These are the invariants we consider security-relevant. If you can break one,
that is a vulnerability, even if nothing else looks wrong:

- **The user's own password is never persisted by the server.** At sign-in it
  is validated by a real IMAP login against Dovecot; the daemon remembers only
  an HMAC of a successful pair, under a per-process random key that is never
  written anywhere. The PWA keeps the credential in the tab's
  `sessionStorage` (cleared when the browser closes, erased on sign-out) to
  authenticate its requests. What Moov stores for its own background work is
  a separate, scoped Mailcow app password.
- **Stored credentials are encrypted with AES-256-GCM, with the master key held
  outside the database.** A database dump alone must not yield usable
  credentials.
- **Mail HTML is sanitized in three independent layers** — server-side with
  `bluemonday` (`internal/mailhtml`, every HTML body `moovd` serves over JMAP,
  whatever the client), in the client with DOMPurify, and inside an iframe
  whose sandbox grants neither `allow-scripts` nor `allow-same-origin`, under a
  `default-src 'none'` Content Security Policy. The server and client
  allowlists are the same policy written twice, and a test fails if they
  drift. The PWA shell itself runs under a strict CSP with no inline script
  other than one hash-pinned theme bootstrap.
- **Remote content in mail is proxied**, never fetched directly by the browser.
  Proxy URLs are HMAC-signed, bound to one account and expiring. The proxy
  refuses private, loopback, link-local and other non-public addresses (plus an
  operator-supplied deny list), checks the address it actually dials so DNS
  rebinding has no second resolution to exploit, re-checks every redirect hop
  (at most five, `http`/`https` only), caps the bytes it reads, and serves the
  result under `default-src 'none'; sandbox`. Images are additionally
  suppressed on anything the spam filter flagged, overriding the user's setting.
- **Links in mail are never rewritten.** No redirector, no tracking wrapper: the
  URL a user sees and follows is the one the sender wrote, byte for byte.
- **Read receipts are never answered automatically**, and never requested by
  default. `Disposition-Notification-To` is ignored.
- **No third-party lookup identifies a sender.** No favicon or logo fetching:
  sender identity is BIMI or initials. Nothing about opening a message reaches a
  server other than yours.
- **Access tokens are not credentials.** The short-lived tokens that let
  header-less browser contexts (EventSource, downloads) authenticate are
  single-scope and account-bound, expire in minutes, are revocable and die
  with the process; presenting one at the API endpoint must always fail.
- **A bound mail domain has exactly one host.** When an operator binds mail
  domains to hosts (`moovctl branding set -domains`), a mailbox authenticates
  only through the host that owns its domain, and a mailbox of an unbound
  domain only through a host that declares none — on every authenticated path
  (Basic, delegated Bearer sessions and their exchange and renewal, scoped
  tokens), checked on every request against the current binding. The check
  runs only after the credentials are proven, so it never reveals which
  domain is served where; a domain claimed by two hosts is refused on all of
  them.
- **Certificate verification is on by default, everywhere.** There is no
  global switch to disable it. The one per-connection escape hatch, for the
  Mailcow API (`MOOV_MAILCOW_INSECURE_SKIP_VERIFY`), exists for development
  and makes the daemon log a warning on every start while it is set.
- **Mailcow's mail store is never touched directly.** Everything goes through
  IMAP, SMTP, Sieve and the API.

## Attack surface that ships in 1.0

The surfaces below are new since the pre-1.0 pilot. Three of them are **off by
default** and exist only once an operator configures them; the configuration is
documented in [`deploy/README.md`](deploy/README.md) and the wire contract in
[`docs/specs/L2-accounts-api-contract.md`](docs/specs/L2-accounts-api-contract.md).
The accounts API and delegated sign-in are **experimental** in 1.0: their
contract may still change in a minor release, but their security invariants
below may not be weakened.

### Credential lifecycle (always on)

Moov runs each account's background work (sync, sending, Sieve) on a Mailcow
app password.

- **Moov mints those credentials itself** when it is given a Mailcow write key,
  through one code path, under a per-account lock, and proves the new
  credential against IMAP, SMTP and ManageSieve before swapping it in. An
  installation without a write key can still register an operator-made app
  password, which is validated the same way and labelled as operator-made.
- **Scopes follow the account's state.** A normal account gets IMAP, SMTP and
  Sieve; a read-only account gets IMAP and Sieve only, because withholding SMTP
  is what actually stops sending; a suspended, disabled or deleting account is
  never issued one.
- **Every credential Moov holds is recorded** in a registry, so ownership is
  never inferred from a name. Moov never deletes, on its own initiative, an app
  password it did not mint (an operator can retire one explicitly), and never
  deletes one by id without first confirming the id belongs to the named
  mailbox.
- **Retirement is two-step**: deactivate (reversible), then delete after an
  observation window.
- **A refused credential is diagnosed, not healed.** When Dovecot, Postfix or
  ManageSieve refuses a stored credential, Moov asks the Mailcow API why and
  records the answer; it never re-mints on its own, because a revoked app
  password is an administrator's decision.
- Stored credentials are sealed with AES-256-GCM under a master key held
  outside the database.

### The Mailcow write key (a new trust boundary)

`MOOV_MAILCOW_WRITE_KEY` is a **read-write** Mailcow API key held by the
long-running, network-facing daemon. Mailcow does not scope API keys by
domain, so this key can create and delete mailboxes and app passwords for
**every** mailbox on the server. Setting it is the operator's deliberate act of
opening a new trust boundary, and the boundary between one domain and another
is then Moov's own code:

- It is a separate variable from the CLI's key (`MOOV_MAILCOW_API_KEY`), which
  the daemon never reads, so enabling the CLI never enables the API.
- The key travels to the Mailcow API over verified TLS; disabling
  verification is a development-only switch that logs a warning on every
  start.
- The calls the daemon makes with it are enumerated in `deploy/README.md`.

A way to make one domain's consumer reach another domain's mailbox through this
key is a critical vulnerability.

### Accounts API and service accounts (experimental, off by default)

Enabled only when the Mailcow write key is configured.

- A **service-account key is bound to one domain**, and within it to the
  mailboxes the API itself created (or that an operator explicitly handed to
  it). Keys are issued from the shell only, printed once, and stored as a
  SHA-256 hash. Revocation is immediate.
- **The domain check runs before any Mailcow call**, in exactly one place, and
  is pinned by a test that fails if a foreign address reaches the Mailcow
  client at all.
- **No oracle.** The feature being off, a missing, malformed, revoked or
  under-scoped key, an address outside the key's domain and a mailbox that does
  not exist all return the **same 404, byte for byte**, as a route that does not
  exist. The cause is logged server-side and never sent.
- **The API cannot read mail.** No route returns a message, a subject or a
  mailbox listing; a mailbox session is refused on the API and a service-account
  key is refused on JMAP. Both directions are pinned by test.
- Each key has its own rate limit (120 requests per minute, burst 30), request
  bodies are capped, and every write is audited.
- Suspending or deleting an account also revokes its delegated sessions and
  the short-lived push and download tokens it minted.

### Delegated sign-in (experimental, off by default)

Enabled only when `MOOV_DELEGATED_ISSUERS` is configured. An external portal
signs a short-lived JWT; the browser carries it in the URL **fragment** (never
sent to any server, so it reaches no access log) and the PWA exchanges it for
an opaque Moov session.

- **Issuers are configured, not discovered.** Each entry pins the Moov host
  (checked against `aud`), the exact `iss`, and an **HTTPS-only** JWKS URL.
  Only EdDSA (Ed25519) and RS256 (at least 2048 bits) are accepted, `alg` is
  checked before the signature, `kid` is required, and a JWKS that repeats a
  `kid` has both keys refused.
- **Every issuer must declare the mail domains it may sign in to** (`domains`,
  mandatory and non-empty, exact match, no wildcards). A token whose subject is
  outside that list is answered exactly like an unprovisioned mailbox. Without
  this list, whoever held a portal's signing key could open any mailbox of the
  installation; a configuration without it does not start.
- **Replay is refused.** Every token's `jti` is recorded until the last instant
  the token could still be accepted (its expiry plus a 30-second clock skew),
  and a second presentation within that window is refused.
- **Sessions end.** A session has a sliding 12-hour idle expiry and an absolute
  ceiling (7 days by default). The issuer can revoke every session of a subject
  with a token signed for that purpose; signing out revokes the session
  server-side; suspending or deleting the account revokes them all.
- A refused token is one `401` with one message whatever failed; session tokens
  are never accepted from a query string.

### Brand administration API (on whenever branding is configured)

A domain's own administrator can edit their host's brand from the webmail.

- **Who is an admin is operator data**, granted from the shell per host and
  re-read on every request, so a revocation takes effect immediately.
- **The host is the one the admin is signed in on** (the `Host` header); there
  is no host in the URL to tamper with. A signed-in user who is not an admin of
  that host gets the generic 404.
- **Uploads are checked by their bytes, not their extension**: PNG, JPEG, WebP
  or GIF only, at most 2 MiB; SVG is refused because it is a document that can
  carry script and would be served from the login page's origin. Brand assets
  are served under `default-src 'none'; sandbox`.
- Writes are atomic, validated by the same code as the CLI, budgeted at 10 per
  minute per user, and audited. `MOOV_BRANDING_ADMIN=0` switches the API off.

Thank you for helping keep Moov and its users safe.
