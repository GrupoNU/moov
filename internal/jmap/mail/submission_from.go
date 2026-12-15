package mail

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"net/textproto"
	"strings"
)

// maxSubmissionHeaderBytes bounds how much of a message's raw bytes the From
// gate reads looking for the end of the header block. Real header blocks are a
// few KiB; one that does not end within this bound cannot be verified and is
// refused.
const maxSubmissionHeaderBytes = 256 << 10

// lenientAddresses decodes RFC 2047 display names without failing on an unknown
// charset: the gate only compares addr-specs, so a display name it cannot
// transcode is irrelevant, and refusing over it would turn a cosmetic detail
// into a failed send.
var lenientAddresses = &mail.AddressParser{WordDecoder: &mime.WordDecoder{
	CharsetReader: func(_ string, in io.Reader) (io.Reader, error) { return in, nil },
}}

// checkSubmissionFrom is RFC 8621 §7.5's forbiddenFrom, FAIL-CLOSED (security
// audit 2026-12-15, AUTHZ-4).
//
// §9.6: "servers SHOULD reject submissions where the From header field of the
// message does not correspond to the associated Identity." The check used to
// loop over the PARSED From list, so a message whose From the parser could not
// extract — or one quarantined with no addresses at all — passed on an empty
// loop, and the outbox then transmitted its raw bytes carrying whatever From
// header they held. For delegated and event mailboxes, whose users have no
// SMTP password of their own, this check is the only sender control there is.
//
// So the message must POSITIVELY name the identity, judged twice:
//
//   - over the parsed columns: the parse succeeded, there is at least one From
//     address, and every From and Sender address is the identity's;
//   - over the RAW header block the outbox will transmit (internal/submit
//     sends the stored bytes, changing only Bcc/Message-ID/Date): exactly one
//     From field, at most one Sender field, both parseable, every address the
//     identity's. A duplicated or obsolete-syntax ("From :") field is where a
//     receiving MUA and this server's parser can disagree about who sent the
//     message, so it is refused rather than interpreted.
func (d *Deps) checkSubmissionFrom(ctx context.Context, accountID int64, email EmailRow, identity string) *setError {
	forbidden := func(why string) *setError {
		return &setError{Type: setErrForbiddenFrom,
			Description: fmt.Sprintf("%s; the From must be the identity's address (%s)", why, identity)}
	}
	matches := func(addr string) bool { return strings.EqualFold(strings.TrimSpace(addr), identity) }

	if email.ParseFailed {
		return forbidden("the message could not be parsed, so its sender cannot be verified")
	}
	froms := email.Addresses["from"]
	if len(froms) == 0 {
		return forbidden("the message has no readable From")
	}
	for _, field := range []string{"from", "sender"} {
		for _, a := range email.Addresses[field] {
			if !matches(a.Email) {
				return forbidden(fmt.Sprintf("the message's %s (%s) is not the identity", field, a.Email))
			}
		}
	}

	header, serr := d.submissionHeader(ctx, accountID, email.BlobID)
	if serr != nil {
		return serr
	}
	if header == nil {
		return forbidden("the message's header block could not be read")
	}
	rawFrom := fieldValues(header, "From")
	if len(rawFrom) != 1 {
		return forbidden(fmt.Sprintf("the message carries %d From header fields, not exactly one", len(rawFrom)))
	}
	list, err := lenientAddresses.ParseList(rawFrom[0])
	if err != nil || len(list) == 0 {
		return forbidden("the message's From header field cannot be read")
	}
	for _, a := range list {
		if !matches(a.Address) {
			return forbidden(fmt.Sprintf("the message's From (%s) is not the identity", a.Address))
		}
	}
	switch rawSender := fieldValues(header, "Sender"); len(rawSender) {
	case 0:
	case 1:
		a, err := lenientAddresses.Parse(rawSender[0])
		if err != nil {
			return forbidden("the message's Sender header field cannot be read")
		}
		if !matches(a.Address) {
			return forbidden(fmt.Sprintf("the message's Sender (%s) is not the identity", a.Address))
		}
	default:
		return forbidden("the message carries more than one Sender header field")
	}
	return nil
}

// submissionHeader reads and parses the top-level header block of a stored
// message. A nil header with a nil error means the block is malformed or too
// large to verify (the caller refuses); a *setError means the read failed.
func (d *Deps) submissionHeader(ctx context.Context, accountID int64, blobID string) (textproto.MIMEHeader, *setError) {
	rc, _, err := d.Blobs.OpenBlob(ctx, accountID, blobID)
	if err != nil {
		return nil, &setError{Type: setErrServerFail, Description: "reading the message failed"}
	}
	defer func() { _ = rc.Close() }()
	buf, err := io.ReadAll(io.LimitReader(rc, maxSubmissionHeaderBytes+1))
	if err != nil {
		return nil, &setError{Type: setErrServerFail, Description: "reading the message failed"}
	}
	// The header block ends at the first blank line, CRLF or bare LF,
	// whichever comes first (internal/submit normalizes a foreign draft's
	// bare LF before sending). A message with no body is all header
	// (RFC 5322 §2.1).
	end := -1
	if i := bytes.Index(buf, []byte("\r\n\r\n")); i >= 0 {
		end = i + 2
	}
	if i := bytes.Index(buf, []byte("\n\n")); i >= 0 && (end < 0 || i+1 < end) {
		end = i + 1
	}
	block := buf
	switch {
	case end >= 0:
		block = buf[:end]
	case len(buf) > maxSubmissionHeaderBytes:
		return nil, nil
	}
	// textproto unfolds continuation lines; a block it cannot parse is
	// refused. The obsolete "From :" spelling a MUA may still honor is
	// caught by fieldValues.
	block = append(append([]byte{}, block...), "\r\n"...)
	h, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(block))).ReadMIMEHeader()
	if err != nil {
		return nil, nil
	}
	return h, nil
}

// fieldValues collects every value of a header field, matching names
// case-insensitively and ignoring whitespace before the colon: textproto
// keeps an obsolete "From :" (RFC 5322 §4.5.8) under a non-canonical key, and
// a receiving MUA may honor it, so it counts as a From like any other.
func fieldValues(h textproto.MIMEHeader, name string) []string {
	var out []string
	for k, vs := range h {
		if strings.EqualFold(strings.TrimRight(k, " \t"), name) {
			out = append(out, vs...)
		}
	}
	return out
}
