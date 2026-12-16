package mail

import (
	"errors"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/jmap"
	"github.com/GrupoNU/moov/internal/store"
)

// The wire answers for "the mail server will not take this account's stored
// credential" (L2 credential lifecycle §4.3). Before this file, a write whose
// IMAP login was refused — or that a revoked account could no longer make —
// fell through to serverFail("applying keywords failed"): true, and useless
// to everyone. The condition is known, it has an owner, and the client can
// say so; the same rule ErrSieveCredentialRejected already follows.
//
// None of these texts carries anything from the error chain: no address, no
// id, no server text.

// The descriptions, per diagnosed state. They name who can fix it, because
// the person reading them cannot.
const (
	credRevokedDescription = "the mail server administrator revoked the credential this account uses; " +
		"mail already synced stays readable, but changes and sending are not possible until an " +
		"administrator restores access"
	credNeedsScopeDescription = "the credential this account uses lacks a permission this operation needs; " +
		"an administrator must renew it (moovctl account rotate-credential)"
	credMailboxInactiveDescription = "this mailbox is disabled on the mail server; an administrator must " +
		"enable it"
	credRejectedDescription = "the mail server refused this account's stored credential; the administrator " +
		"has been notified and the cause is being checked"
	credUnavailableDescription = "the mail server could not verify this account's credential right now; " +
		"retry in a few minutes"
)

// credentialDescription returns the wire text for a credential failure and
// whether err is one. unavailable is true for a server that could not
// decide (serverUnavailable, worth retrying) rather than a refusal
// (forbidden, an administrator's matter).
func credentialDescription(err error) (desc string, unavailable, ok bool) {
	var se *credcheck.StateError
	if errors.As(err, &se) {
		switch se.State {
		case store.CredentialRevoked:
			return credRevokedDescription, false, true
		case credcheck.StateNeedsScope:
			return credNeedsScopeDescription, false, true
		case credcheck.StateMailboxInactive:
			return credMailboxInactiveDescription, false, true
		default:
			return credRejectedDescription, false, true
		}
	}
	switch credcheck.Classify(err) {
	case credcheck.ClassRejected:
		return credRejectedDescription, false, true
	case credcheck.ClassUnavailable:
		return credUnavailableDescription, true, true
	default:
		return "", false, false
	}
}

// credentialSetError maps a credential failure onto a SetError, or reports
// false when err is something else.
func credentialSetError(err error) (setError, bool) {
	desc, unavailable, ok := credentialDescription(err)
	if !ok {
		return setError{}, false
	}
	if unavailable {
		return setError{Type: setErrServerUnavailable, Description: desc}, true
	}
	return setError{Type: setErrForbidden, Description: desc}, true
}

// isCredentialFailure reports whether err is a credential failure, for the
// switch statements that map writer errors.
func isCredentialFailure(err error) bool {
	_, ok := credentialSetError(err)
	return ok
}

// credentialMethodError is credentialSetError for a method-level error
// (RFC 8620 §3.6.2: forbidden, serverUnavailable).
func credentialMethodError(err error) (*jmap.MethodError, bool) {
	desc, unavailable, ok := credentialDescription(err)
	if !ok {
		return nil, false
	}
	code := jmap.CodeForbidden
	if unavailable {
		code = jmap.CodeServerUnavailable
	}
	return jmap.NewMethodError(code).WithDescription("%s", desc), true
}
