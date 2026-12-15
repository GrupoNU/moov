package jmaphttp

import (
	"github.com/GrupoNU/moov/internal/jmap"
	"github.com/GrupoNU/moov/internal/jmap/mail"
	"github.com/GrupoNU/moov/internal/store"
)

// bytesPerMB converts the accounts API's attachmentMB, which the published
// contract defines in MiB (openapi-accounts-and-delegated.yaml, Limits). The
// server-wide maxSizeAttachmentsPerEmail is 25_000_000 bytes, so the default
// attachmentMB of 25 (26_214_400 bytes) is clipped to the server ceiling: an
// account value can only lower it.
const bytesPerMB = 1 << 20

// callerFor builds the jmap.Caller every method handler reads, from the
// account row the authentication step resolved.
//
// The per-account limits travel the same way the retention lock does (M1,
// contract §2.4): read from the row once per request, so no handler has to
// go back to the store. A NULL column — an account the accounts API never
// wrote limits for, which is every human mailbox — is the zero value, "no
// per-account limit", and leaves the server-wide ceilings exactly as they
// were. The accounts API writes both columns at create time (defaults
// included), so a mailbox it created always carries real values.
func callerFor(a store.Account) jmap.Caller {
	c := jmap.Caller{
		AccountID: a.ID,
		Email:     a.Email,
		ReadOnly:  a.ReadOnly,
	}
	if a.RecipientsPerMessage != nil && *a.RecipientsPerMessage > 0 {
		c.RecipientsPerMessage = *a.RecipientsPerMessage
	}
	if a.AttachmentMB != nil && *a.AttachmentMB > 0 {
		c.AttachmentBytes = int64(*a.AttachmentMB) * bytesPerMB
	}
	return c
}

// uploadLimit is the byte cap of one upload for this account, and the
// §3.6.1 limit name to report when it binds: the server's maxSizeUpload, or
// the account's maxSizeAttachmentsPerEmail when that is lower (an upload is
// an attachment-to-be; one larger than the account may attach can never be
// used, and accepting it would let the per-account limit be bypassed by
// whatever path consumes blobs next).
func (s *Server) uploadLimit(a store.Account) (int64, string) {
	limit, name := s.cfg.Limits.MaxSizeUpload, "maxSizeUpload"
	c := callerFor(a)
	if c.AttachmentBytes > 0 {
		if acct := mail.AttachmentLimitFor(c); acct < limit {
			limit, name = acct, "maxSizeAttachmentsPerEmail"
		}
	}
	return limit, name
}
