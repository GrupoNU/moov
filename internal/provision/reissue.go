package provision

import (
	"context"
	"errors"
	"fmt"

	"github.com/GrupoNU/moov/internal/store"
)

// ReissueOptions narrows what Reissue mints.
type ReissueOptions struct {
	// WithoutSMTP mints the read-only set (IMAP + Sieve) for an account that
	// is not marked read-only YET: the accounts API's read-only transition
	// mints the locked credential first and records the lock second. It can
	// only remove SMTP; nothing here can add a protocol the account's state
	// does not grant (see DeriveScopes).
	WithoutSMTP bool
}

// Reissue replaces an ALREADY PROVISIONED account's stored credential with a
// freshly minted one, through the one minting path (mint.go, §4.2).
//
// It is what a rotation is (`moovctl account rotate-credential`,
// `migrate-credentials`) and what the accounts API's read-only transition is
// (epic M1, contract §2.4): F0 measured that Mailcow's smtp_access:0 does NOT
// stop submission AUTH, so the only real lock is a credential that was never
// granted SMTP.
//
// It is a sibling of Provision rather than a branch inside it because it
// answers a different question. Provision starts from a HUMAN credential and
// proves the human owns the mailbox; Reissue starts from an account Moov has
// already provisioned. It needs no user password — there is none to ask for at
// this point in an account's life — and it never creates an account row.
//
// The caller does NOT choose the scopes. They are derived from the account's
// state (decision A-2): a read-only account is re-issued without SMTP whoever
// asks and for whatever reason, and a suspended, disabled or deleting account
// is refused with ErrAccountNotMintable before Mailcow is called.
//
// The superseded credential is retired here, after the swap committed and only
// if Moov minted it; Result says what happened to it.
func (p *Provisioner) Reissue(ctx context.Context, email string, opts ReissueOptions) (Result, error) {
	email = NormalizeAddress(email)
	if email == "" {
		return Result{}, fmt.Errorf("%w: Email is required", ErrInvalidRequest)
	}

	log := p.log.With("mailbox", email)

	account, err := p.accounts.GetAccountByEmailFold(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Result{}, fmt.Errorf("%w: %s", ErrNotProvisioned, email)
		}
		return Result{}, fmt.Errorf("reading the account to re-issue: %w", err)
	}

	log.Info("re-issuing the account's credential", "account_id", account.ID,
		"without_smtp", opts.WithoutSMTP)
	res, err := p.mint(ctx, log, account, opts.WithoutSMTP)
	if err != nil {
		return Result{}, err
	}
	log.Info("credential re-issued", "account_id", account.ID, "app_password_id", res.AppPasswordID,
		"scopes", ScopeNames(res.Scopes))
	return res, nil
}
