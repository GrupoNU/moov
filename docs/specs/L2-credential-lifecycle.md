# L2 — Credential lifecycle

Status: **v2, phase A for sign-off** (2026-12-16) · Owner: maintainers
v1 (2026-12-15) was reviewed by three independent reviewers (security, Mailcow operations, product).
They found two blocking defects and several blind spots; v2 splits the work into three phases and
incorporates every accepted finding. §8 records what changed and why.

## 1. The problem

Every Moov account needs a credential Moov can use against Dovecot (IMAP), Postfix (SMTP) and
Pigeonhole (ManageSieve). Today:

- accounts are created by hand, and `moovctl account add -app-password` stores **any app password an
  operator typed into Mailcow**. On the pilot, 11 of 13 lacked `sieve_access`, so Filters, Forwarding
  and Vacation failed for months;
- nothing records **which** Mailcow app password an account runs on. One account had two,
  and the in-use one was almost deleted as "unused";
- the PWA signs people in with whatever password they type, which in practice was an app password,
  and keeps it in `sessionStorage` (audit AUTH-7).

## 2. Phases

| Phase | Scope | Status |
|---|---|---|
| **A** | **Credential hygiene.** Moov-minted credentials, a registry, scopes derived from account state, diagnosis, operator tooling, a safe migration. No change to how people sign in. | **this document, for sign-off** |
| **B** | **Spike "Sign in with Mailcow"** (Mailcow as OAuth2 provider): PKCE, 2FA, identity-provider-backed mailboxes, token lifetimes. | named; 1-2 days, after A ships |
| **C** | **Sign-in redesign** on B's result: OAuth2 first, password as fallback, server sessions, AUTH-7 closed. | separate spec after B; requirements already collected in §7 |

## 3. Phase A — decisions

| # | Decision | Why |
|---|---|---|
| A-1 | **Moov records every credential it holds** in a registry table, not by naming convention | A name prefix (`moov-webmail-*`) can be imitated; the registry is the only thing Moov may trust when deciding what it owns. |
| A-2 | **Scopes are derived from the account's state, never fixed**: normal = IMAP+SMTP+Sieve · read-only = IMAP+Sieve · suspended, deleting or disabled = **never minted** | v1's "always full scope" would have given SMTP back to read-only mailboxes. M1 blocks sending *by withholding SMTP*, the only control F0 proved effective. |
| A-3 | **Diagnose, do not self-heal** (in phase A) | Through IMAP, Mailcow's Lua passdb turns most backend failures into "password mismatch"; during maintenance every account would look rejected at once. And a deleted or deactivated app password is an admin's revocation: re-minting it overrides Mailcow, the source of truth. Repair is an explicit operator command. Automatic repair goes to phase C, behind a global circuit breaker. |
| A-4 | **Retire in two steps: deactivate (reversible), then delete** after an observation window | `sasl_log` keeps one row per (service, IP, user), overwritten in place, and everything through Moov carries moovd's IP, so it cannot prove an app password is unused. A deactivated one that something still uses shows up as `Login denied` in Mailcow's log, without bans; reactivating it undoes the step. |
| A-5 | **Moov never deletes a credential it did not mint**, and never deletes by id without checking the id belongs to the mailbox | Deleting by id only (`DeleteAppPassword`) could remove another mailbox's credential on a typo. |
| A-6 | **Declare supported Mailcow versions** | Mailcow changed app-password authorization in 2026-11a (`6a83b9e0`: mailbox protocol switches no longer restrict app passwords). `AllowsMoovScopes` assumes the old rule. |
| A-7 | **Manual mode stays, honestly labelled** | Installations that will not give Moov a Mailcow write key keep `-app-password`. It now validates IMAP + SMTP + Sieve (done 2026-12-15), and the account is labelled `source = operator`. |

## 4. Phase A — design

### 4.1 Registry (one migration)
`account_credentials` table:
`account_id`, `mailcow_app_password_id`, `mailbox`, `name`, `scopes text[]`, `source (moov|operator)`,
`state (active|superseded|deactivated|retired)`, `created_at`, `verified_at`.
- At most one `active` row per account (partial unique index).
- The sealed secret stays on `accounts` (unchanged AAD); the registry row is written in the **same
  transaction** as the secret swap.
- Backfill:
  - accounts with `mailcow_app_password_id` → `source = moov`;
  - the rest → `source = operator`, `mailcow_app_password_id` NULL until resolved. §4.4 resolves it by
    matching against `ListAppPasswords` hashes when the API returns them; otherwise it reports
    "unknown id".

### 4.2 Minting (one code path, used by `Provision`, `Reissue`, M1 read-only and the CLI)
1. Read the account state; derive the scopes (A-2). Refuse a suspended, deleting or disabled account.
2. Mailbox check through the API: exists, active, domain active. `Provision` already does this;
   **`Reissue` gains it**.
3. **Single-flight per account:** a PostgreSQL advisory lock keyed on `account_id`. Two `moovctl`
   runs, or `moovctl` racing the daemon, cannot mint twice.
4. Create the app password. The generator satisfies Mailcow's password policy, read from the API
   when exposed; otherwise a policy-proof alphabet and length.
5. **Prove it on every protocol it carries:** IMAP LOGIN, ManageSieve AUTHENTICATE, and SMTP AUTH
   when SMTP is in scope.
6. One transaction: seal, swap the secret, insert the registry row `active`, mark the previous row
   `superseded`.
7. **Only then** retire the superseded credential, and only if Moov minted it (A-5). This fixes the
   ordering bug in today's `reissueWithoutSMTP`, which deletes the old credential before recording
   the new id.
8. Nudge the daemon to reconnect with the new secret, using the existing provisioning nudge.

Any failure before step 6 deletes the just-minted app password (existing `ErrOrphanedAppPassword`
semantics) and leaves the account on its old credential.

### 4.3 Diagnosis (instead of self-healing)
- **One classifier** for "the stored credential was refused", fed by IMAP, SMTP and ManageSieve.
  `ErrSieveCredentialRejected` already exists for ManageSieve. It must **not** treat a transient
  failure as a rejection: ManageSieve today counts any non-OK as auth failure
  (`internal/sieve/client.go:183`), which has to be fixed.
- On refusal, ask the Mailcow API, never mint:
  - **registered id gone or inactive** → `revoked`: the account stops syncing, its sessions end, and
    the operator message names the admin action;
  - **scope missing** → `needs-scope`, plus the exact `moovctl account rotate-credential`;
  - **mailbox inactive** → `mailbox-inactive`;
  - **API unreachable** → `unknown`. Nothing changes and Moov retries later.
- Metrics: `moov_account_credential_state{state}` and `moov_credential_check_total{result}`.
  JMAP errors explain the cause (no bare `serverFail`, as already done for Sieve).

### 4.4 Operator tooling (`moovctl account …`)
- `list`: email, state, credential source, Mailcow id, scopes, last verified.
- `rotate-credential <email>`: §4.2. Prints old → new id.
- `migrate-credentials [-apply]`: dry-run by default. For every `operator` account, runs §4.2, then
  lists the operator-made app passwords left on that mailbox, with their ids and the retire commands.
  Deletes nothing.
- `retire-app-password <email> <id> -deactivate | -delete`:
  - verifies the id belongs to `<email>`;
  - refuses the active registry id;
  - `-delete` refuses an id that was not deactivated for at least `-min-age` (default 7 days) unless
    `-force`.
- `account add` and `account add -app-password` write the registry. Addresses are normalized to
  lower case everywhere, so `User@x` and `user@x` can no longer be two accounts.

### 4.5 Compatibility
- The accounts API: M1 create and read-only reissue move onto §4.2 (same wire, same
  behaviour). `api_managed` (AUTHZ-6) is untouched.
- Sign-in is unchanged in phase A. People keep signing in as today; the stored credential is
  decoupled from what they type. Retiring an operator app password that a person types to sign in
  is the visible risk, so the rollout (§5) checks it.

## 5. Phase A — rollout on the pilot
1. Deploy. Backfill.
2. `migrate-credentials` dry-run; the operator reviews.
3. `-apply` per account: first the dedicated test mailbox, then the maintainers' own account, then the rest.
   Verify sync, Sieve and send per account.
4. Before deactivating anything, **each person confirms how they sign in to Moov.** If they type an
   app password, they switch to their mailbox password first (reset in Mailcow if unknown).
5. `-deactivate` the leftovers. Watch Mailcow's log for `Login denied` on those ids for 7 days.
6. `-delete`, with the operator's OK per account.

## 6. Phase A — acceptance criteria (one test or more each)
1. Minting derives the scopes: a read-only account never receives `smtp_access`; suspended,
   deleting and disabled accounts are refused (regression test against M1's read-only flow).
2. Two concurrent mints for one account produce exactly one active credential and no orphan in
   Mailcow (test double with a barrier).
3. A failure at every step of §4.2 leaves the account working on its old credential, with no orphan
   (fault injection per step).
4. The superseded credential is retired only after the swap commits, and only if Moov minted it.
5. `retire-app-password` refuses an id of another mailbox, the active id, and `-delete` before
   `-min-age`.
6. The classifier: Mailcow API down → `unknown` and no change; id deleted → `revoked` and sessions
   end; scope missing → `needs-scope`; a ManageSieve transient `NO` is not a rejection.
7. `migrate-credentials` without `-apply` performs no write, to the store or to Mailcow (asserted
   on both doubles).
8. `list` shows source, id, scopes and verified time for every account.
9. Addresses are normalized: adding `User@x` after `user@x` is refused as a duplicate.
10. **Live check against the pilot's Mailcow with a dedicated test mailbox**: rotate, prove IMAP,
    SMTP and Sieve, deactivate the old one, observe `Login denied`, reactivate, delete. The script
    goes in `docs/` and runs again on every Mailcow upgrade. **Done:**
    [docs/runbooks/credential-live-check.md](../runbooks/credential-live-check.md), first run
    2026-12-16, all steps passed.
11. `deploy/README.md` documents the supported Mailcow versions, the write key's power ("this key
    can create and delete credentials for every mailbox: protect it like a root password"), and the
    rollout steps.

## 7. Phase C — requirements already collected (for the next spec)
From the v1 review; none of this is built in phase A.
- **Credential precedence:** an explicit `Authorization` header beats a cookie; a request carrying
  two identities is refused (otherwise a delegated portal tab could act as the cookie's mailbox).
- **Cookie hardening:**
  - `__Host-`, `HttpOnly`, `Secure`, `SameSite=Strict`;
  - a custom header on **every** POST, plus `Sec-Fetch-Site`/`Origin` checks, because SameSite
    does not separate sibling subdomains (`*.example.com`);
  - never accept the cookie on a CORS request.
- **"Keep me signed in" is opt-in.** The default is a browser session of about 12 h, so kiosks and
  shared PCs are safe and offline caching follows the choice. The opted-in session is longer,
  sliding and revocable.
- **Sessions page:** "sign out everywhere", sign-out propagated to every tab, SSE closed on sign-out
  and on suspension, revocation when the Mailcow password changes (if the API exposes it).
- **Proof of the human:** an IMAP LOGIN does not prove the mailbox password, because Mailcow tries
  app passwords first. So phase C's password path must either reject app passwords at sign-in, or
  give way to OAuth2 (B).
- **2FA and IdP mailboxes:**
  - 2FA mailboxes get "denied" on IMAP;
  - generic-OIDC mailboxes have no password path at all.
  - Only OAuth2 (B) or manual mode serves them.
- **Self-provisioning:**
  - per-domain configuration, disjoint from the accounts-API and delegated-issuer domains;
  - creation rate limits and a queue for initial syncs;
  - per-domain failure budgets;
  - a "new device" notice to the mailbox.
- **Enumeration:** "not provisioned" and "wrong password" must be indistinguishable, including in
  timing.
- **Basic for third-party JMAP clients:**
  - a documented, degraded exception that never self-provisions and can be switched off;
  - the destination is per-client tokens, then OAuth for public clients.
- **Multiple accounts per browser:** reserve the path now (offline store and wipe per account).
- **Repair:** if automatic repair is ever enabled, only for `needs-scope` with the registered id
  present, behind a global circuit breaker that stops repairs when many accounts fail at once.
- **Measurable targets:** time from first sign-in to a visible inbox; a real-browser gate (sign in,
  read, send, sign out, nothing readable left) against Mailcow with `moov-test`.

## 8. What v2 changed from v1, and why
- Self-healing removed from A, because it would re-enable SMTP on read-only mailboxes, undo admin
  revocations and fire en masse during Mailcow maintenance (all three reviewers).
- Scope derivation, registry, single-flight, policy-aware generator, ownership-checked delete, and
  the two-step retirement replacing the `sasl_log` plan, which cannot prove non-use (security and
  operations reviewers).
- The sign-in redesign moved to C behind an OAuth2 spike, because the password path cannot serve
  2FA or IdP mailboxes and cannot prove the human (product and operations reviewers).
- Supported Mailcow versions are now part of the contract (operations reviewer).
- Reviews: scratchpad `review-sec.md`, `review-ops.md`, `review-product.md` (2026-12-15), to be
  attached to the decision record when phase A ships.
