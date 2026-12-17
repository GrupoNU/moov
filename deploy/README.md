# Moov Mail — operator guide

This guide is for someone who runs a [Mailcow](https://mailcow.email/) server
and wants to put Moov Mail in front of it: how to install it, operate it,
upgrade it and recover it. It assumes Docker and Mailcow administration, and
nothing about Moov.

Read it completely before you start. Moov holds credentials that open your
users' mailboxes, and every step below that looks like ceremony exists because
skipping it has a concrete failure.

Contents

1. [What you are installing](#1-what-you-are-installing)
2. [Requirements](#2-requirements)
3. [Installing](#3-installing)
4. [Optional features](#4-optional-features)
5. [Operating](#5-operating)
6. [Security notes](#6-security-notes)
7. [Troubleshooting](#7-troubleshooting)
8. [Reference](#8-reference)

The files this guide uses, all in this directory:

| File | What it is |
|---|---|
| [`docker-compose.yml`](docker-compose.yml) | The stack: `postgres`, `moovd`, `web` |
| [`docker-compose.accounts.yml`](docker-compose.accounts.yml) | Optional overlay that hands moovd a Mailcow write key (section 4.3) |
| [`env.example`](env.example) | Every non-secret setting, with its default. Copied to `.env` |
| [`secrets/README.md`](secrets/README.md) | The secret files, their owner and mode |
| [`Caddyfile`](Caddyfile) | The edge configuration baked into the `moov-web` image (reference; you do not edit it) |
| [`prometheus/`](prometheus/) | Example Prometheus scrape configuration and alert rules |

---

## 1. What you are installing

Moov is a webmail that sits **next to** Mailcow, not inside it. It keeps its
own copy of your users' mail in PostgreSQL, synchronised from Dovecot over
IMAP, and serves a progressive web app (PWA) to browsers over JMAP
(RFC 8620/8621).

### 1.1 The three containers

| Service | Image | What it does | Writes to |
|---|---|---|---|
| `postgres` | `postgres:17` (pinned by digest) | The Moov store: messages, threads, search index, accounts, preferences | volume `pgdata` |
| `moovd` | `ghcr.io/gruponu/moov` | The sync engine and the JMAP server, one daemon. The image also carries `moovctl`, the operator CLI | volumes `blobs` and `branding` |
| `web` | `ghcr.io/gruponu/moov-web` | The public edge: Caddy terminating TLS (automatic Let's Encrypt certificates), serving the PWA, proxying API routes to `moovd` | volumes `web_data` (certificates) and `web_config` |

Both Moov images are multi-architecture (`linux/amd64`, `linux/arm64`), run as
an unprivileged user (uid 65532), and are signed (section 3.2).

### 1.2 Networks

```
                         internet
                            │  :80 :443 (on MOOV_PUBLISH_ADDRESS)
                      ┌─────▼─────┐
                      │    web    │  TLS, PWA, /jmap* /branding* ... → moovd:8620
                      └─────┬─────┘
                   front    │   (pinned subnet, MOOV_FRONT_SUBNET)
                      ┌─────▼─────┐   :8080 /healthz /metrics (never published)
                      │   moovd   │
                      └──┬─────┬──┘
           internal      │     │      Mailcow's network (external)
     (no route out)      │     │
               ┌─────────▼┐   ┌▼────────────────────────────────────────┐
               │ postgres │   │ dovecot-mailcow  :143 IMAP, :4190 Sieve │
               └──────────┘   │ postfix-mailcow  :587 submission        │
                              │ nginx-mailcow    API (optional)         │
                              └─────────────────────────────────────────┘
```

- **`internal`** joins PostgreSQL and moovd, and is created with
  `internal: true`: the database has no route to Mailcow, to the edge or to the
  internet.
- **`front`** joins the edge and moovd. Its subnet is pinned
  (`MOOV_FRONT_SUBNET`, default `172.31.253.0/24`) because moovd believes
  `X-Forwarded-For` only from that subnet (section 6.4).
- **Mailcow's network** (`mailcowdockerized_mailcow-network` by default) is
  joined as an **external** network: this stack never creates, renames or
  deletes it. moovd dials Dovecot, Postfix and (optionally) the Mailcow API by
  container name. It is also moovd's way out to the internet — for the
  remote-image proxy and for fetching delegated sign-in key sets — because
  `internal` has none.

Only `web` publishes ports. moovd's API is reached through it, and moovd's
operational listener (`/healthz`, `/metrics`) is never published.

### 1.3 What Moov does to your mail server

Moov talks to Mailcow **only** over its public protocols and its HTTP API. It
does not modify Mailcow's configuration, its containers or its files, and
Mailcow's `./update.sh` does not know Moov exists.

| Protocol | Reads | Writes |
|---|---|---|
| IMAP (Dovecot, port 143, STARTTLS) | Every folder and message of each provisioned account | Flags and keywords, moves, folder create/rename/delete, drafts and the copy in Sent (`APPEND`), snoozed messages (moved and re-appended), label definitions (IMAP `METADATA`) |
| ManageSieve (Dovecot, port 4190) | The account's Sieve scripts | One managed script named `moov`, made active when the user saves a filter, vacation reply or forwarding. A script that was active before is **imported** into Moov's and kept, backed up as `moov-backup-<name>`, inactive. A user can re-activate their old script at any time, which parks Moov's filters |
| SMTP submission (Postfix, port 587, STARTTLS) | — | Mail the user sends |
| Mailcow HTTP API (optional, section 4.3) | Mailbox, domain, password policy, version, app passwords | App passwords (create, deactivate, delete — only ones Moov is allowed to touch); with the accounts API, mailboxes |

Every credential Moov holds is a **Mailcow app password**, sealed with
AES-256-GCM under a master key that only moovd holds (section 3.3). A user's
own mailbox password is used once, to prove the account, and never stored.

### 1.4 The rules this stack obeys

These are not preferences. Breaking one breaks something that is expensive to
notice and expensive to fix.

1. **Mailcow is never modified.** Moov joins Mailcow's network as an external
   network and talks to it over IMAP, SMTP, ManageSieve and its HTTP API, and
   nothing else.
2. **The vmail filesystem is never mounted** — not by this stack, not by a
   debug container, not "just to look". Mailcow's Dovecot runs with
   `maildir_very_dirty_syncs`, and a second writer on those files is
   guaranteed corruption. Every byte of mail arrives over IMAP.
3. **Dovecot is the source of truth.** Moov is a cache of the mailboxes: when
   the two disagree, Dovecot wins, and Moov's reconciler converges on it.
4. **No secret is an environment variable.** Every secret is a file under
   `secrets/`, mounted read-only and read through a `*_FILE` variable, so none
   shows up in `docker inspect`, in `/proc/<pid>/environ` or in a crash dump.
5. **Every container runs unprivileged**, with a read-only root filesystem, no
   Linux capabilities, `no-new-privileges`, and memory and process ceilings.

### 1.5 What is data and what is cache

The **mail** in Moov's store (messages, bodies, threads, the search index) is
derived from Dovecot and is, by design, a cache. But the store also holds state
that exists **nowhere else**:

- the provisioned accounts and their sealed app passwords;
- each user's preferences, identities (sender names and signatures), snoozes
  and mutes, scheduled and undo-pending outgoing mail;
- service accounts, delegated sessions and the accounts-API audit trail.

There is no one-command "rebuild from Dovecot", so treat the store as data and
back it up (section 5.4).

---

## 2. Requirements

### 2.1 Mailcow

| | |
|---|---|
| Tested | **2026-11b** |
| Supported | **2026-11a and newer** |
| Older | Works only for mailboxes whose own IMAP, SMTP and Sieve switches are all on |

Mailcow 2026-11a changed how app passwords are authorised ("Mailbox protocols
do not limit app passwords"). Before it, a mailbox with, say, `sieve_access`
off made every one of its app passwords fail on Sieve; since it, an app
password's own protocols are the only ones that count. Moov proves every
credential on every protocol it carries before keeping it (section 3.7), so on
an older Mailcow such a mailbox is refused with an error naming the mailbox
switch and this version.

Check your version in the Mailcow UI footer, or:

```bash
cd /opt/mailcow-dockerized && git describe --tags
```

Re-check this table, and run the [credential live
check](../docs/runbooks/credential-live-check.md) (section 5.9), after every
Mailcow upgrade.

### 2.2 Dovecot capabilities

| Capability | Needed for | If missing |
|---|---|---|
| `CONDSTORE`, `QRESYNC`, `IDLE` | Incremental sync and push | **Required.** moovd refuses the connection (`server lacks required capabilities`) |
| `UIDPLUS` | Drafts, the copy in Sent, snooze, moves | **Required** for writes: an append or move is refused rather than reflected wrongly |
| `NOTIFY` | One connection watching every folder of an account | Degrades to `IDLE` on the selected folder only (a warning is logged); new mail in other folders then waits for the reconciler |
| `METADATA` | Label definitions | Degrades to labels kept in the store |
| `SPECIAL-USE`, `LIST-STATUS`, `MOVE` | Folder roles, one-round-trip status, atomic moves | Degrade to heuristics, an extra `STATUS`, and copy + expunge |
| ManageSieve (port 4190) | Filters, vacation reply, forwarding | Those settings fail; mail still syncs |

Mailcow's stock Dovecot 2.3 provides all of them; NOTIFY also needs
`mailbox_list_index = yes`, which is Dovecot 2.3's default. Moov does its own
full-text search in PostgreSQL, so Dovecot's FTS (Mailcow's `SKIP_FTS`) makes
no difference to Moov.

**Check them** with a test mailbox, from the Mailcow host. Dovecot advertises
its full capability list only after login, so this logs in. The same command
proves the certificate name you will put in `MOOV_IMAP_SERVER_NAME`
(section 3.4):

```bash
# Run from Mailcow's directory; MAILCOW_HOSTNAME is in its mailcow.conf.
cd /opt/mailcow-dockerized
docker compose exec dovecot-mailcow doveconf -h mailbox_list_index   # expect: yes
grep ^MAILCOW_HOSTNAME mailcow.conf

openssl s_client -quiet -crlf -starttls imap -connect 127.0.0.1:143 \
  -verify_return_error -verify_hostname mail.example.com
# Then type (the password is echoed: use a test mailbox):
#   a LOGIN test@example.com <password>
#   b CAPABILITY
#   c LOGOUT
```

The `b CAPABILITY` line must contain `CONDSTORE QRESYNC IDLE UIDPLUS`, and
should contain `NOTIFY` and `METADATA`. If `openssl` refuses the certificate,
the name you passed to `-verify_hostname` is not the one on Mailcow's
certificate, and it is not the right `MOOV_IMAP_SERVER_NAME` either.

ManageSieve and submission must answer STARTTLS with the same certificate:

```bash
for p in sieve:4190 smtp:587; do
  openssl s_client -starttls "${p%%:*}" -connect "127.0.0.1:${p##*:}" \
    -verify_hostname mail.example.com </dev/null 2>/dev/null | grep 'Verify return code'
done
# Both lines must read: Verify return code: 0 (ok)
```

### 2.3 Accounts and app passwords

Moov signs in to Dovecot with a **Mailcow app password** per account, carrying
**IMAP, SMTP and Sieve**. There are two ways to get one, chosen per
installation:

- **Moov mints it** through the Mailcow API. This needs the optional write key
  (section 4.3), and it is the mode in which Moov can rotate and retire the
  credentials it holds.
- **An operator creates it** in Mailcow (the mailbox's *App passwords* tab,
  ticking IMAP, SMTP and Sieve) and registers it with `moovctl account add
  -app-password` (section 3.7). No Mailcow key leaves Mailcow. Moov never
  rotates or deletes such a credential.

Users sign in to the webmail with their **mailbox password** (or any password
Dovecot accepts for them): the login is checked against Dovecot by a real IMAP
LOGIN. Only mailboxes provisioned in Moov can sign in.

### 2.4 The host

- The **same Docker host as Mailcow**: moovd must join Mailcow's Docker network.
- Docker Engine with **Compose v2** (`docker compose`, not `docker-compose`).
- Memory: the stack's ceilings are 2 GB (PostgreSQL), 1 GB (moovd) and 256 MB
  (web), configurable in `.env`; plan about 3.5 GB on top of what Mailcow uses.
- Disk: Moov keeps message bodies as content-addressed blobs (identical
  attachments are stored once) plus PostgreSQL's index, so plan **roughly the
  size of the mailboxes you serve**, plus room for mailbox exports if you
  enable the accounts API (an export is a copy of a mailbox).
- `openssl` (secrets), and [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/)
  if you verify image signatures (recommended).

### 2.5 A public address for the web front

The `web` container needs **TCP 80 and 443** on a public address: 443 serves
the app, 80 answers Let's Encrypt's HTTP-01 challenge and redirects to HTTPS
(UDP 443 is HTTP/3, optional).

**On a Mailcow host, Mailcow's nginx already holds :80 and :443** on the main
address. Pick one:

- **A second public IP on the host (recommended).** Point Moov's hostname at
  it and set `MOOV_PUBLISH_ADDRESS` to it. Publishing on an explicit address,
  never on all of them, is what makes stealing Mailcow's listeners impossible
  rather than merely unlikely.
- **Narrow Mailcow's own listeners** to one address with `HTTP_BIND` /
  `HTTPS_BIND` in `mailcow.conf`, then publish Moov on the other. That is a
  change to Mailcow, made by you, and Mailcow's documentation governs it.

The edge cannot share a port with another web server, and the stock image
obtains certificates only through HTTP-01 or TLS-ALPN-01, both of which need
the standard ports. Putting Moov behind a reverse proxy you already operate is
possible but is not covered by this guide: that proxy must route exactly the
paths in [`Caddyfile`](Caddyfile) to moovd and stream server-sent events
unbuffered, and its subnet becomes the one moovd trusts for `X-Forwarded-For`.

Firewall: allow 80/tcp and 443/tcp (and 443/udp for HTTP/3) to that address.

### 2.6 DNS

One A (and AAAA, if the address has one) record per hostname in
`MOOV_DOMAINS`, pointing at `MOOV_PUBLISH_ADDRESS`, **before the first start**:
the certificate is issued over the public internet. Starting before the record
exists is harmless — Caddy retries and logs `could not get certificate` — but
the site has no certificate until then.

The webmail hostname is usually a new one (`webmail.example.com`): Mailcow's
own hostname (`mail.example.com`) stays with Mailcow.

---

## 3. Installing

Every command runs as root on the Mailcow host. The examples install release
`1.0.0`; replace it with the release you are installing, here and in `.env`.

### 3.1 Get the deployment files

From the release tag, so the compose file matches the images:

```bash
git clone --depth 1 --branch v1.0.0 https://github.com/GrupoNU/moov.git /srv/moov
cd /srv/moov/deploy
```

(Without git: download `https://github.com/GrupoNU/moov/archive/refs/tags/v1.0.0.tar.gz`
and use its `deploy/` directory.) Every `docker compose` command in this guide
runs from this directory, where `.env` lives.

The compose project is named `moov`, so containers, volumes and networks are
`moov-…` / `moov_…`. If that collides with something already on the host, set
`COMPOSE_PROJECT_NAME` in `.env` before the first start (and adjust the
`moov_` volume names in section 5).

### 3.2 Verify the images

Every release image is signed with [Sigstore cosign](https://docs.sigstore.dev/)
in keyless mode by this repository's release workflow, and carries an SBOM and
a build-provenance attestation. Verify both images before you run them:

```bash
V=1.0.0
for img in moov moov-web; do
  cosign verify "ghcr.io/gruponu/$img:$V" \
    --certificate-identity "https://github.com/GrupoNU/moov/.github/workflows/release.yml@refs/tags/v$V" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    > /dev/null && echo "$img: signature OK"
done
```

A signature from any other identity — another repository, a branch rather than
a tag, a fork — is not the project's. [`SECURITY.md`](../SECURITY.md) has the
details. Pull the verified tags and record their digests, so you can tell later
whether what runs is what you verified:

```bash
docker pull -q ghcr.io/gruponu/moov:$V && docker pull -q ghcr.io/gruponu/moov-web:$V
docker image inspect --format '{{index .RepoDigests 0}}' \
  ghcr.io/gruponu/moov:$V ghcr.io/gruponu/moov-web:$V
```

### 3.3 Create the secrets

Three files, all generated on the host. The full reference, including rotation,
is [`secrets/README.md`](secrets/README.md).

```bash
cd /srv/moov/deploy
umask 077
V=1.0.0

# The store password.
openssl rand -hex 32 > secrets/postgres_password

# The master key ("1:<base64>"): it seals every stored app password.
# moovctl's guidance goes to stderr and repeats the key, so it is discarded.
docker run --rm --entrypoint /usr/local/bin/moovctl \
  ghcr.io/gruponu/moov:"$V" key generate 2>/dev/null > secrets/master_key

# The bearer token /metrics demands (at least 32 characters).
openssl rand -hex 32 > secrets/metrics_token

# Readable by the containers' group (65532), writable by nobody.
find secrets -type f ! -name README.md ! -name .gitignore \
  -exec chown root:65532 {} + -exec chmod 0440 {} +
umask 022
```

**Back up `secrets/master_key` now, somewhere that is not this host and not
the same place as the database backups.** A database dump plus this key is a
full credential compromise; a dump without it is useless; losing it means every
account must be provisioned again.

### 3.4 Fill in `.env`

```bash
cp env.example .env
chmod 600 .env
$EDITOR .env
```

`.env` holds no secret, but it describes your installation; it is git-ignored.
[`env.example`](env.example) documents every variable with its default. The
required ones (`docker compose` refuses to start without them):

| Variable | Example | What it is |
|---|---|---|
| `MOOV_VERSION` | `1.0.0` | The tag of both images. Upgrading is changing this |
| `MOOV_DOMAINS` | `webmail.example.com` | The hostname(s) the browser uses, space- or comma-separated. Each gets a certificate |
| `MOOV_ACME_EMAIL` | `admin@example.com` | Contact of the Let's Encrypt account (expiry warnings) |
| `MOOV_JMAP_EXTERNAL_URL` | `https://webmail.example.com` | The URL the browser reaches, written into the JMAP session. With several hostnames, use the first one: the PWA always talks to its own origin |
| `MOOV_IMAP_SERVER_NAME` | `mail.example.com` | The hostname on Mailcow's certificate (`MAILCOW_HOSTNAME`). moovd dials Dovecot and Postfix by container name and verifies their certificate against this name |

Strongly recommended on a Mailcow host:

| Variable | Example | Why |
|---|---|---|
| `MOOV_PUBLISH_ADDRESS` | `203.0.113.20` | The address the edge publishes :80/:443 on (section 2.5). The default, `0.0.0.0`, collides with Mailcow |
| `MOOV_IMGPROXY_DENY` | `203.0.113.10,203.0.113.20` | Every public address of this host, so the remote-image proxy can never be pointed at the host itself (section 6.5) |

Check what you wrote; this prints the resolved configuration and fails on a
missing required value:

```bash
docker compose config --quiet && echo OK
```

### 3.5 Start

```bash
docker compose pull
docker compose up -d
docker compose ps
```

The order is enforced: `postgres` until healthy, then `moovd` (which applies
its database migrations before it serves, and is given up to two minutes to
become healthy), then `web`. After a minute all three should be `healthy`.

### 3.6 First checks

```bash
# Every container healthy:
docker compose ps

# moovd's log is JSON, one object per line. Nothing at ERROR level:
docker compose logs moovd | grep '"level":"ERROR"'
# (A "managesieve capability probe failed" ERROR means moovd could not reach
# Dovecot's ManageSieve at start: section 7.)

# The version actually running:
docker compose exec moovd moovd -version

# The edge reaches moovd (JSON, not HTML) and serves the PWA's security headers:
curl -s https://webmail.example.com/branding | head -c 200; echo
curl -sI https://webmail.example.com/ | grep -iE 'strict-transport|content-security'
```

The certificate may take a minute after the first start; `docker compose logs
web` shows the ACME exchange.

### 3.7 Add the first account

Accounts are provisioned with `moovctl`, run inside the moovd container (it
uses moovd's configuration, so it finds the store, the master key and Dovecot
by itself). `moovctl` never takes a password as an argument and the image has
no terminal tools, so the password is piped in:

**Without a Mailcow key** (the default installation), create an app password in
Mailcow for the mailbox — *Edit mailbox → App passwords*, ticking **IMAP, SMTP
and Sieve** — and register it:

```bash
read -rsp 'App password: ' PW; echo
printf '%s\n' "$PW" | docker compose exec -T moovd moovctl account add -app-password user@example.com
unset PW
```

**With the Mailcow key enabled** (section 4.3), give the user's mailbox
password instead and let Moov mint the app password:

```bash
read -rsp 'Mailbox password: ' PW; echo
printf '%s\n' "$PW" | docker compose exec -T moovd moovctl account add user@example.com
unset PW
```

Either way, before anything is stored the credential is proven by a real login
on all three protocols:

| Protocol | Where | Refusal |
|---|---|---|
| IMAP | `dovecot-mailcow:143` | "the mailbox password was rejected" (exit code 3) |
| ManageSieve | `dovecot-mailcow:4190` | "the app password does not allow Sieve" |
| Submission | `postfix-mailcow:587` | "the app password does not allow SMTP" |

Addresses are stored in lower case, as Mailcow stores them; adding an address
that already exists is refused (`-replace` replaces its credential in manual
mode). The sync engine looks for new accounts every 30 seconds, so there is
nothing to restart:

```bash
docker compose exec moovd moovctl account list
docker compose logs --since 2m moovd | grep -E 'adopting|initial sync'
```

The initial sync of a large mailbox takes a while (order of a minute per ten
thousand messages); the webmail is usable while it runs.

### 3.8 Sign in

Open `https://webmail.example.com` and sign in with the mailbox address and
its password. The PWA can be installed from the browser's address bar.

That is a complete installation. Everything in section 4 is optional.

---

## 4. Optional features

### 4.1 Branding a hostname

One installation can serve several organisations, each on its own hostname,
each with its own name, logo and colours: add every hostname to `MOOV_DOMAINS`
and give each a brand. Nothing else is duplicated.

**What branding covers.** The login panel (logo, name, tagline, splash image
or gradient, the "contact your administrator" link), the logo and name in the
top bar, the accent palette in **both** themes, the browser tab's title and
favicon, the PWA manifest's `name`, `short_name` and `theme_color`, the icons
of the installed app, and the icon on desktop notifications.

**What it never covers.** Layout, behaviour and keyboard: every shortcut, row
and menu is in the same place on every host. Status colours are not brand
colours either: red still means destructive and green still means sent.

#### How a host is resolved

By the request's `Host` header and nothing else. There is no `?brand=`
parameter, and the address being typed at login is never sent to find out:
either would make the login page an oracle for *which organisations exist on
this server*. **A hostname with no configuration is served Moov's own brand,
indistinguishable from a hostname configured to look like Moov.** An empty
branding directory is therefore a complete configuration.

Two caches sit in front of a brand, so a change shows **within a minute,
without a restart**, and a browser that already loaded the old one may keep it
up to five more minutes:

| | Duration | Where |
|---|---|---|
| Resolved document | 60 s | in moovd |
| `Cache-Control: public, max-age` | 300 s | browsers and shared proxies |

#### Binding mail domains to a host

Without a binding, **any mailbox of your Mailcow can sign in through any
hostname**: the hostname only picks the brand. To give each organisation its
own door, declare on each customer host the mail domains (the part after `@`)
whose mailboxes it serves:

```bash
docker compose exec moovd moovctl branding set -host webmail.acme.example -domains acme.example,acme-group.example
docker compose exec moovd moovctl branding set -host webmail.acme.example -domains ''   # unbind
```

The rule — **each mail domain has exactly one host**:

- A host that **declares** domains admits only mailboxes of those domains.
- A host that declares **none** (your generic host, an unbranded host, any
  hostname you never configured) admits only mailboxes whose domain **no**
  host claims.
- While **no** host declares any domain, every mailbox signs in through every
  host, exactly as before the binding existed.

A domain can be declared by one host only: `moovctl` (and the shared writer
behind it) refuses a domain another host already declares and names that host.
If two `branding.json` files claim the same domain anyway (edited by hand),
moovd binds it to **neither**: its mailboxes are refused on every host, and
moovd logs an `ERROR` naming the domain and both hosts on every reload (once a
minute) until one claim is removed. Domains are written in ASCII; an
internationalized domain goes in its `xn--` form. Wildcards are refused.

The binding is checked on **every authenticated request**, after the
credentials are proven — the login, every JMAP call, push, uploads and
downloads, the brand panel, and delegated sessions (which are minted only on
the host that owns the mailbox's domain). A wrong password on the wrong host
still gets the ordinary "invalid credentials" answer, so the binding never
tells a stranger which domain lives where. A correct password on the wrong
host gets a `403` whose body carries `"code": "wrongHost"` and, when one host
owns the domain, `"origin": "https://<that host>"`; the webmail shows "Your
account signs in at webmail.acme.example" with a link there (never an
automatic redirect). Refusals are counted in `moov_auth_wrong_host_total`
(section 4.7).

**Migration note.** A binding takes effect within a minute, without a restart.
Users of a newly bound domain who are signed in through **another** host are
signed out on their next request there — their session ends like a sign-out,
offline copy included — and told where to go. Tell them the new address
before you bind. `moovctl branding grant` refuses a brand admin whose mailbox
could not sign in through that host; the brand panel cannot change the binding
(it is operator data, like the admin list), and its *reset* keeps it.

#### Where brands live

In the `branding` volume, mounted at `/etc/moov/branding` (`MOOV_BRANDING_DIR`)
in the moovd container: one directory per host, named by the **lowercase
hostname without a port**. Only `[a-z0-9.-]` is accepted; anything else
resolves to "no configuration" rather than to a filesystem read.

```
/etc/moov/branding/
├── webmail.acme.example/
│   ├── branding.json
│   ├── logo.png
│   ├── logo-dark.png
│   ├── icon.png
│   └── splash.jpg
└── correo.other.example/
    ├── branding.json
    └── logo.png
```

Nothing here is secret: every byte is served to anonymous callers. Files are
written `0644` and directories `0755` by uid 65532, by both `moovctl` and the
brand panel (section 4.2).

#### Setting a brand with `moovctl`

`moovctl branding set` reads the images from a path **inside** the container,
so run it as a one-off container of the moovd service with your brand kit
mounted read-only:

```bash
cd /srv/moov/deploy
docker compose run --rm --no-deps -v /root/brand/acme:/brand:ro \
  --entrypoint /usr/local/bin/moovctl moovd \
  branding set -host webmail.acme.example \
    -name 'Acme Mail' -short-name 'Acme' \
    -tagline 'Acme corporate mail' \
    -support-url 'mailto:support@acme.example' \
    -privacy-url 'https://acme.example/privacy' \
    -terms-url 'https://acme.example/terms' \
    -logo /brand/logo.png -logo-dark /brand/logo-on-dark.png \
    -icon /brand/glyph.png -splash /brand/office.jpg \
    -color-primary '#0f766e' -color-on-primary '#ffffff'
```

`docker compose run` starts a fresh container with the service's image,
environment, user and volumes — the brand is written by exactly the binary
that serves it, with the same `MOOV_BRANDING_DIR` (`--entrypoint` because the
image's own entrypoint is the daemon). The reading commands work
the same way (or with `exec`, since they need no extra mount):

```bash
docker compose exec moovd moovctl branding show -host webmail.acme.example  # every field, and where the PWA icons come from
docker compose exec moovd moovctl branding list                              # every configured host
docker compose exec moovd moovctl branding unset -host webmail.acme.example # back to Moov's defaults
```

**`set` is incremental:** a flag you do not pass keeps its current value, so
adjusting a colour cannot silently delete the logo. A flag with an *empty*
value clears that field (`-logo ''`, `-logo-dark ''`, `-icon ''`); the file
itself stays on disk. The stored filename is always Moov's (`logo.png`,
`logo-dark.png`, `icon.png`, `splash.jpg`, from the sniffed type), never the
source filename. `unset` removes `branding.json` and the images it wrote (only
those, by their recorded names); `-keep-assets` leaves the images.

#### `branding.json`

Written by `moovctl` and by the brand panel; every field is optional:

```json
{
  "name": "Acme Mail",
  "shortName": "Acme",
  "tagline": "Acme corporate mail",
  "supportUrl": "mailto:support@acme.example",
  "privacyUrl": "https://acme.example/privacy",
  "termsUrl": "https://acme.example/terms",
  "logo": "logo.png",
  "logoDark": "logo-dark.png",
  "icon": "icon.png",
  "splash": "splash.jpg",
  "splashText": true,
  "colors": {
    "primary": "#0f766e",
    "onPrimary": "#ffffff",
    "splashFrom": "#042f2e",
    "splashTo": "#115e59"
  },
  "brandAdmins": ["ana@acme.example"],
  "domains": ["acme.example"]
}
```

- **`name`** — the product name in the UI and the tab (up to 64 characters).
- **`shortName`** — the label under the installed icon, **at most 12
  characters** (where launchers truncate); `moovctl` refuses a longer one
  rather than cutting it. Unset, it is derived from `name`: the name when it
  fits, otherwise its first word.
- **`tagline`** — the line under the name on the login panel (160 characters).
- **`supportUrl`** — where "contact your administrator" points. Only
  `https://`, `http://` or `mailto:`, so it can never become a `javascript:`
  URL on the page where passwords are typed. A value with spaces is refused.
- **`privacyUrl`, `termsUrl`** — *your* privacy policy and terms, shown in the
  legal footer (same schemes as `supportUrl`; unset renders no link). They sit
  beside three links that are **not** configurable: "Powered by Moov", the
  source code at the exact commit the bundle was built from, and the AGPL-3.0
  licence. That trio is a licence obligation (AGPL-3.0 §13 requires offering
  the source to anyone using the program over a network), so no brand can
  remove it.
- **`logo`, `logoDark`, `icon`, `splash`** — names of **files beside
  `branding.json`**, never URLs (an external URL would be a tracking pixel on
  the login page). `logo` is the wordmark for the top bar and login panel.
  `logoDark` is the wordmark for dark backgrounds, used on the login panel and
  in the dark theme; without it the light logo is drawn on a small light plate.
  `icon` is the square mark the installed app's icons and the favicon are
  rendered from (section *Icons* below). `splash` is the login panel's image.
- **`splashText`** — `false` hides the name, tagline and logo over the splash
  image, for artwork that already carries them (`-splash-text=false`). No
  effect without an image.
- **`colors`** — four seed tokens; CSS derives every hover, border and surface
  from them. Each must be a hex literal, `#rgb` or `#rrggbb` (named colours,
  `rgb()` and `hsl()` are refused). `primary` is the accent; `onPrimary` the
  text drawn on it; `splashFrom`/`splashTo` the login gradient, used without a
  splash image and as its backdrop while it loads. **Leave the splash colours
  out and they follow `primary`** (mixed 70% and 35% toward black); set either
  to pin it, set it to `""` to return to automatic.
- **`brandAdmins`** — see section 4.2. Never served publicly.
- **`domains`** — the mail domains whose mailboxes sign in through this host
  and no other (*Binding mail domains to a host*, above). Operator-only: set
  with `moovctl branding set -domains`, never from the brand panel. Never
  served publicly.

**An invalid field falls back to Moov's value for that field only**: a
malformed `#00ff0` gives Moov's accent with the rest of your brand intact; a
`branding.json` that is not valid JSON gives Moov's whole brand and says so in
moovd's log. A login screen that refuses to render is worse than one that
renders unbranded.

#### Images

Accepted: **PNG, JPEG, WebP and GIF**, decided by the file's content, not its
extension. **SVG is refused**, deliberately: an operator-supplied SVG served
from the webmail's origin would be a stored-XSS primitive on the page that
receives passwords. Export to PNG.

- **2 MiB per file**, enforced whenever the file is read.
- **4096 px maximum per side** for the logo, checked from the header before any
  pixel is decoded.
- **A WebP image displays fine but cannot become PWA icons** (its decoder is
  not vendored). The icons then come from the next link of the chain — `icon`,
  then `logo`, then Moov's own — and this is declared, never silent: `moovctl
  branding set` prints a note, `branding show` says in its `PWA ICONS` row
  which file is used and why, and moovd logs a warning. The same applies to an
  undecodable, oversized or missing image.

Recommended:

- **logo**: PNG with alpha, at least 512 px on the long side; a wide wordmark is
  right.
- **icon**: square, at least 512 px, PNG with alpha, with some dark in it (the
  favicon and the "any" icons are drawn on a transparent canvas, so an all-light
  glyph can vanish on a light tab; you get a warning). `moovctl` warns when an
  icon is more than 10% off square.
- **splash**: a photograph at least 1600 px wide. It is cropped to the panel
  (`object-fit: cover`) and shown exactly as uploaded: no tint, no scrim. The
  lettering switches to dark ink over a bright image by itself.

#### Icons

Generated on demand, cached, from `icon` when usable, else `logo`, else Moov's
own mark:

| Icon | Size | Padding | Plate |
|---|---|---|---|
| `icon-192`, `icon-512` | 192, 512 | 10% | transparent |
| `icon-maskable-192`, `icon-maskable-512` | 192, 512 | 20% | opaque, chosen from the mark |
| `apple-touch-icon` | 180 | 10% | opaque, chosen from the mark |
| `favicon-32` | 32 | none | transparent |

The favicon and the "any" icons are the mark exactly as uploaded. Where there
**is** a plate (Android adaptive icons keep only the inner 80% circle; iOS
discards alpha), its colour comes from the mark: the alpha-weighted mean
luminance of the icon's pixels is measured, and a dark mark (below 0.5) gets a
**white** plate, a light one gets your `primary`. A light mark on a
transparent favicon cannot be fixed honestly, so it is declared instead
(`branding show` and the brand panel warn).

#### Choosing the colour

Pick **one** primary that reads as text on white and let the app do the rest:
it derives both themes from it and **guarantees WCAG AA** — the accent clears
4.5:1 against both surfaces of its theme, and the label on a button clears it
against the accent's normal, hover and active steps. A colour that cannot is
**adjusted** in OKLCH lightness, keeping hue and as much chroma as sRGB allows;
a colour that already passes is used exactly. `onPrimary` is a hint, replaced
when it does not pass. When an adjustment happens the browser console says so:

```
[branding] Acme Mail: colours adjusted for WCAG AA — light: … | dark: …
```

If you see it, check the result with the organisation: a deeper variant of
their colour is usually better than shipping the adjustment.

#### Verifying

```bash
# "default": false means your configuration was found.
curl -s https://webmail.acme.example/branding | jq
# application/manifest+json, NOT text/html (text/html means the edge did not
# route /branding* to moovd):
curl -sI https://webmail.acme.example/branding/manifest.webmanifest | grep -i content-type
curl -s -o /dev/null -w '%{content_type}\n' https://webmail.acme.example/branding/icons/icon-192.png
```

Then in a browser: the tab's name and favicon, the install prompt's short
name, and *DevTools → Application → Manifest*. Browsers cache an **installed**
app's manifest and icons far beyond five minutes: to see new icons, uninstall
and reinstall the PWA.

### 4.2 Brand admins (Settings → Brand)

An organisation's own administrator can edit their hostname's brand from the
webmail, without shell access. Who may do that is operator data:

```bash
docker compose exec moovd moovctl branding grant  -host webmail.acme.example -user ana@acme.example
docker compose exec moovd moovctl branding revoke -host webmail.acme.example -user ana@acme.example
```

`grant` records the mailbox in `brandAdmins` of that host's `branding.json`
(creating the file with nothing else in it if the host has no brand yet; the
host keeps serving Moov's brand until someone configures one). A grant or a
revoke applies **on the next request**, no restart. The public `GET /branding`
never carries the list.

What the panel's API (`/branding/admin`) enforces:

- an admin edits **the hostname they are signed in on** (the `Host` header
  decides; there is no host in the URL);
- a signed-in user who is not an admin of that host gets the generic **404**
  of an unknown route;
- every write is validated by the same rules as `moovctl branding set`,
  written atomically, limited to **10 writes per minute per user**, and logged
  (`branding admin: write`, with host, actor, action, size and sha256);
- "back to Moov's brand" in the panel is like `unset`, **except the admin list
  survives**, so the panel stays reachable.

`MOOV_BRANDING_ADMIN=0` in moovd's environment turns the API off entirely
(every route answers the generic 404). It is on by default; the compose file
does not pass the variable, so set it in a `docker-compose.override.yml` if you
want it off (section 8.3).

### 4.3 The Mailcow write key (and what it enables)

By default Moov holds no Mailcow API key. Handing moovd a **read-write** Mailcow
API key enables, together:

- **minting** app passwords (`moovctl account add` with the mailbox password),
  **rotating** and **retiring** them (section 4.4);
- **diagnosing** a credential Mailcow refuses (section 4.4);
- **the accounts API** (section 4.5) — still unreachable until you issue a
  service-account key.

#### The trust boundary

**Mailcow does not scope API keys by domain.** The key can create and delete
every mailbox on the server and mint app passwords for every one of them. When
the accounts API is used, the only thing standing between one consumer and
another's mailboxes is **Moov's own check** that an address belongs to the
service account's domain — a single function, run before any Mailcow call,
pinned by a test that fails if a foreign address reaches the Mailcow client.
The blast radius of this key is the whole mail server and the boundary is
software: **protect it like a root password**, and like the master key keep it
out of the database backups.

What Moov does with it, and nothing else:

| Call | When |
|---|---|
| Read a mailbox, its domain, the password policy, the version | Before minting; at start |
| List a mailbox's app passwords | Before every delete or deactivation (to check the id belongs to that mailbox); `migrate-credentials` |
| Create an app password | Provisioning, rotation, the read-only transition |
| Delete an app password | One Moov minted, after its replacement is stored; `retire-app-password -delete` |
| Deactivate or reactivate an app password | `retire-app-password` only |
| Create, edit, delete a mailbox | The accounts API only |

Moov never deletes an app password by id alone: Mailcow's own delete takes a
bare id and, with an admin key, removes it from whichever mailbox owns it, so
Moov first lists the named mailbox's app passwords and refuses an id that is
not among them.

#### Turning it on

1. In Mailcow: *System → Configuration → Access → API*, create a **read-write**
   key and **restrict it to the address moovd connects from**. Mailcow honours
   that restriction strictly, and it is the one part of this boundary that is
   not Moov's code. moovd reaches Mailcow from its address on Mailcow's Docker
   network, not from the host's public IP; if you get it wrong, Mailcow's
   refusal names the address it saw:

   ```
   {"type":"error","msg":"api access denied for ip 172.22.1.250"}
   ```

   Authorise the address in the error. Note that this is a **different** error
   from a bad key (`authentication failed`), and that Mailcow returns both with
   **HTTP 200**: a check that looks only at the status code calls a rejected
   key healthy.

2. Store the key without echoing it into the shell history:

   ```bash
   cd /srv/moov/deploy
   install -m 0600 /dev/null secrets/mailcow_write_key
   $EDITOR secrets/mailcow_write_key      # paste the key, save
   chown root:65532 secrets/mailcow_write_key && chmod 0440 secrets/mailcow_write_key
   ```

3. Add to `.env`:

   ```bash
   COMPOSE_FILE=docker-compose.yml:docker-compose.accounts.yml
   MOOV_MAILCOW_HOST_HEADER=mail.example.com   # Mailcow's public hostname
   ```

4. `docker compose up -d`, then check the start-up lines:

   ```bash
   docker compose logs moovd | grep -E 'accounts api (enabled|disabled)|credential diagnosis'
   ```

The overlay ([`docker-compose.accounts.yml`](docker-compose.accounts.yml))
mounts the key as a secret and points moovd at Mailcow's API **by container
name**, `https://nginx-mailcow/api/v1` (`MOOV_MAILCOW_BASE_URL`). Never use an
IP: Mailcow renumbers its containers. The hop is **verified TLS**: Mailcow's
nginx routes by the public hostname and its certificate names it, so the
request carries `MOOV_MAILCOW_HOST_HEADER` as `Host` and the certificate is
checked against it. Two knobs for unusual setups: `MOOV_MAILCOW_TLS_SERVER_NAME`
when the certificate's name differs from the Host header, and
`MOOV_MAILCOW_CA_FILE` (PEM, added to the system roots) for a private CA — the
latter is not passed by the overlay; add it in an override (section 8.3).
`MOOV_MAILCOW_INSECURE_SKIP_VERIFY=1` exists for development only and logs a
`WARN` on every start.

Turning it off: remove the `COMPOSE_FILE` line and `docker compose up -d`.
Every `/admin/accounts` route then answers the generic 404.

`moovctl` inside the moovd container uses the same key when it has none of its
own. moovctl also accepts `MOOV_MAILCOW_API_KEY` / `MOOV_MAILCOW_API_KEY_FILE`;
moovd never reads those, so a key given to the CLI does not enable the API.

### 4.4 Credential lifecycle

Moov keeps a registry of every Mailcow app password it holds or has held: who
made it, its Mailcow id, its protocols, and when it was last proven. The
registry, never a naming convention, decides what Moov owns.

```bash
docker compose exec moovd moovctl account list
```

| Column | Meaning |
|---|---|
| `STATE` | `active`, `read-only`, `suspended`, `disabled` or `deleting` |
| `SOURCE` | `moov`: minted by Moov, which may rotate and retire it. `operator`: made by a person; Moov never deletes it |
| `MAILCOW-ID` | Mailcow's app password id; `unknown` for an operator credential `migrate-credentials` has not examined |
| `SCOPES` | `imap+smtp+sieve` normally, `imap+sieve` for a read-only account |
| `VERIFIED` | When it last passed a login on every protocol it carries |

**The protocols are decided by the account's state, not by the operator**: a
read-only account's credential never carries SMTP, whoever re-mints it. A
suspended, disabled or deleting account is never minted for.

The commands below need the Mailcow write key (section 4.3).

**Rotate** — mint a new app password, prove it on IMAP, ManageSieve and SMTP,
store it, and only then delete the previous one (only if Moov minted it). Any
failure leaves the account on its previous credential. A running moovd uses the
new credential from its next connection; no restart.

```bash
docker compose exec moovd moovctl account rotate-credential user@example.com
```

**Move operator-made credentials onto Moov-minted ones:**

```bash
docker compose exec moovd moovctl account migrate-credentials          # dry run: writes nothing
docker compose exec moovd moovctl account migrate-credentials -apply   # deletes nothing either
```

The dry run identifies which Mailcow app password each account runs on (it
matches the stored secret against Mailcow's hashes), what would be minted, and
which app passwords would be left on the mailbox. `-apply` does it and prints
the command that retires each leftover.

**Retire an app password, in two steps.** An operator-made app password may be
what a person types to sign in, or what their phone uses, and Mailcow cannot
prove it unused. So retirement is reversible first:

```bash
# 1. Switch it off; nothing is deleted.
docker compose exec moovd moovctl account retire-app-password user@example.com 12 -deactivate
# 2. Watch Mailcow's log for seven days. Anything still using it is refused,
#    without a fail2ban strike:
docker compose -f /opt/mailcow-dockerized/docker-compose.yml logs --since 168h php-fpm-mailcow \
  | grep 'MAILCOWAUTH: Login denied for user user@example.com'
#    Undo step 1 with -reactivate.
# 3. Delete it.
docker compose exec moovd moovctl account retire-app-password user@example.com 12 -delete
```

`retire-app-password` refuses, before writing anything: an id that is not one
of that mailbox's app passwords; the credential the account runs on (rotate
first); and `-delete` of an app password deactivated less than `-min-age` ago
(default `7d`; `-force` skips that wait and nothing else). Before deactivating
anything, make sure each person knows how they sign in: someone who types an
app password should switch to their mailbox password first.

**Diagnosis of a refused credential.** When IMAP, SMTP or ManageSieve refuses
an account's stored app password, moovd asks the Mailcow API why and records
the answer; it never re-mints on its own:

| State | Cause | What fixes it |
|---|---|---|
| `revoked` | the app password was deleted or deactivated in Mailcow | sync stops, sessions end. Reactivate it in Mailcow, or `rotate-credential` |
| `needs-scope` | it lacks IMAP, SMTP or Sieve | only that protocol is refused. `rotate-credential` |
| `mailbox-inactive` | the mailbox is disabled or gone | sync stops; resumes when the mailbox is active again |
| (unchanged) | API unreachable, or the API says all is well | asked again after the interval |

At most one diagnosis per account per `MOOV_CREDENTIAL_CHECK_INTERVAL` (default
`15m`). Each diagnosis logs the mailbox and the exact command to run. Without
the write key there is no diagnosis: a refused credential shows as failing
logins in moovd's log and an open breaker (section 4.6).

An account registered before these proofs existed can answer the Settings
calls with `forbidden` and log `managesieve refused the account's stored
credential`: tick Sieve on its app password in Mailcow (Dovecot caches the
refusal for up to 60 s), or rotate it.

### 4.5 The accounts API and service accounts (experimental)

An external system — a portal, a CRM — can manage the mailboxes of **one
domain** through Moov without touching Mailcow: create them, read their usage,
update name and quota, suspend and resume them, move them into read-only
retention, export them, delete them. **It cannot read mail**: no route of this
API returns a message, a subject, a sender or a folder listing, and a
service-account key is not a mailbox credential (both directions are pinned by
tests).

The wire contract a consumer's developer reads is
[`docs/specs/L2-accounts-api-contract.md`](../docs/specs/L2-accounts-api-contract.md)
(with an [OpenAPI document](../docs/specs/openapi-accounts-and-delegated.yaml)).
This section is what the operator does.

Two switches, both off by default, independent of each other:

| | Turned on by | Off means |
|---|---|---|
| The API | the Mailcow write key (section 4.3) | every `/admin/accounts` route answers the generic 404 |
| A consumer's access | `moovctl service-account create` | no key exists, so nothing authenticates |

#### Service-account keys

Issued from the shell, never over the network:

```bash
docker compose exec moovd moovctl service-account create \
  -domain events.example.com -scopes accounts:write -name "Example portal"
docker compose exec moovd moovctl service-account list
docker compose exec moovd moovctl service-account revoke -id sa_...
```

- **One key, one domain** (`-domain` is required and cannot be widened).
- **Inside the domain, a key reaches only the mailboxes the API created.** A
  mailbox of the same domain provisioned with `moovctl account add` answers the
  key exactly like a foreign one (404). To hand an existing account to the API
  on purpose, and to take it back:

  ```bash
  docker compose exec moovd moovctl account manage expo@events.example.com
  docker compose exec moovd moovctl account manage -release expo@events.example.com
  ```

- `-scopes`: `accounts:read`, `accounts:write` (write implies read), comma
  separated; default `accounts:write`. `-name` appears in every audit line the
  key produces: give the consumer's name.
- **The key is printed once**, alone on stdout so it can be piped into a
  secret store; only its SHA-256 is stored. A lost key is revoked and reissued.
- **Rotation is issue, then revoke**: both keys are valid until one is
  revoked. `service-account list` shows `LAST USED`, which tells you whether
  the old key is still in traffic.
- Revocation is immediate; the audit lines a key wrote stay.

#### The no-oracle 404

The same 404, byte for byte, answers: the feature off; a missing
`Authorization` header; a malformed, revoked or under-scoped key; an address
outside the key's domain; an account that does not exist. Otherwise the API
would tell a consumer which domains and mailboxes the installation has. It also
means **the consumer learns nothing from the response when integrating** — the
answers are on your side:

- `docker compose logs moovd | grep '"msg":"accounts'` — the cause of each
  refusal is logged, never sent;
- `moovctl service-account list` — is the key active, is its domain what the
  consumer thinks, has it ever been used (`LAST USED` = `never` means the
  consumer is not using this key);
- the `accounts api enabled|disabled` start-up line.

Ask the consumer for the `X-Request-Id` they sent: Moov echoes it and writes it
on every audit and log line.

#### Limits and audit

- **120 requests per minute per key, burst 30**; over budget is `429` with
  `Retry-After`. A request body is capped at 16 KiB.
- `MOOV_ACCOUNTS_MAX_QUOTA_MB` (default `10240`) is the largest quota the API
  may grant; a create without a quota gets 2048 MB, the floor is 64. A request
  above the ceiling is a `400`, never silently clamped.
- Every **write** produces an audit row in the store and an `accounts: admin
  action` log line (actor, verb, address, result, `X-Request-Id`, the
  consumer's `reason`). Insist that consumers send reasons. A failed audit
  write does not fail the operation; the log line is the fallback record.

#### Read-only retention, export and deletion

- **Read-only is permanent** in this version: there is no route back (a
  consumer that needs reversibility suspends and resumes instead). The
  mechanism is that Moov **re-issues the account's app password without SMTP**
  (mint, store, then delete the old one), because Mailcow's `smtp_access`
  attribute alone does **not** block authenticated submission. Moov still
  clears that attribute, for the Mailcow UI. If the old app password cannot be
  deleted, an `ERROR` line names its id: **that credential still permits SMTP
  until you remove it in Mailcow.**
- **An export is one zip per mailbox** (one `.eml` per message plus a
  `manifest.json`) written under `exports/` in the blobs volume. Budget disk:
  an export is a copy of the mailbox (`moov_pending_exports` shows a queue
  forming). Its signed download URL is valid **24 hours**, needs no other
  credential and is bound to the hostname it was minted on; the file lives **7
  days**, then answers `410`.
- **Deletion is asynchronous**: `DELETE` answers `202` and the state becomes
  `deleting`. Sessions are revoked and the Mailcow mailbox deleted at once;
  Moov's own rows are purged in the background. Do not promise a consumer a
  deadline, and do not alert on `deleting` persisting. Whether Mailcow removes a
  mailbox's maildir from disk promptly has not been verified; if disk
  reclamation matters for a compliance answer, verify it on your installation.
  A second `DELETE` is a `409`; after the purge, `404`.

### 4.6 Delegated sign-in (experimental)

Lets an external portal sign its users straight into their Moov mailbox: the
portal mints a short-lived signed token (JWT), the browser carries it to Moov
in the URL **fragment**, and Moov exchanges it for an opaque session of its
own. The user never types a mailbox password. It works with or without the
accounts API.

Set in `.env` (single-quoted):

```bash
MOOV_DELEGATED_ISSUERS='[{"host":"webmail.example.com","issuer":"https://portal.example.com","jwksUrl":"https://portal.example.com/.well-known/jwks.json","domains":["example.com"]}]'
#MOOV_DELEGATED_SESSION_MAX=168h
```

A JSON array; each entry has exactly four fields:

- `host` — this webmail's hostname, **bare** (no scheme, no port); compared
  with the token's `aud`.
- `issuer` — the exact `iss` the portal puts in its tokens (string equality;
  never fetched).
- `jwksUrl` — an absolute **HTTPS** URL of the portal's public keys.
- `domains` — **required, non-empty**: the mail domains this issuer may open,
  as bare lower-case domain names, compared exactly (no wildcards; a subdomain
  is a different domain). Without it, whoever holds the portal's signing key
  could open every mailbox of the installation. A user outside the list is
  answered like an unprovisioned mailbox; narrowing the list and restarting ends
  the sessions the issuer could no longer mint, on their next request.

`MOOV_DELEGATED_SESSION_MAX` (default `168h`) is the absolute lifetime of a
session; sessions also expire after 12 hours idle.

**A malformed value stops moovd at start; an unset one disables the feature**
(every `/auth/delegated/*` route answers the generic 404). The daemon names the
offending entry by index. If moovd is running, the configuration was valid.

What the issuer must publish — give these rules to the portal's developers in
writing:

- a JWKS document over HTTPS, each key with `kid`, `use: "sig"` and `alg`;
- keys **EdDSA/Ed25519** (`kty: "OKP"`) or **RS256** (`kty: "RSA"`, at least
  2048 bits); `none`, HMAC and EC are refused before the signature is looked at;
- `kid` required in the JWKS and in the token header, and **never reused**
  (a repeated `kid` makes Moov refuse both keys);
- **publish a new key before signing with it** (Moov caches a key set for 10
  minutes and re-fetches on an unknown `kid` at most once a minute) and **keep
  the previous key at least one token lifetime** (5 minutes) after rotating.

If the JWKS cannot be fetched and no cached key matches, the exchange answers
`503` with `Retry-After`: look at the portal's JWKS endpoint, not at Moov.

The token never reaches a log: it travels in the URL fragment, which browsers
never send to a server, and the PWA posts it in a request body. **Never let an
integration move it into the query string.** A refused token is a single `401`
whatever failed (the reason goes to a debug log line); a refused account is a
`403` with `notProvisioned`, `suspended` or `disabled`.

### 4.7 Metrics and alerting

moovd serves Prometheus metrics on its operational listener, `:8080/metrics`,
which is never published. `/metrics` demands `Authorization: Bearer <token>`
with the token in `secrets/metrics_token`; `/healthz` is open (the container
healthcheck uses it) and says nothing but the version.

#### Reaching it

The listener is reachable from the networks moovd is on. Give Prometheus a
network of its own rather than joining `internal` (PostgreSQL), `front` (every
address there is trusted for `X-Forwarded-For`) or Mailcow's:

```yaml
# docker-compose.override.yml, next to docker-compose.yml
services:
  moovd:
    networks:
      - monitoring
networks:
  monitoring:
    name: moov-monitoring        # attach your Prometheus container to it
```

Compose reads `docker-compose.override.yml` automatically **unless
`COMPOSE_FILE` is set** (as it is when the accounts overlay is on); then add it
to the list: `COMPOSE_FILE=docker-compose.yml:docker-compose.accounts.yml:docker-compose.override.yml`.
Apply with `docker compose up -d`.

A quick check from that network:

```bash
cd /srv/moov/deploy
docker run --rm --network moov-monitoring curlimages/curl -s http://moovd:8080/healthz
docker run --rm --network moov-monitoring curlimages/curl -s -o /dev/null -w '%{http_code}\n' \
  http://moovd:8080/metrics                                   # 401: the token is enforced
docker run --rm --network moov-monitoring curlimages/curl -s \
  -H "Authorization: Bearer $(cat secrets/metrics_token)" \
  http://moovd:8080/metrics | grep -c '^moov_'                # non-zero; more once accounts sync
```

#### Scraping

[`prometheus/prometheus.yml`](prometheus/prometheus.yml) is a complete example:

```yaml
scrape_configs:
  - job_name: moov
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/moov_metrics_token   # a copy of secrets/metrics_token
    static_configs:
      - targets: ["moovd:8080"]
```

The copy of the token must be readable by the user Prometheus runs as (the
official image runs as `nobody`, uid 65534), which the `0440 root:65532`
original is not.

#### Alert rules

[`prometheus/alerts.yml`](prometheus/alerts.yml) carries the rules below,
validated with `promtool check rules`. Adjust thresholds to your installation.

| Alert | Expression | Meaning |
|---|---|---|
| `MoovDown` | `up{job="moov"} == 0` | Prometheus cannot scrape moovd |
| `MoovWatcherStalled` | `max by (account) (moov_sync_watcher_idle_seconds) > 360` | An account's push watcher has seen nothing for three heartbeat periods. A healthy watcher, even on a silent mailbox, never exceeds the heartbeat (2 min) by much |
| `MoovAccountNeverSynced` | `max by (account) (moov_sync_unsynced_seconds) > 300` | An account owned by the engine for five minutes without completing its initial sync; the log says why (`initial sync failed; will retry`) |
| `MoovStuckDivergence` | `sum by (account) (increase(moov_sync_stuck_divergences_total[1h])) > 10` | A mailbox the reconciler cannot repair; the WARN line `reconciler could not repair a divergence` names it |
| `MoovCredentialNeedsAction` | `sum by (state) (moov_account_credential_state{state=~"revoked\|needs-scope\|mailbox-inactive"}) > 0` | An account whose credential Mailcow refuses; the log names the account and the command (needs the write key) |
| `MoovExportQueueStuck` | `moov_pending_exports > 0` for 1 h | The export runner is not draining (accounts API) |

#### The catalogue

| Metric | Meaning |
|---|---|
| `moov_sync_lag_seconds{account}` | Seconds since the account last made any sync progress. Disabled accounts (suspended, deleting, `moovctl account disable`) produce no series |
| `moov_sync_watcher_idle_seconds{account}` | Seconds since the account's push watcher last did anything observable (an event, a pass, a heartbeat). **The stalled-watcher alert.** An account with no series has no watcher at all |
| `moov_sync_unsynced_seconds{account}` | Seconds the engine has owned an account without completing its initial sync. Present only while that is true. **The never-synced alert** |
| `moov_sync_stuck_divergences_total{account}` | Divergences the reconciler found, tried to repair, verified, and could not fix. **The unrepairable-mailbox alert** |
| `moov_sync_breaker_open{account}` | 1 while an account's circuit breaker is open: the control that stops a refused credential from hammering Dovecot until Mailcow's fail2ban bans moovd |
| `moov_sync_watcher_state{account}` | 1 watching, 0 idle, -1 failed |
| `moov_sync_passes_total{kind,outcome}` | Completed sync passes |
| `moov_parse_results_total{stage}` | Which stage of the MIME parse cascade produced each message; a jump in failures means a new class of message in the wild |
| `moov_jmap_http_requests_total{route,status}` | JMAP requests by route and status class |
| `moov_jmap_http_request_duration_seconds{route}` | Latency histogram, bucketed around 100 ms |
| `moov_jmap_method_calls_total{method,outcome}` | Per-method outcomes. JMAP returns HTTP 200 with an error *invocation*, so this, not the HTTP view, answers "is `Email/query` failing?" |
| `moov_jmap_method_duration_seconds{method}` | Latency by JMAP method |
| `moov_jmap_auth_attempts_total` | Authentication attempts by outcome |
| `moov_jmap_sse_connections`, `moov_jmap_sse_events_total` | Open push streams (a leak shows only here) and events sent |
| `moov_submissions_total{result}` | Outgoing mail: `sent` (SMTP 250 read and persisted), `failed` (permanent 5xx or retry cap), `canceled` (undo). A transient retry counts as none |
| `moov_scheduled_sends` | Submissions waiting for a scheduled time |
| `moov_snoozes_woken_total`, `moov_mutes_applied_total` | Snoozed messages returned; replies archived in muted conversations |
| `moov_sieve_script_pushes_total{result}`, `moov_sieve_verification_mails_total{result}`, `moov_vacation_updates_total` | Filters, forwarding verification mails, vacation changes |
| `moov_account_credential_state{state}` | Accounts per credential state (disabled accounts excluded). Non-zero `revoked`, `needs-scope` or `mailbox-inactive` is an operator action |
| `moov_credential_check_total{result}` | Credential diagnoses. A burst of `healthy` means Mailcow refused logins it should accept; a rising `unknown` means moovd cannot reach the API |
| `moov_admin_actions_total{action,result}` | Accounts-API writes by verb and `ok`/`error`. Watch the *rate* of `error`: a single one is a consumer sending a bad field |
| `moov_pending_exports` | Export jobs pending or running. Brief non-zero values are normal; one that stays high means the runner is stuck |
| `moov_delegated_exchanges_total{result}` | Delegated sign-ins: `ok`, `invalid` (the token was refused; deliberately not split by cause), `account` (the account could not be signed in). A rising `invalid` is a broken key rotation at the issuer or someone probing |
| `moov_delegated_sessions_active` | Live delegated sessions, read from the store at scrape time. A failed read emits **no series** rather than zero |
| `moov_auth_wrong_host_total{reason}` | Correct credentials presented on a host that does not serve the mailbox's domain (section 4.1, *Binding mail domains to a host*): `other_host` (the domain is bound elsewhere), `unbound` (a bound host reached by a domain nobody claims), `conflict` (two hosts claim the domain, so everyone of it is refused — an operator error worth alerting on). A burst after binding a domain is users still on the old address |
| `moov_build_info{version,commit,go}` | Always 1; identifies the running build |

`/healthz` is a **liveness** probe: it reports that the process and its HTTP
stack are up, and deliberately does not check the database — a health check
that failed on a PostgreSQL blip would make Docker restart a healthy daemon
into a crash loop. Store problems show as rising `moov_sync_lag_seconds` and in
the log.

---

## 5. Operating

### 5.1 Everyday commands

```bash
cd /srv/moov/deploy
docker compose ps                                   # state and health
docker compose logs -f moovd                        # follow the daemon
docker compose exec moovd moovctl account list      # accounts and credentials
docker compose exec moovd moovctl account disable user@example.com  # stop syncing, keep the data
docker compose restart moovd                        # rarely needed
```

`moovctl -h` lists every command; `moovctl <command> -h` its flags. Exit codes:
0 success, 1 failure, 2 usage error, 3 the mailbox password was rejected.

### 5.2 Logs

moovd logs JSON, one object per line, to the container log (rotated by Docker:
5 files of 20 MB per service):

```bash
docker compose logs moovd | grep '"level":"ERROR"'
docker compose logs moovd | grep '"level":"WARN"'
```

`MOOV_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; default `info`) sets the
verbosity. The JMAP request log records the path, never the query string and
never a header: the `Authorization` header is a password, and the query string
can carry short-lived capability tokens.

The edge (`docker compose logs web`) writes a JSON access log to stdout, with
every capability-bearing query parameter (`access_token`, `t`, `sig`, `token`)
replaced by `REDACTED`. If you put another proxy in front, apply the same rule.

### 5.3 Health

Docker runs each service's healthcheck: `pg_isready` for PostgreSQL, `moovd
-health` (the distroless image has no shell or curl, so the binary probes its
own `/healthz`), and a loopback-only `/healthz` listener inside the web image.
`docker compose ps` shows the result.

### 5.4 Backups

| What | Where | Why |
|---|---|---|
| **The database** | volume `moov_pgdata` | Accounts, sealed credentials, preferences, the mail index — see section 1.5 |
| **The blobs** | volume `moov_blobs` | Message bodies and attachments the database references by hash; also pending exports |
| **Branding** | volume `moov_branding` | Brands and brand admins |
| **`secrets/master_key`** | file | Without it every stored credential is unreadable. **Keep it apart from the other backups** |
| `.env`, `secrets/postgres_password`, `secrets/metrics_token` | files | Re-creatable, but restoring is faster with them |
| `moov_web_data` (optional) | volume | Certificates; without it they are re-issued on start (mind Let's Encrypt's rate limits if you rebuild often) |

The mail itself can always be fetched again from Dovecot, but there is no tool
to rebuild a store from scratch, so back up the database and the blobs
**together**. Take the database dump first and copy the blobs right after:
blobs are written before the rows that reference them and are only removed an
hour after they become unreferenced, so a dump followed by a blob copy is
consistent.

```bash
cd /srv/moov/deploy
umask 077                                   # the dump holds sealed credentials
B=/var/backups/moov/$(date +%F); mkdir -p "$B"

# 1. The database (custom format, compressed). Runs as the server's own user
#    over its local socket: no password needed.
docker compose exec -T postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$B/moov.dump"

# 2. The blobs and the branding volume, ownership preserved.
for v in blobs branding; do
  docker run --rm -v "moov_$v:/v:ro" -v "$B:/b" alpine tar -C /v -czf "/b/$v.tgz" .
done

# 3. The configuration (the master key goes to its own, separate place).
tar -C /srv/moov/deploy -czf "$B/config.tgz" .env secrets/postgres_password secrets/metrics_token
```

All of this runs while Moov is serving. A database dump is a copy of everyone's
mail index and their sealed credentials: store it encrypted and access-controlled.

### 5.5 Restore

Onto a new host (or after `docker compose down -v`), with the same release:

```bash
# 1. The files: section 3.1 at the SAME release as the backup, then put back
#    .env and the secrets, with the original master key.
cd /srv/moov/deploy
tar -C /srv/moov/deploy -xzf "$B/config.tgz"
install -m 0440 -o root -g 65532 /path/to/master_key secrets/master_key
chown root:65532 secrets/postgres_password secrets/metrics_token
chmod 0440 secrets/postgres_password secrets/metrics_token

# 2. PostgreSQL alone: creates its volume and an empty database. Wait until
#    its first-start initialisation has finished, not merely until it answers.
docker compose up -d --wait postgres
until docker compose logs postgres | grep -q 'init process complete'; do sleep 2; done

# 3. The database. --create recreates it with its database-level settings
#    (plan_cache_mode, set by the first migration); restoring into the existing
#    empty database would lose them.
docker compose exec -T postgres sh -c \
  'pg_restore -U "$POSTGRES_USER" -d postgres --clean --if-exists --create --exit-on-error' < "$B/moov.dump"

# 4. The volumes. `docker compose create` makes them (with the image's
#    ownership) without starting moovd.
docker compose create moovd
for v in blobs branding; do
  docker run --rm -v "moov_$v:/v" -v "$B:/b:ro" alpine sh -c "rm -rf /v/* && tar -C /v -xzf /b/$v.tgz"
done

# 5. Start everything.
docker compose up -d
docker compose exec postgres psql -U moov -d moov -Atc 'SHOW plan_cache_mode'   # force_custom_plan
docker compose exec moovd moovctl account list
```

moovd must **not** run before step 3: it would apply the migrations to the
empty database, and the restore would then collide with them. Mail that
arrived in Dovecot after the backup is picked up by the normal incremental sync.

Restoring a backup into a **newer** release works (moovd applies the missing
migrations at start). Restoring into an **older** release than the one that
wrote the backup does not.

### 5.6 Upgrading

Read the release notes ([`CHANGELOG.md`](../CHANGELOG.md)) first: they say
when a release changes the deployment files or carries a slow migration.

```bash
cd /srv/moov
git fetch --tags && git checkout v1.1.0       # the new deployment files; .env and secrets/ are untouched
cd deploy
git diff v1.0.0 v1.1.0 -- env.example docker-compose.yml   # anything new to set?
# back up (section 5.4), then:
sed -i 's/^MOOV_VERSION=.*/MOOV_VERSION=1.1.0/' .env
docker compose pull                           # and verify the new images (section 3.2)
docker compose up -d
docker compose logs -f moovd                  # "database migrations applied", then serving
```

- **Migrations** are embedded in moovd and applied, forward only, when it
  starts, before it serves (`MOOV_MIGRATE_ON_START=1` in the compose file). Most
  take well under a second; one that backfills a column over every stored
  message can take tens of seconds on a large store, and the release notes say
  so.
- **Downtime**: compose recreates moovd and web. moovd drains in-flight
  requests (up to 30 s), then the new one migrates and starts; the webmail is
  unavailable for that time plus the migration — usually seconds. Sync resumes
  from where it stopped; nothing is lost.
- The PWA updates itself: the edge marks the app shell `no-cache`, so open tabs
  pick up the new version on their next load.

### 5.7 Rolling back

- **No migration between the two releases:** set `MOOV_VERSION` back,
  `git checkout` the old tag, `docker compose up -d`.
- **A migration in between: never run the older release against the migrated
  database.** Restore the database backup taken before the upgrade (section
  5.5, with the older release), accepting that changes made since — new
  accounts, preferences, outgoing mail — are lost. Mail itself is resynced from
  Dovecot.

To see whether a release added migrations, compare
`internal/store/migrations/` between the two tags, or the schema version in the
database:

```bash
docker compose exec postgres psql -U moov -d moov -Atc 'SELECT max(version_id) FROM goose_db_version'
```

### 5.8 Rotating secrets

**Master key.** Supported without downtime: moovd and moovctl load several keys
at once, the first one seals, the others only open.

```bash
cd /srv/moov/deploy
# 1. A new key with a new id, FIRST, followed by the current one.
NEW=$(docker run --rm --entrypoint /usr/local/bin/moovctl ghcr.io/gruponu/moov:"$V" key generate -id 2 2>/dev/null)
{ echo "$NEW"; cat secrets/master_key; } > secrets/master_key.new
chown root:65532 secrets/master_key.new && chmod 0440 secrets/master_key.new
mv secrets/master_key.new secrets/master_key
docker compose up -d --force-recreate moovd     # a secret file is read at container creation
# 2. Re-seal every stored credential under the new key. Idempotent and
#    interruptible; -dry-run shows what it would do.
docker compose exec moovd moovctl key rotate
docker compose exec moovd moovctl account list   # the KEY column: every account on 2
# 3. Only then drop the old key: keep the first line, recreate.
head -n 1 secrets/master_key > secrets/master_key.new
chown root:65532 secrets/master_key.new && chmod 0440 secrets/master_key.new
mv secrets/master_key.new secrets/master_key
docker compose up -d --force-recreate moovd
```

Back up the new key before step 2. If `key rotate` reports a failure, keep the
old key loaded and re-run it. Use the next unused id each time (1–255).

**Metrics token:** replace the file, `docker compose up -d --force-recreate
moovd`, update the scraper.

**PostgreSQL password:** change it in the database first (`docker compose exec
postgres psql -U moov -c '\password moov'`), then replace the file and recreate
moovd. PostgreSQL reads the file only at first initialisation.

**Mailcow write key:** create the new key in Mailcow, replace the file,
`docker compose up -d --force-recreate moovd`, then delete the old key in
Mailcow.

**Mailbox credentials:** `moovctl account rotate-credential` (section 4.4).

### 5.9 After every Mailcow upgrade

Run the [credential live check](../docs/runbooks/credential-live-check.md)
against a dedicated test mailbox: it is the only test of the app-password API
and of the protocol flags Mailcow actually enforces. It needs the write key.
Without it, sign in to the webmail with a test account, send a message and save
a filter.

---

## 6. Security notes

[`SECURITY.md`](../SECURITY.md) has the reporting policy, supported versions and
image verification. What matters for the operator:

### 6.1 What is exposed

The edge serves the PWA and proxies exactly these paths to moovd's JMAP
listener (`:8620`): `/jmap*`, `/.well-known/jmap*`, `/session*`, `/raw/*`,
`/upload/*`, `/eventsource*`, `/branding*`, `/admin/*`, `/auth/delegated/*`.
Nothing else reaches moovd.

**`/metrics` and `/healthz` (`moovd:8080`) are not exposed, and the mechanism is
the routing, not the network**: the edge is on the same network as moovd and
could dial `:8080`, but no route names that port; `/metrics` through the edge
falls through to the PWA. A route to `moovd:8080` added to the edge's
configuration would publish the operational listener. Inside the host, every
container on Mailcow's network can reach `moovd:8080`, which is why `/metrics`
requires the token.

### 6.2 HTTP security headers

Every response carries HSTS (two years, subdomains, **no** `preload` — that
binds every subdomain of your registrable domain forever and is your decision,
not the image's), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`,
`Referrer-Policy: strict-origin-when-cross-origin` and a restrictive
`Permissions-Policy`. The PWA shell gets a strict Content-Security-Policy
(`script-src 'self'` plus the hash of one inline theme script, no
`'unsafe-inline'` script); moovd's own `default-src 'none'; sandbox` policy on
attachments, the image proxy and branding assets is never overwritten. Check
after a deployment:

```bash
curl -sI https://webmail.example.com/mail/inbox | grep -i content-security
```

### 6.3 Rate limiting

The stock edge has **no per-request rate limiter** (Caddy's `rate_limit` is a
third-party plugin, not in the image). The limits live in moovd and count what
matters:

- **Login lockout per client IP and account**, exponential (`Retry-After` grows
  over successive wrong passwords).
- **A global budget of failed upstream logins**, so an attacker rotating
  accounts cannot make moovd the address Mailcow's fail2ban bans. It is global
  by nature: a distributed attacker can spend it and push uncached logins into
  `429` for a while; signed-in sessions keep working.
- **Guesses at mailboxes Moov does not serve never reach Dovecot**: they get
  the same `401` as a wrong password and spend nothing from the global budget.
  The cost: a user whose mailbox was never provisioned sees "wrong password",
  not "ask your administrator".
- Successful logins are cached, so a signed-in user's traffic never repeats an
  IMAP LOGIN.
- The accounts API (120/min per key), brand admin writes (10/min per user) and
  delegated sign-in (30/min per IP on `/auth/delegated/exchange` and
  `/revoke`) have their own budgets.

### 6.4 Trusted proxies

Every per-IP limiter keys on the **client address**. Behind the edge, moovd's
TCP peer is always the edge, so it must be told which peers are its own
proxies: the compose file sets `MOOV_TRUSTED_PROXIES` to the `front` network's
pinned subnet (`MOOV_FRONT_SUBNET`). For a request from inside it, moovd takes
the client from `X-Forwarded-For` — the right-most entry that is not itself a
trusted proxy — and ignores the header from anyone else. The edge discards any
`X-Forwarded-For` a client sends and writes its own. `0.0.0.0/0` and `::/0`
are refused at start.

Without this, every client on the internet would be one client: twenty wrong
logins from anyone would spend the global budget, and a few wrong passwords
would lock a mailbox for everyone. Keep the `front` network for the edge and
moovd only: anything else attached to it could claim any client address.

### 6.5 The remote-image proxy

Remote images in mail are blocked by default and shown only through moovd's
proxy (`/jmap/imgproxy`, HMAC-signed URLs). It refuses — at signing, at every
dial and at every redirect, on what DNS answers rather than what the URL says —
every private, loopback, link-local, CGNAT and special-purpose address. It
cannot know which **public** addresses are this host's own: without
`MOOV_IMGPROXY_DENY`, an image URL pointing at the host's public IP makes the
proxy request Mailcow's own public pages from inside the host. List every
public address of the host there (comma-separated addresses or CIDRs).

Fetches are bounded: 6 concurrent per account and 64 per server, 10 s each; a
refused slot is a `503` and the image stays blocked.

### 6.6 Mail content

HTML in mail is sanitised **server-side** before it leaves moovd, so even a
third-party JMAP client never receives script; the PWA sanitises again and
renders it in a sandboxed frame without script under its own policy. The raw
message stays downloadable, never served as `text/html` inline.

### 6.7 Scoped tokens

Push streams and downloads, which cannot send an `Authorization` header, use
short-lived (10 minutes), single-scope tokens in the query string. They need no
configuration; their signing key is random per process, so restarting moovd
invalidates them all (the PWA re-mints). They are the reason the access log
redacts query parameters (section 5.2).

---

## 7. Troubleshooting

**`docker compose up` fails with `required variable … is missing a value`.**
A required `.env` value is empty (section 3.4). The message names it.

**`docker compose up` fails with `secret … file … not found`.** A file in
`secrets/` is missing (section 3.3). Compose checks before starting anything.

**`network … declared as external, but could not be found`.** Mailcow's network
has a different name: `docker network ls | grep mailcow`, then set
`MOOV_MAILCOW_NETWORK`.

**`Pool overlaps with other one on this address space`.** The `front` subnet
collides with a network on the host: set `MOOV_FRONT_SUBNET` to a free private
`/24`.

**`moovd` exits at start or stays `unhealthy`, and `web` never starts.** `web`
waits for a healthy moovd. moovd refuses to start rather than run degraded, and
says why on its last log line: `docker compose logs --tail 20 moovd`. Typical
causes: a malformed `MOOV_DELEGATED_ISSUERS`, an unreadable secret file.

**`permission denied` on a `/run/secrets/…` path.** The secret files' owner and
mode were not set: `chown root:65532` and `chmod 0440` (section 3.3).

**`web` logs `MOOV_DOMAINS is required` or `MOOV_ACME_EMAIL is not a plain
email address`.** The edge checks its variables and refuses to start
half-configured (exit 64).

**No certificate (`could not get certificate` in `docker compose logs web`).**
The DNS record does not point at `MOOV_PUBLISH_ADDRESS` yet, or :80 is not
reachable from the internet on that address. Caddy retries by itself.

**`port is already allocated` / `address already in use` for :80 or :443.**
Mailcow (or another server) holds the port on that address: set
`MOOV_PUBLISH_ADDRESS` (section 2.5).

**Certificate errors dialing Dovecot or Postfix (`x509: certificate is valid
for …`).** `MOOV_IMAP_SERVER_NAME` must be the hostname on Mailcow's
certificate, not the container name moovd dials (section 2.2 shows how to
check). Moov verifies against the certificate's name; it never disables
verification.

**`account add` fails with "the mailbox password was rejected".** Wrong
password, or an app password without IMAP. Dovecot caches a refusal for up to
60 s. **"does not allow Sieve/SMTP"**: tick that protocol on the app password,
or (older Mailcow, section 2.1) on the mailbox.

**`account add` without `-app-password` fails with `BaseURL is required
(MOOV_MAILCOW_BASE_URL)`.** Minting needs the Mailcow write key (section 4.3);
without it, use manual mode (section 3.7). The same applies to
`rotate-credential`, `migrate-credentials` and `retire-app-password`.

**`moovctl` says "cannot disable terminal echo, so the password would be
visible on screen".** The image has no terminal tools, so an interactive
prompt is refused rather than echoing the password. Pipe it in as section 3.7
shows, with `exec -T`.

**An account does not sync.** The engine picks up new accounts within 30 s.
Check `moovctl account list` (state `active`, credential `active`; anything
else is skipped on purpose so a refused credential does not feed fail2ban),
then the log for `adopting an account`, `initial sync failed` or a repeating
`discovering accounts failed`. `moov_sync_unsynced_seconds` shows an account
stuck before its first sync.

**New mail stops appearing, with no error.** The watcher probes its own session
after `MOOV_SYNC_IDLE_HEARTBEAT` (2 minutes) of silence and repairs it, logging
`watcher idle; probing the session`, `watcher heartbeat found divergence`
(events were lost upstream) or `watcher heartbeat failed; the session is dead,
reconnecting`. An account with none of those lines and a rising
`moov_sync_watcher_idle_seconds` has no watcher at all. The reconciler (every
15 minutes) is the second backstop.

**A mailbox keeps diverging.** `reconciler could not repair a divergence; it
persists` names it. A repair escalates to a full re-walk of the folder, with
backoff (15 minutes, doubling, up to once a day per folder) and at most one
walk per account per sweep; the walk is safe on a live account (it only adds
what is missing). Usual causes, in order: a message the parser refuses
(`moov_parse_results_total{stage="failed"}`), a UID Dovecot lists but will not
fetch, an engine bug — please report it.

**Filters or vacation fail with `forbidden`.** The account's app password lacks
Sieve (section 4.4).

**Filters, vacation and quota are missing for everyone, and moovd logged
`managesieve capability probe failed; the sieve/vacation/filter/quota
capabilities will NOT be served this run`.** moovd probes Dovecot's
ManageSieve once, at start; if Dovecot was unreachable then (Mailcow
restarting, a wrong `MOOV_MAILCOW_NETWORK`), those features stay off until
moovd restarts. Fix the cause, then `docker compose restart moovd`.

**The edge answers 502.** moovd is not reachable on the `front` network: `docker
compose ps` and `docker compose logs moovd`. `docker compose up -d` re-creates
the attachment; never use a manual `docker network connect`, which does not
survive the next recreation.

**`/branding/manifest.webmanifest` comes back as `text/html`.** A proxy in
front of Moov is not routing `/branding*` to moovd, so the PWA's fallback
answers and every hostname installs as Moov.

**A brand panel write fails with 500 ("writing the brand failed").** The
branding volume is not writable by uid 65532 — typically a volume created by
hand, or a host directory bind-mounted in its place: `chown -R 65532:65532` it.

**Blob writes fail with `permission denied`.** Same cause for the blobs volume:
it must be owned by 65532 (a volume created by the image is).

**A JMAP client reports `unknownCapability` for submission.** The deployment is
running a very old image; upgrade.

---

## 8. Reference

### 8.1 Environment variables

[`env.example`](env.example) is the reference for every variable the compose
file reads, with defaults. The compose file sets moovd's internal variables
(container names, ports, paths) itself.

### 8.2 `moovctl`

| Command | What it does |
|---|---|
| `account add [-app-password] [-replace] <email>` | Provision an account (section 3.7) |
| `account list` | Accounts and the credential each runs on |
| `account disable <email>` | Stop syncing an account, keeping its data |
| `account rotate-credential <email>` | Mint a new app password (write key) |
| `account migrate-credentials [-apply]` | Move operator-made credentials onto Moov-minted ones (write key) |
| `account retire-app-password <email> <id> -deactivate\|-reactivate\|-delete` | Retire an app password in two steps (write key) |
| `account manage [-release] <email>` | Let the accounts API act on an account it did not create |
| `key generate [-id N]` | Print a new master key |
| `key rotate [-dry-run]` | Re-seal every credential under the primary key |
| `branding set\|show\|list\|unset\|grant\|revoke` | Brands and brand admins (sections 4.1, 4.2) |
| `service-account create\|list\|revoke` | Accounts-API keys (section 4.5) |

Run them as `docker compose exec moovd moovctl …`, or as `docker compose run
--rm --no-deps -v <dir>:<dir>:ro --entrypoint /usr/local/bin/moovctl moovd …`
when a file from the host must be mounted.

### 8.3 Customising without editing the compose file

Settings the compose file does not pass (for example `MOOV_BRANDING_ADMIN`,
`MOOV_MAILCOW_CA_FILE`, the sync tuning variables in
[`internal/config`](../internal/config/config.go)) go in a
`docker-compose.override.yml` next to it:

```yaml
services:
  moovd:
    environment:
      MOOV_BRANDING_ADMIN: "0"
```

Remember to list it in `COMPOSE_FILE` when that is set (section 4.7). Keeping
your changes there, rather than in `docker-compose.yml`, keeps upgrades a plain
`git checkout`.
