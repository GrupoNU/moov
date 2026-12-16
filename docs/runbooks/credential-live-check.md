# Credential lifecycle: live check against a real Mailcow

Acceptance criterion 10 of [L2-credential-lifecycle](../specs/L2-credential-lifecycle.md):
run this against a real Mailcow after deploying Moov, and again after every
**Mailcow upgrade**. It exercises the parts no unit test can: the app-password
API, the protocol flags Dovecot and Postfix actually honor, and the
`Login denied` line Mailcow writes for a deactivated app password.

**Use a dedicated test mailbox.** Never run it on a person's mailbox: step 4
switches off an app password, and step 7 deletes one.

## Prerequisites

- Moov deployed as in the [operator guide](../../deploy/README.md), the test
  mailbox added as a Moov account, moovd running.
- The Mailcow write key enabled for moovd (`docker-compose.accounts.yml`,
  guide section 4.3). `moovctl` inside the moovd container uses it when it has
  no key of its own.
- A shell on the Docker host, in Moov's deployment directory (the one holding
  `docker-compose.yml` and `.env`, `/srv/moov/deploy` in the guide), and
  Mailcow's compose project at `/opt/mailcow-dockerized` (adjust `MC`).

## The script

```bash
#!/usr/bin/env bash
# Credential lifecycle live check. Prints PASS/FAIL per step; stops at the first FAIL.
set -u
T=moov-test@example.com                 # the dedicated test mailbox
MC=/opt/mailcow-dockerized              # Mailcow's compose directory
ctl() { docker compose exec -T moovd /usr/local/bin/moovctl "$@"; }
fail() { echo "FAIL: $*"; exit 1; }
pass() { echo "PASS: $*"; }
active_id() { ctl account list | awk -v t="$T" '$2==t {print $6}'; }
denied() { docker compose -f "$MC/docker-compose.yml" logs --since "$1" php-fpm-mailcow 2>&1 \
  | grep -c "MAILCOWAUTH: Login denied for user $T"; }

# 1. Rotate: mint, prove IMAP + SMTP + Sieve, store.
OLD=$(active_id)
ctl account rotate-credential "$T" || fail "rotate-credential"
NEW=$(active_id)
[ -n "$NEW" ] && [ "$NEW" != "$OLD" ] && [ "$NEW" != unknown ] || fail "no new Mailcow id (old=$OLD new=$NEW)"
ctl account list | awk -v t="$T" '$2==t' | grep -q 'imap+smtp+sieve' || fail "scopes"
pass "rotated $OLD -> $NEW, proven on every protocol"

# 2. moovd picks the new credential up: restart and watch for refusals.
SINCE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
docker compose restart moovd >/dev/null && sleep 40
[ "$(docker compose logs --since "$SINCE" moovd 2>&1 | grep -cE '"level":"ERROR"')" = 0 ] || fail "moovd logged ERROR"
[ "$(denied "$SINCE")" = 0 ] || fail "Mailcow refused moovd after the rotation"
pass "moovd runs on $NEW with no refusal"

# 3. The old credential, if Moov did not delete it, is retired in two steps.
#    (A Moov-minted predecessor is deleted by step 1 itself.)
if [ -n "$OLD" ] && [ "$OLD" != unknown ] && [ "$OLD" != "-" ]; then
  # 4. Deactivate: nothing is deleted, anything still using it is refused.
  ctl account retire-app-password "$T" "$OLD" -deactivate || fail "deactivate $OLD"
  pass "deactivated $OLD"
  # 5. Reactivate undoes it.
  ctl account retire-app-password "$T" "$OLD" -reactivate || fail "reactivate $OLD"
  ctl account retire-app-password "$T" "$OLD" -deactivate >/dev/null || fail "deactivate $OLD again"
  pass "reactivate undoes the step"
fi

# 6. The credential in use can never be retired, -force or not.
if ctl account retire-app-password "$T" "$NEW" -delete -force 2>/dev/null; then
  fail "deleted the credential the account runs on"
fi
pass "refused to delete the active credential $NEW"

# 7. Delete the old one (-force skips only the seven-day wait).
if [ -n "$OLD" ] && [ "$OLD" != unknown ] && [ "$OLD" != "-" ]; then
  ctl account retire-app-password "$T" "$OLD" -delete -force || fail "delete $OLD"
  pass "deleted $OLD"
fi
echo "ALL PASS"
```

## Observing `Login denied` by hand

Step 4 cannot provoke a refusal by itself: Moov already runs on the new
credential and the old secret is not stored anywhere. To see the line Mailcow
writes, sign in with the old app password from any IMAP client between steps 4
and 5, then:

```bash
docker compose -f /opt/mailcow-dockerized/docker-compose.yml logs --since 10m php-fpm-mailcow \
  | grep 'MAILCOWAUTH: Login denied for user moov-test@example.com'
```

The refusal does not count as a fail2ban strike (the password matched; only the
app password's state refused it).

## Reading the result

| Step fails | Likely cause |
|---|---|
| 1, "the app password does not allow SMTP/Sieve" | Mailcow changed how app-password protocol flags are stored or enforced: compare `app_passwd` columns with `internal/mailcow` |
| 1, "BaseURL is required" or "APIKey is required" | The write-key overlay is not enabled: `COMPOSE_FILE` in `.env` must list `docker-compose.accounts.yml`, and `secrets/mailcow_write_key` must exist |
| 2 | Dovecot caches a negative auth result for up to 60 s (`auth_cache_negative_ttl`); re-run once before investigating |
| 6 | A real bug in `retire-app-password`: stop and do not use the command |
