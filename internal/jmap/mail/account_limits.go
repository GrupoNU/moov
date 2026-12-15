package mail

import (
	"context"
	"fmt"
	"strings"

	"github.com/GrupoNU/moov/internal/jmap"
)

// The per-account attachment limit of the accounts API (contract §2.5, D6;
// security audit 2026-12-15, AUTHZ-1). Mailcow has no per-mailbox knob for
// it, so Moov enforces it at the three points a message's attachments can
// grow: the upload endpoint (internal/jmaphttp), Email/set create (the
// assembly budget below), and EmailSubmission/set (checkSubmissionAttachments,
// which also covers a message that did not come through Email/set, such as a
// draft another client APPENDed). The server-wide ceiling is
// maxAttachmentsBytes; an account's own value can only lower it.

// AttachmentLimitFor is the maxSizeAttachmentsPerEmail that applies to one
// caller — what the session advertises for the account and what every
// enforcement point applies (declared == applied).
func AttachmentLimitFor(c jmap.Caller) int64 { return c.AttachmentLimit(maxAttachmentsBytes) }

// attachmentBudget is the assembly budget of an Email/set create: the
// caller's limit when the context carries one, else the server's.
func attachmentBudget(ctx context.Context) int64 {
	if c, ok := jmap.CallerFromContext(ctx); ok {
		return AttachmentLimitFor(c)
	}
	return maxAttachmentsBytes
}

// checkSubmissionAttachments refuses a submission whose attachments exceed
// the account's own limit. It applies only when the account HAS one: a human
// mailbox is not checked here, exactly as before, so a message another
// client composed keeps sending under the server's own rules.
//
// The total counts every leaf part that is not body text — attachments and
// inline parts alike, as Email/set's assembly budget does — using the
// parser's decoded sizes.
func checkSubmissionAttachments(c jmap.Caller, email EmailRow) *setError {
	if c.AttachmentBytes <= 0 {
		return nil
	}
	limit := AttachmentLimitFor(c)
	var total int64
	for _, p := range email.Structure {
		if p.IsMultipart {
			continue
		}
		if !p.IsAttachment && strings.HasPrefix(p.MediaType, "text/") {
			continue
		}
		total += int64(p.Size)
	}
	if total <= limit {
		return nil
	}
	// RFC 8621 §7.5: "tooLarge: The email size is larger than the server
	// supports sending. A maxSize UnsignedInt property MUST also be present
	// on the SetError specifying the maximum size of an email that may be
	// sent, in octets." The account's limit is on attachments, so maxSize
	// carries that limit and the description says so.
	return &setError{Type: setErrTooLarge, MaxSize: limit,
		Description: fmt.Sprintf("the message's attachments total %d bytes; this account may send at most %d", total, limit)}
}
