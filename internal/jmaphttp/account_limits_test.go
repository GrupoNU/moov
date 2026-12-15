package jmaphttp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/GrupoNU/moov/internal/jmap"
)

// The per-account limits of the accounts API (security audit 2026-12-15,
// AUTHZ-1; contract §2.5 and D6) reach the places that enforce them: the
// Caller every JMAP method reads, the upload endpoint, and the session's
// maxSizeAttachmentsPerEmail (declared == applied, per account). An account
// the API never wrote limits for (NULL columns: every human mailbox) keeps the
// server-wide ceilings exactly.

func intPtr(v int) *int { return &v }

func TestA6_LimitsTravelOnTheCaller(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rcpts      *int
		attachMB   *int
		wantRcpts  int
		wantAttach int64
	}{
		{name: "limited by the accounts API", rcpts: intPtr(5), attachMB: intPtr(2), wantRcpts: 5, wantAttach: 2 << 20},
		{name: "human mailbox (no facts)", wantRcpts: 0, wantAttach: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, dir, _ := newTestServer(t, nil)
			a := testAccount()
			a.RecipientsPerMessage = tc.rcpts
			a.AttachmentMB = tc.attachMB
			dir.put(a)

			var seen jmap.Caller
			s.Registry().Register("Test/peek", jmap.CapCore,
				func(ctx context.Context, _ json.RawMessage) (any, *jmap.MethodError) {
					seen, _ = jmap.CallerFromContext(ctx)
					return map[string]any{}, nil
				})
			w := doReq(s, http.MethodPost, PathAPI, apiBody(`["Test/peek",{},"c0"]`), true, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("api = %d %s", w.Code, w.Body)
			}
			if seen.RecipientsPerMessage != tc.wantRcpts || seen.AttachmentBytes != tc.wantAttach {
				t.Errorf("caller limits = (%d, %d), want (%d, %d); EmailSubmission/set and Email/set "+
					"would never apply the account's limits", seen.RecipientsPerMessage, seen.AttachmentBytes,
					tc.wantRcpts, tc.wantAttach)
			}
		})
	}
}

func TestA6_UploadHonoursTheAccountAttachmentLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attachMB *int
		size     int
		want     int
	}{
		{name: "over the account limit", attachMB: intPtr(1), size: 1<<20 + 1, want: http.StatusRequestEntityTooLarge},
		{name: "at the account limit", attachMB: intPtr(1), size: 1 << 20, want: http.StatusCreated},
		{name: "human mailbox keeps maxSizeUpload", size: 1<<20 + 1, want: http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &fakeUploader{}
			s, _, dir, _ := newTestServer(t, func(c *Config) { c.Uploader = up })
			a := testAccount()
			a.AttachmentMB = tc.attachMB
			dir.put(a)

			w := doReq(s, http.MethodPost, uploadPath(), strings.Repeat("x", tc.size), true,
				map[string]string{"Content-Type": "application/pdf"})
			if tc.want == http.StatusRequestEntityTooLarge {
				assertLimitProblem(t, w, http.StatusRequestEntityTooLarge, "maxSizeAttachmentsPerEmail")
				if len(up.blobs) != 0 {
					t.Error("a refused upload still stored bytes")
				}
				return
			}
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.want, w.Body)
			}
		})
	}
}

func TestA6_SessionAdvertisesTheAccountAttachmentLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attachMB *int
		want     float64
	}{
		{name: "limited by the accounts API", attachMB: intPtr(2), want: 2 << 20},
		{name: "the default 25 MiB is clipped to the server's 25 MB", attachMB: intPtr(25), want: 25_000_000},
		{name: "account limit above the server ceiling", attachMB: intPtr(100), want: 25_000_000},
		{name: "human mailbox", want: 25_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, dir, _ := newTestServer(t, nil)
			a := testAccount()
			a.AttachmentMB = tc.attachMB
			dir.put(a)

			obj := fetchSession(t, s)
			accounts := asObject(t, obj["accounts"], "accounts")
			acct := asObject(t, accounts["a7"], "accounts.a7")
			caps := asObject(t, acct["accountCapabilities"], "accountCapabilities")
			mailCap := asObject(t, caps[jmap.CapMail], "mail")
			if got := mailCap["maxSizeAttachmentsPerEmail"]; got != tc.want {
				t.Errorf("maxSizeAttachmentsPerEmail = %v, want %v", got, tc.want)
			}
		})
	}
}
