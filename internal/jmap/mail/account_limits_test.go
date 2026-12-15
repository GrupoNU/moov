package mail

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/jmap"
)

// The per-account limits of the accounts API (security audit 2026-12-15,
// AUTHZ-1; contract §2.5 and D6): recipientsPerMessage and attachmentMB were
// stored and reported by GET /admin/accounts but never applied. They are
// enforced here, on the JMAP methods, against the values the HTTP layer puts
// on the Caller. A zero value is "no per-account limit" — every human mailbox
// — and must behave exactly as before.

func limitedCaller(rcpts int, attachBytes int64) context.Context {
	return jmap.WithCaller(context.Background(), jmap.Caller{
		AccountID:            testAccountID,
		Email:                "user@example.com",
		RecipientsPerMessage: rcpts,
		AttachmentBytes:      attachBytes,
	})
}

func explicitEnvelope(n int) map[string]any {
	rcpts := make([]map[string]any, n)
	for i := range rcpts {
		rcpts[i] = map[string]any{"email": fmt.Sprintf("rcpt-%d@example.test", i)}
	}
	return map[string]any{
		"mailFrom": map[string]any{"email": "user@example.com"},
		"rcptTo":   rcpts,
	}
}

func TestSubmissionHonoursTheAccountRecipientLimit(t *testing.T) {
	cases := []struct {
		name    string
		ctx     context.Context
		create  map[string]any
		refused bool
		max     int
	}{
		{name: "derived envelope over the account limit (4 > 3)",
			ctx:     limitedCaller(3, 0),
			create:  map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10)},
			refused: true, max: 3},
		{name: "explicit envelope over the account limit",
			ctx: limitedCaller(5, 0),
			create: map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10),
				"envelope": explicitEnvelope(6)},
			refused: true, max: 5},
		{name: "scheduled send is limited when the submission is created",
			ctx: limitedCaller(5, 0),
			create: map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10),
				"envelope": explicitEnvelope(6),
				"sendAt":   time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)},
			refused: true, max: 5},
		{name: "exactly at the account limit",
			ctx: limitedCaller(5, 0),
			create: map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10),
				"envelope": explicitEnvelope(5)}},
		{name: "an account limit above the server ceiling does not raise it",
			ctx: limitedCaller(500, 0),
			create: map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10),
				"envelope": explicitEnvelope(maxRecipients + 1)},
			refused: true, max: maxRecipients},
		{name: "no per-account limit (human mailbox) keeps the server ceiling",
			ctx: limitedCaller(0, 0),
			create: map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10),
				"envelope": explicitEnvelope(maxRecipients)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, subs, deps := submissionDeps(t)
			results, merr := deps.handleSubmissionSet(tc.ctx, submissionCreateArgs(t, tc.create, nil))
			if merr != nil {
				t.Fatalf("method error: %v", merr)
			}
			resp := firstResult(t, results)
			serr, notCreated := resp.NotCreated["s1"]
			if !tc.refused {
				if notCreated {
					t.Fatalf("refused: %+v", serr)
				}
				return
			}
			if !notCreated {
				t.Fatalf("accepted (%d recipients enqueued); the per-account limit is not applied",
					len(subs.specs[1].RcptTo))
			}
			if serr.Type != setErrTooManyRecipients {
				t.Errorf("SetError = %q (%s), want tooManyRecipients", serr.Type, serr.Description)
			}
			// RFC 8621 §7.5: "A maxRecipients UnsignedInt property MUST also
			// be present on the SetError".
			if serr.MaxRecipients != tc.max {
				t.Errorf("maxRecipients = %d, want %d", serr.MaxRecipients, tc.max)
			}
			if len(subs.specs) != 0 {
				t.Error("a refused create still enqueued")
			}
		})
	}
}

func TestSubmissionHonoursTheAccountAttachmentLimit(t *testing.T) {
	withAttachment := func(size int) func(f *fakeReaders) {
		return func(f *fakeReaders) {
			e := &f.emails[testAccountID][0]
			e.Structure = []StructurePart{
				{Index: 0, Parent: -1, MediaType: "multipart/mixed", IsMultipart: true},
				{Index: 1, Parent: 0, Depth: 1, MediaType: "text/plain", Size: 10},
				{Index: 2, Parent: 0, Depth: 1, MediaType: "application/pdf", Disposition: "attachment",
					Filename: "big.pdf", Size: size, IsAttachment: true},
			}
			e.HasAttachment = true
		}
	}
	cases := []struct {
		name    string
		ctx     context.Context
		size    int
		refused bool
	}{
		{name: "over the account limit", ctx: limitedCaller(0, 1_000_000), size: 1_000_001, refused: true},
		{name: "at the account limit", ctx: limitedCaller(0, 1_000_000), size: 1_000_000},
		{name: "no per-account limit (human mailbox)", ctx: limitedCaller(0, 0), size: 40_000_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, subs, deps := submissionDeps(t)
			withAttachment(tc.size)(f)
			results, merr := deps.handleSubmissionSet(tc.ctx, submissionCreateArgs(t,
				map[string]any{"identityId": identityID, "emailId": EncodeEmailID(10)}, nil))
			if merr != nil {
				t.Fatalf("method error: %v", merr)
			}
			resp := firstResult(t, results)
			serr, notCreated := resp.NotCreated["s1"]
			if !tc.refused {
				if notCreated {
					t.Fatalf("refused: %+v", serr)
				}
				return
			}
			if !notCreated {
				t.Fatal("accepted; the per-account attachment limit is not applied")
			}
			// RFC 8621 §7.5: tooLarge, with a maxSize property.
			if serr.Type != setErrTooLarge {
				t.Errorf("SetError = %q (%s), want tooLarge", serr.Type, serr.Description)
			}
			if serr.MaxSize != 1_000_000 {
				t.Errorf("maxSize = %d, want 1000000", serr.MaxSize)
			}
			if len(subs.specs) != 0 {
				t.Error("a refused create still enqueued")
			}
		})
	}
}

func TestEmailCreateHonoursTheAccountAttachmentLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		blob    int
		refused bool
	}{
		{name: "over the account limit", ctx: limitedCaller(0, 1_000), blob: 1_001, refused: true},
		{name: "at the account limit", ctx: limitedCaller(0, 1_000), blob: 1_000},
		{name: "no per-account limit (human mailbox)", ctx: limitedCaller(0, 0), blob: 1_001},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeReaders()
			f.mailboxes[testAccountID] = []MailboxRow{sampleMailbox(31, "Drafts", "drafts", 0, 0)}
			blobID := "aa" + repeatHex(62)
			f.emails[testAccountID] = []EmailRow{sampleEmail(1, "holder")}
			f.blobs[blobID] = make([]byte, tc.blob)
			deps := f.deps()

			body := draftCreateBody(EncodeMailboxID(31))
			body["attachments"] = []map[string]any{
				{"blobId": blobID, "type": "application/pdf", "name": "informe.pdf"},
			}
			res, merr := deps.handleEmailSet(tc.ctx, jsonArgs(t, map[string]any{
				"accountId": testAccountJMAPID(),
				"create":    map[string]any{"d1": body},
			}))
			if merr != nil {
				t.Fatal(merr)
			}
			resp, ok := res.(*setResponse)
			if !ok {
				t.Fatalf("result type = %T", res)
			}
			serr, notCreated := resp.NotCreated["d1"]
			if !tc.refused {
				if notCreated {
					t.Fatalf("refused: %+v", serr)
				}
				return
			}
			if !notCreated {
				t.Fatal("created; the per-account attachment limit is not applied")
			}
			if serr.Type != setErrTooLarge {
				t.Errorf("SetError = %q (%s), want tooLarge", serr.Type, serr.Description)
			}
			if len(f.createCalls) != 0 {
				t.Error("a refused create still reached the mailbox")
			}
		})
	}
}
