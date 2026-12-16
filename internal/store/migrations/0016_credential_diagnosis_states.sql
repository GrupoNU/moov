-- Moov Mail — migration 0016: the credential diagnosis states
-- (docs/specs/L2-credential-lifecycle.md §4.3, decision A-3).
--
-- When Mailcow refuses an account's stored credential, Moov asks the Mailcow
-- API why and records the answer here instead of re-minting. Two answers had
-- no word in the 0002 vocabulary:
--
--   needs-scope       the registered app password exists and is active but no
--                     longer carries a protocol the account needs (IMAP,
--                     SMTP or Sieve). Fixed by `moovctl account
--                     rotate-credential`, or by restoring the scope in
--                     Mailcow.
--   mailbox-inactive  the mailbox itself is disabled (or gone) in Mailcow.
--
-- `revoked` (the registered app password was deleted or deactivated: an
-- administrator's revocation) already existed. `invalid` stays for its
-- existing reader (the accounts API's sync state) and is never written by the
-- diagnosis: an unexplained refusal changes nothing.
--
-- The sync supervisor only adopts accounts whose credential_state is
-- 'active', so both new states stop the engine from logging in with a
-- credential Mailcow refuses (and from feeding fail2ban).
--
-- COST: dropping and re-adding a CHECK validates the existing rows once; the
-- accounts table has one row per mailbox.

-- +goose Up
-- +goose StatementBegin

ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_credential_state_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_credential_state_check
    CHECK (credential_state IN ('pending', 'active', 'invalid', 'revoked',
                                'needs-scope', 'mailbox-inactive'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- The diagnosed states have no 0002 equivalent. 'invalid' is the honest
-- reading for both (the credential does not work), and it keeps the account
-- out of the sync engine exactly as the new states did.
UPDATE accounts SET credential_state = 'invalid'
 WHERE credential_state IN ('needs-scope', 'mailbox-inactive');
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_credential_state_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_credential_state_check
    CHECK (credential_state IN ('pending', 'active', 'invalid', 'revoked'));

-- +goose StatementEnd
