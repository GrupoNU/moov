package jmap

import "context"

// Caller identifies the authenticated account a request is executing for.
//
// The HTTP layer authenticates (internal/jmaphttp, arbitration J-A1) and puts
// a Caller in the request context before any method handler runs; handlers —
// the mail methods of J2/J3 — read it back with CallerFromContext and MUST
// scope every store read to Caller.AccountID. This type lives here rather
// than in the HTTP package so that handler packages depend only on the
// protocol contract, never on the transport.
type Caller struct {
	// AccountID is the store account id (accounts.id).
	AccountID int64

	// Email is the authenticated address, as stored on the account row.
	Email string

	// ReadOnly is the retention lock of the accounts API (epic M1, contract
	// §2.4): the account's app password was re-issued WITHOUT SMTP, so the
	// credential itself can no longer submit. This flag is the explaining
	// half — it lets EmailSubmission/set answer a clear "forbidden" instead
	// of letting the send fail somewhere down in the SMTP dialog with an
	// error no user can act on.
	//
	// The two locks are deliberately independent. F0 measured that Mailcow's
	// smtp_access:0 does NOT block submission, so the credential lock is the
	// one that actually enforces; this one exists so the product can EXPLAIN,
	// and so a non-Moov IMAP client is still stopped by the credential even
	// though it never sees this flag.
	ReadOnly bool

	// RecipientsPerMessage and AttachmentBytes are the per-account sending
	// limits of the accounts API (contract §2.5 and D6: Mailcow has no
	// per-mailbox knob for either, so Moov enforces them). Zero means "no
	// per-account limit": a mailbox the accounts API never wrote limits for —
	// every human mailbox — keeps exactly the server-wide ceilings it had
	// before, and is never more restricted than they are.
	RecipientsPerMessage int
	AttachmentBytes      int64
}

// RecipientLimit is the recipient ceiling that applies to this caller: the
// server-wide one, lowered by the account's own limit when it has one. A
// per-account value can only tighten the server's ceiling, never raise it.
func (c Caller) RecipientLimit(serverMax int) int {
	if c.RecipientsPerMessage > 0 && c.RecipientsPerMessage < serverMax {
		return c.RecipientsPerMessage
	}
	return serverMax
}

// AttachmentLimit is the attachment-bytes ceiling that applies to this
// caller, by the same rule as RecipientLimit.
func (c Caller) AttachmentLimit(serverMax int64) int64 {
	if c.AttachmentBytes > 0 && c.AttachmentBytes < serverMax {
		return c.AttachmentBytes
	}
	return serverMax
}

// JMAPAccountID is the caller's account id in JMAP wire form.
func (c Caller) JMAPAccountID() string {
	return EncodeAccountID(c.AccountID)
}

// callerKey is the private context key type for Caller.
type callerKey struct{}

// WithCaller returns a context carrying the authenticated caller.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerFromContext extracts the authenticated caller. ok is false when the
// context carries none — which for a method handler means a wiring bug in the
// transport, and the only safe answer is a forbidden error, never a guess.
func CallerFromContext(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// methodKey is the private context key for the JMAP method name.
type methodKey struct{}

// WithMethod returns a context carrying the name of the method being
// dispatched.
//
// It exists so a handler that fails can SAY WHICH METHOD failed without every
// handler threading its own name through the helpers that build errors. The
// dispatcher is the only writer (dispatch.go), which is what keeps the value
// honest: a handler cannot mislabel itself.
func WithMethod(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, methodKey{}, name)
}

// MethodFromContext returns the method name the dispatcher recorded, if any.
func MethodFromContext(ctx context.Context) (string, bool) {
	name, ok := ctx.Value(methodKey{}).(string)
	return name, ok
}
