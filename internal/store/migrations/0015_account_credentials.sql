-- Moov Mail — migration 0015: the credential registry
-- (docs/specs/L2-credential-lifecycle.md, phase A, §4.1; decisions A-1, A-4,
-- A-5).
--
-- Until now Moov knew ONE thing about the Mailcow credential an account runs
-- on: `accounts.mailcow_app_password_id`, a single column that the next
-- re-issue overwrote. It could not say who made the credential, which
-- protocols it carries, whether it was ever proven, or what happened to the
-- one before it - and on the pilot that is how the in-use app password of a
-- mailbox with two of them was almost deleted as "unused".
--
-- `account_credentials` is the registry. It is the ONLY thing Moov trusts when
-- deciding what it owns (A-1): a name prefix can be imitated by anyone with
-- the Mailcow UI, a row written in the same transaction as the secret cannot.
--
--   source  moov      Moov minted it through the Mailcow API and may retire it.
--           operator  a person typed it into Mailcow; Moov never deletes it on
--                     its own (A-5).
--
--   state   active       the credential the account runs on. AT MOST ONE per
--                        account, enforced by a partial unique index.
--           superseded   replaced by a newer one, not yet removed from Mailcow.
--           deactivated  switched off in Mailcow (reversible), under observation
--                        before deletion (A-4).
--           retired      deleted from Mailcow.
--
-- The sealed secret stays on `accounts` (same AAD). The registry row is
-- written in the same transaction as the secret swap, by Store.SwapCredential.
--
-- BACKFILL. One `active` row per account that holds a secret and is not being
-- deleted:
--   - `mailcow_app_password_id` set  -> source 'moov' (the accounts API is the
--     only writer of that column), scopes derived from read_only, exactly as
--     M1 minted them;
--   - otherwise                      -> source 'operator', id NULL and scopes
--     empty until `moovctl account migrate-credentials` resolves them against
--     Mailcow. That includes accounts `moovctl account add` minted before this
--     migration: it printed the id and never recorded it, so Moov cannot prove
--     it owns them, and unproven means "not ours".
--
-- ADDRESSES. `accounts_email_key` is case-sensitive, so `User@x` and `user@x`
-- could be two accounts with two credentials. Every write path now lower-cases
-- the address, and a unique index on lower(email) makes the database refuse
-- what the code should never send. The index is created only when no such pair
-- already exists: refusing to start the daemon over a historical duplicate
-- would trade a latent problem for an outage. `moovctl account list` reports
-- the pair so an operator can resolve it.
--
-- COST: a new empty table, a backfill of one row per account (tens), and one
-- index over the accounts table. Sub-second.

-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS account_credentials (
    id                       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id               bigint      NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    -- Mailcow's app_passwd.id. NULL only for an operator credential whose id
    -- has not been resolved yet.
    mailcow_app_password_id  bigint,
    -- The mailbox the credential belongs to in Mailcow, lower case. Kept on the
    -- row (rather than read through the account) because it is what every
    -- delete is checked against (A-5).
    mailbox                  text        NOT NULL,
    -- Mailcow's app_name, for an operator reading the Mailcow UI. Never proof
    -- of ownership.
    name                     text        NOT NULL DEFAULT '',
    scopes                   text[]      NOT NULL DEFAULT '{}',
    source                   text        NOT NULL
        CHECK (source IN ('moov', 'operator')),
    state                    text        NOT NULL
        CHECK (state IN ('active', 'superseded', 'deactivated', 'retired')),
    created_at               timestamptz NOT NULL DEFAULT now(),
    -- When the credential last passed a probe of every protocol it carries.
    verified_at              timestamptz,
    -- When `state` last changed: the clock the two-step retirement reads (A-4).
    state_changed_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT account_credentials_mailbox_lower CHECK (mailbox = lower(mailbox)),
    CONSTRAINT account_credentials_scopes_known
        CHECK (scopes <@ ARRAY['imap', 'smtp', 'sieve']::text[])
);

-- At most one active credential per account.
CREATE UNIQUE INDEX IF NOT EXISTS account_credentials_one_active
    ON account_credentials (account_id) WHERE state = 'active';

-- One live row per Mailcow id per account. Retired rows are history, and
-- Mailcow may hand an id out again after a restore, so they are excluded.
CREATE UNIQUE INDEX IF NOT EXISTS account_credentials_live_id
    ON account_credentials (account_id, mailcow_app_password_id)
    WHERE mailcow_app_password_id IS NOT NULL AND state <> 'retired';

COMMENT ON TABLE account_credentials IS
    'Registry of the Mailcow app passwords Moov holds or has held (L2-credential-lifecycle §4.1). Ownership is decided by this table, never by a name prefix.';
COMMENT ON COLUMN account_credentials.source IS
    'moov: minted by Moov through the Mailcow API, Moov may retire it. operator: typed by a person, Moov never deletes it on its own.';

-- +goose StatementEnd

-- +goose StatementBegin

INSERT INTO account_credentials
    (account_id, mailcow_app_password_id, mailbox, name, scopes, source, state,
     created_at, verified_at, state_changed_at)
SELECT a.id,
       a.mailcow_app_password_id,
       lower(a.email),
       '',
       CASE
           WHEN a.mailcow_app_password_id IS NULL THEN '{}'::text[]
           WHEN a.read_only THEN ARRAY['imap', 'sieve']
           ELSE ARRAY['imap', 'smtp', 'sieve']
       END,
       CASE WHEN a.mailcow_app_password_id IS NULL THEN 'operator' ELSE 'moov' END,
       'active',
       a.updated_at,
       NULL,
       now()
  FROM accounts a
 WHERE a.imap_app_password IS NOT NULL
   AND a.deleting_since IS NULL
   AND NOT EXISTS (SELECT 1 FROM account_credentials c WHERE c.account_id = a.id);

-- +goose StatementEnd

-- +goose StatementBegin

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM accounts GROUP BY lower(email) HAVING count(*) > 1) THEN
        RAISE WARNING 'accounts holds addresses that differ only in case; the unique index on lower(email) was NOT created. Resolve them (moovctl account list), then: CREATE UNIQUE INDEX accounts_email_lower_key ON accounts (lower(email));';
    ELSE
        CREATE UNIQUE INDEX IF NOT EXISTS accounts_email_lower_key ON accounts (lower(email));
    END IF;
END
$$;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS accounts_email_lower_key;
DROP TABLE IF EXISTS account_credentials;

-- +goose StatementEnd
