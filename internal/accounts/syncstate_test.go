package accounts

import (
	"testing"

	"github.com/GrupoNU/moov/internal/store"
)

// TestBrokenCredentialStatesAreSyncErrors: the credential diagnosis (L2
// credential lifecycle §4.3) can leave an account revoked, needing a scope or
// on an inactive mailbox. In every one of those the mailbox is not being
// synced as the consumer expects, so the accounts API must not call it ready.
// The states are written as literals on purpose: they are wire-visible values
// of accounts.credential_state, and this test pins them independently of the
// package that defines them.
func TestBrokenCredentialStatesAreSyncErrors(t *testing.T) {
	synced := store.AccountSyncSummary{EverSynced: true}
	for _, state := range []store.CredentialState{
		store.CredentialInvalid, store.CredentialRevoked, "needs-scope", "mailbox-inactive",
	} {
		a := store.Account{CredentialState: state}
		if got := syncStateOf(a, synced); got != SyncError {
			t.Errorf("credential %q: sync state %q, want %q", state, got, SyncError)
		}
	}
	for _, state := range []store.CredentialState{store.CredentialActive, store.CredentialPending} {
		a := store.Account{CredentialState: state}
		if got := syncStateOf(a, synced); got != SyncReady {
			t.Errorf("credential %q: sync state %q, want %q", state, got, SyncReady)
		}
	}
}
