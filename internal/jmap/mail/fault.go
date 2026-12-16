package mail

import (
	"context"
	"errors"
	"log/slog"

	"github.com/GrupoNU/moov/internal/jmap"
)

// Unclassified failures are logged with their cause. This file is the one
// place that holds that invariant, and fault_test.go is what keeps a refactor
// from dropping it.
//
// # The defect this exists to prevent
//
// serverFail() and writeSetError() both keep the underlying error OFF THE
// WIRE, which is correct: an internal error can name database objects,
// constraint text and mailbox paths a client has no business seeing. What was
// wrong was the other half. serverFail's own comment claimed the error "goes
// to the log through the dispatcher's own error path", and it does not: the
// dispatcher logs panics and marshaling bugs, and treats a returned
// MethodError as data (dispatch.go). A SetError never reaches the dispatcher
// at all — it rides inside a 200 response's notUpdated map.
//
// The result was a server that answered
//
//	"notUpdated": {"elxo": {"type": "serverFail",
//	               "description": "applying keywords failed"}}
//
// while writing NOTHING anywhere. An operator with root on the box was exactly
// as blind as the client: the wrapped cause the call chain had carefully built
// ("adding flags: ...", "connecting for a write: ...") was discarded at the
// last step. Grepping six hours of production logs for a reproducible failure
// yielded nothing at all.
//
// # The rule
//
// A failure that this server could not CLASSIFY — one that falls through to
// serverFail rather than mapping onto a SetError the client can act on — must
// leave an ERROR line carrying the real wrapped error, the account, the record
// and the JMAP method. A failure it CAN classify (notFound, a write conflict,
// a keyword-ceiling refusal) is not a fault: it is an answer, and logging one
// per click would bury the faults that matter.
//
// # What must never be logged
//
// Message content and credentials. The values here are an error string built
// by this codebase's own %w chains, integer ids, and a fixed operation label —
// never a body, a subject, a header or a password. The callers below pass ids,
// which is why logFault takes int64s rather than a free-form field bag.

// faultLogger is the logger faults go to. slog.Default() is the fallback
// rather than a discard handler on purpose: a Deps built without one (every
// test literal, and any future wiring that forgets) must still be AUDIBLE.
// Silence is the bug this file exists to fix, so it is never the default.
func (d *Deps) faultLogger() *slog.Logger {
	if d != nil && d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

// logFault writes the one ERROR line an unclassified failure owes the
// operator. what is the operation label already on the wire; err is the real
// cause, which is not.
//
// ctx supplies the account and the method: the caller rides the context from
// the HTTP layer (jmap.CallerFromContext) and the method name is put there by
// the dispatcher, so neither has to be threaded through a hundred call sites
// to appear in the log.
func (d *Deps) logFault(ctx context.Context, what string, err error, attrs ...any) {
	if err == nil {
		return
	}
	fields := make([]any, 0, 8+len(attrs))
	fields = append(fields, "operation", what, "error", err.Error())
	if method, ok := jmap.MethodFromContext(ctx); ok {
		fields = append(fields, "method", method)
	}
	if caller, ok := jmap.CallerFromContext(ctx); ok {
		fields = append(fields, "accountId", caller.AccountID)
	}
	fields = append(fields, attrs...)
	d.faultLogger().Error("jmap: unclassified failure", fields...)
}

// isClientGone reports the two errors that are not server faults: the client
// hung up, or the request deadline passed. Both are answered with
// serverUnavailable rather than serverFail, and neither is logged at ERROR —
// a canceled request is normal traffic, and an operator who cannot
// distinguish it from a real failure has a noisier log, not a better one.
func isClientGone(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// serverFail wraps an unexpected reader error as the RFC 8620 §3.6.2
// serverFail method error.
//
// The underlying error is deliberately NOT put on the wire: it can name
// database objects and constraint text, which is information a client has no
// business seeing. It is carried on the MethodError's unexported cause
// instead, where the dispatcher logs it at ERROR (dispatch.go) — so the
// operator gets the real text and the client gets only which operation
// failed. That second half used to be a comment describing behavior that did
// not exist — see this file's own header for the defect that exposed it.
func serverFail(what string, err error) *jmap.MethodError {
	if isClientGone(err) {
		// The client hung up or the request timed out; the server did not
		// fail. §3.6.2's serverUnavailable ("Some internal server resource was
		// temporarily unavailable") is the honest code, and it tells the
		// client the call is worth retrying. It is not logged: a canceled
		// request is normal traffic, not a fault.
		return jmap.NewMethodError(jmap.CodeServerUnavailable).
			WithDescription("%s: request canceled or timed out", what)
	}
	if errors.Is(err, ErrSieveCredentialRejected) {
		// Classified, not a fault: ManageSieve refused the stored credential
		// (an app password without sieve_access). §3.6.2 forbidden — "would
		// violate an ACL or other permissions policy" — is literally what
		// Mailcow's per-protocol grant is. The adapter already logged the
		// operator's WARN.
		return jmap.NewMethodError(jmap.CodeForbidden).
			WithDescription("%s", sieveCredentialRejectedDescription)
	}
	if me, ok := credentialMethodError(err); ok {
		// Classified the same way, for every protocol: a refused or revoked
		// stored credential (credential_fault.go). The diagnosis logs the
		// operator's line.
		return me
	}
	return jmap.NewMethodError(jmap.CodeServerFail).
		WithDescription("%s failed", what).
		WithCause(err)
}
