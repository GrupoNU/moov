-- Moov Mail — migration 0014: which accounts the accounts API may act on
-- (security audit 2026-12-15, AUTHZ-6; contract §9 change log).
--
-- Until now a service-account key's DOMAIN was the whole boundary: a key for
-- a domain could read, change, suspend, export (a zip of all the mail) and
-- delete every mailbox Moov serves in that domain. The pilot keeps portal
-- mailboxes in a domain of their own (D-1), so that was safe by operation,
-- not by construction: a key ever issued for a domain that also hosts
-- people's mailboxes would have reached them.
--
-- `api_managed` makes the boundary the API's OWN mailboxes. The API's create
-- sets it; `moovctl account manage` is the operator's explicit grant for any
-- other account; everything else answers the API exactly like a foreign
-- mailbox (404).
--
-- BACKFILL: accounts the API already created keep working. They are the ones
-- with a successful, non-idempotent `create` line in the append-only audit
-- written AFTER the account row (an older line belongs to an earlier
-- incarnation of the same address, deleted and possibly re-added by hand).
-- An "idempotent" create line proves nothing - it is the API finding an
-- account that already existed, which is exactly the case to exclude.
--
-- COST: ADD COLUMN with a constant default is catalog-only; the UPDATE
-- touches only API-created accounts, found through account_audit's
-- (address, at) index.

-- +goose Up
-- +goose StatementBegin

ALTER TABLE accounts
    ADD COLUMN IF NOT EXISTS api_managed boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN accounts.api_managed IS
    'The accounts API may act on this account: created by it, or granted with moovctl account manage (AUTHZ-6).';

UPDATE accounts a
   SET api_managed = true
 WHERE NOT a.api_managed
   AND EXISTS (
       SELECT 1 FROM account_audit l
        WHERE l.address = a.email
          AND l.action = 'create'
          AND l.result = 'ok'
          AND l.note <> 'idempotent'
          AND l.at >= a.created_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE accounts DROP COLUMN IF EXISTS api_managed;

-- +goose StatementEnd
