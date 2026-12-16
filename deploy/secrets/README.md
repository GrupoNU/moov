# deploy/secrets — the stack's secret files

Every secret the stack uses is a file in this directory, mounted read-only into
the containers that need it through compose `secrets:` (they appear under
`/run/secrets/`) and read through a `*_FILE` variable. No secret is ever an
environment variable, so none shows up in `docker inspect`, in
`/proc/<pid>/environ` or in a crash dump.

Everything here except this README and `.gitignore` is git-ignored. **Never
commit these files, and back up `master_key` somewhere that is not this
host**: losing it makes every stored credential unrecoverable.

| File | Needed | Read by | What it is |
|---|---|---|---|
| `postgres_password` | always | postgres, moovd | The store's password. ONE file for both: PostgreSQL reads it as `POSTGRES_PASSWORD_FILE`, moovd as `MOOV_DATABASE_PASSWORD_FILE`. |
| `master_key` | always | moovd | The AES-256-GCM key that seals every account's app password. |
| `metrics_token` | always | moovd | The bearer token `/metrics` demands (≥ 32 characters). |
| `mailcow_write_key` | only with `docker-compose.accounts.yml` | moovd | A Mailcow API key with write access, for the accounts API. |

## Creating them

Run as root on the Docker host, from `deploy/`, with the image version you
will run (the same `MOOV_VERSION` as in `.env`):

```bash
umask 077
MOOV_VERSION=1.0.0   # match .env

# The store password. Letters and digits only is simplest; any bytes but a
# newline work (moovd escapes the password itself).
openssl rand -hex 32 > secrets/postgres_password

# The master key ("1:<base64>"). The guidance moovctl prints goes to stderr
# and repeats the key, so it is discarded here.
docker run --rm --entrypoint /usr/local/bin/moovctl \
  ghcr.io/gruponu/moov:"$MOOV_VERSION" key generate 2>/dev/null > secrets/master_key

# The metrics token.
openssl rand -hex 32 > secrets/metrics_token

# Only if you enable the accounts API: paste the key Mailcow shows when you
# create it (System -> Configuration -> Access -> API, read-write, restricted
# to this host's Docker address), without echoing it into shell history:
#   install -m 0600 /dev/null secrets/mailcow_write_key && $EDITOR secrets/mailcow_write_key
```

## Owner and mode

Compose (without Swarm) bind-mounts each file as it is on the host: the
container sees the host's owner and mode. moovd runs as uid/gid **65532**
(distroless `nonroot`) and PostgreSQL as uid **999** with **65532** as a
supplementary group, so group 65532 is the "may read Moov's secrets" group:

```bash
find secrets -type f ! -name README.md ! -name .gitignore \
  -exec chown root:65532 {} + -exec chmod 0440 {} +
```

`0440 root:65532` means: nobody can write them, root and the two containers
can read them, and no other host user can. If moovd logs `permission denied`
on a `/run/secrets/...` path, this step was skipped.

Trailing newlines are fine — `openssl` and `echo` add one. moovd strips
trailing newlines from every secret file, as PostgreSQL's entrypoint does,
so the shared `postgres_password` reads the same in both containers.

## Rotating

- **metrics_token**: replace the file, `docker compose up -d --force-recreate moovd`,
  update the scraper.
- **postgres_password**: change it in the database first
  (`docker compose exec postgres psql -U moov -c "\password moov"`), then
  replace the file and recreate moovd. The file is only read by PostgreSQL
  at first initialization; afterwards the database holds the password.
- **master_key**: never by replacing the file — use `moovctl key rotate`,
  which re-seals every credential under a new key id (see the operator guide).
- **mailcow_write_key**: create the new key in Mailcow, replace the file,
  recreate moovd, then delete the old key in Mailcow.
