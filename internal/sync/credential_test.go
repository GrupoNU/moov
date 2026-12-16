package sync

import (
	"testing"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/store"
)

// Which diagnosed credential states the engine still adopts (credential
// lifecycle L2 §4.3). A revoked or disabled mailbox stops syncing; a
// credential that only lacks Sieve or SMTP must not take the inbox down.
func TestSyncableCredential(t *testing.T) {
	for state, want := range map[store.CredentialState]bool{
		store.CredentialActive:         true,
		credcheck.StateNeedsScope:      true,
		store.CredentialPending:        false,
		store.CredentialInvalid:        false,
		store.CredentialRevoked:        false,
		credcheck.StateMailboxInactive: false,
	} {
		if got := syncableCredential(state); got != want {
			t.Errorf("syncableCredential(%q) = %v, want %v", state, got, want)
		}
	}
}
