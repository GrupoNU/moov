package credcheck

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/GrupoNU/moov/internal/store"
)

// ErrCredentialUnusable is what a dialer returns instead of logging in with a
// credential Moov already knows Mailcow refuses. Every *StateError matches it.
var ErrCredentialUnusable = errors.New("credcheck: the account's stored credential is not usable")

// StateError says which state made the credential unusable, so the JMAP layer
// can explain the cause instead of answering a bare serverFail.
type StateError struct {
	AccountID int64
	State     store.CredentialState
	Protocol  Protocol
}

func (e *StateError) Error() string {
	return fmt.Sprintf("credcheck: account %d: the stored credential is %s; not logging in over %s",
		e.AccountID, e.State, e.Protocol)
}

// Unwrap makes errors.Is(err, ErrCredentialUnusable) hold.
func (e *StateError) Unwrap() error { return ErrCredentialUnusable }

// StateReader is the store read the Gate needs. *store.Store satisfies it.
type StateReader interface {
	GetAccount(ctx context.Context, id int64) (store.Account, error)
}

// Gate is asked by every dialer before it logs in with an account's stored
// credential. It reads the CURRENT state from the store — the account a
// long-lived watcher holds is a snapshot from when it was adopted — so a
// diagnosis recorded by any component takes effect on the next reconnect of
// every other one.
//
// Diagnoser is optional. Without one (an installation with no Mailcow key,
// where nothing diagnoses), the Gate still honors the states on the row.
type Gate struct {
	Accounts  StateReader
	Diagnoser *Diagnoser
}

// Check returns nil when the account's credential may be used over proto,
// a *StateError when it must not, or the store's error.
//
//   - revoked, mailbox-inactive and invalid refuse every protocol: Mailcow
//     will refuse them all, and each refused login feeds fail2ban.
//   - needs-scope refuses only the scopes the last diagnosis found missing.
//     An app password without sieve_access still reads and sends mail, and
//     stopping the sync over a missing Sieve scope would turn a broken
//     filters page into a dead inbox. When the missing set is not known (the
//     daemon restarted since the diagnosis), nothing is refused: the next
//     rejection is diagnosed again and repopulates it.
func (g Gate) Check(ctx context.Context, accountID int64, proto Protocol) error {
	if g.Accounts == nil {
		return nil
	}
	acct, err := g.Accounts.GetAccount(ctx, accountID)
	if err != nil {
		return fmt.Errorf("credcheck: reading the credential state of account %d: %w", accountID, err)
	}
	switch acct.CredentialState {
	case store.CredentialRevoked, StateMailboxInactive, store.CredentialInvalid:
		return &StateError{AccountID: accountID, State: acct.CredentialState, Protocol: proto}
	case StateNeedsScope:
		if g.Diagnoser == nil {
			return nil
		}
		if missing, ok := g.Diagnoser.missingScopes(accountID); ok && slices.Contains(missing, string(proto)) {
			return &StateError{AccountID: accountID, State: acct.CredentialState, Protocol: proto}
		}
	default:
		// active, and pending (which has no credential to try: the dialer
		// refuses it on its own).
	}
	return nil
}
