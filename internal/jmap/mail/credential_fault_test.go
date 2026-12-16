package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/jmap"
	"github.com/GrupoNU/moov/internal/sieve"
	"github.com/GrupoNU/moov/internal/store"
	"github.com/GrupoNU/moov/internal/submit"
)

// A credential failure is an answer, not a fault (L2 credential lifecycle
// §4.3): every mapping site explains it — forbidden with the cause, or
// serverUnavailable when the server could not decide — and none of them
// answers a bare serverFail. The errors are wrapped the way the write
// executor and the dialers wrap them.
func TestCredentialFailuresAreExplained(t *testing.T) {
	wrap := func(err error) error { return fmt.Errorf("connecting for a write: %w", err) }
	cases := []struct {
		name     string
		err      error
		wantType string
		wantText string
	}{
		{"revoked", wrap(&credcheck.StateError{AccountID: 3, State: store.CredentialRevoked}),
			setErrForbidden, "revoked"},
		{"needs-scope", wrap(&credcheck.StateError{AccountID: 3, State: credcheck.StateNeedsScope}),
			setErrForbidden, "rotate-credential"},
		{"mailbox-inactive", wrap(&credcheck.StateError{AccountID: 3, State: credcheck.StateMailboxInactive}),
			setErrForbidden, "disabled"},
		{"imap rejection", wrap(fmt.Errorf("imap: login failed: %w", imap.ErrAuthRejected)),
			setErrForbidden, "refused"},
		{"smtp 535", wrap(&submit.Error{Phase: submit.PhaseAuth, Code: 535}),
			setErrForbidden, "refused"},
		{"imap tempfail", wrap(fmt.Errorf("imap: login failed: %w", imap.ErrAuthUnavailable)),
			setErrServerUnavailable, "retry"},
		{"sieve TRYLATER", wrap(fmt.Errorf("sieve: %w for x", sieve.ErrAuthUnavailable)),
			setErrServerUnavailable, "retry"},
	}
	d := &Deps{}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sites := map[string]*setError{
				"writeSetError":   d.writeSetError(ctx, tc.err, "keywords", 1),
				"createSetError":  createSetError(tc.err),
				"mailboxSetError": mailboxSetError(tc.err, "renaming the mailbox"),
				"sieveSetError":   sieveSetError(tc.err),
			}
			for site, se := range sites {
				if se == nil || se.Type != tc.wantType {
					t.Errorf("%s: %+v, want type %q", site, se, tc.wantType)
					continue
				}
				if !strings.Contains(se.Description, tc.wantText) {
					t.Errorf("%s: description %q does not explain the cause (want %q)", site, se.Description, tc.wantText)
				}
				if strings.Contains(se.Description, "account 3") {
					t.Errorf("%s: description leaks the error chain: %q", site, se.Description)
				}
			}

			me := serverFail("reading the filters", tc.err)
			wantCode := jmap.CodeForbidden
			if tc.wantType == setErrServerUnavailable {
				wantCode = jmap.CodeServerUnavailable
			}
			if me.Code != wantCode {
				t.Errorf("serverFail: type %q, want %q", me.Code, wantCode)
			}
		})
	}
}

// The ManageSieve-specific explanation still wins where it applies: it names
// the exact fix.
func TestSieveRejectionKeepsItsOwnText(t *testing.T) {
	err := fmt.Errorf("x: %w: %w", ErrSieveCredentialRejected, sieve.ErrAuthFailed)
	se := sieveSetError(err)
	if se == nil || se.Description != sieveCredentialRejectedDescription {
		t.Fatalf("sieveSetError = %+v, want the Sieve-specific description", se)
	}
}

// Anything else is untouched: still the unclassified serverFail.
func TestOtherFailuresAreNotCredentialFailures(t *testing.T) {
	if isCredentialFailure(errors.New("dial tcp: connection refused")) {
		t.Fatal("a network error was mapped as a credential failure")
	}
}
