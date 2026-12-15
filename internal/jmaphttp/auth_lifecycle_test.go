package jmaphttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// AUTHZ-5: the Basic path (and the token path that resolves by id) consulted
// the store on every request but only refused `disabled`. A suspended or
// deleting account kept being served from the credential cache — and from
// Moov's own store, without ever touching Dovecot — until the cache TTL ran
// out, whenever the suspend's cache eviction did not happen.
func TestBasicRefusesSuspendedAndDeletingAccountsEvenFromCache(t *testing.T) {
	t.Parallel()
	cases := map[string]func() (want string){
		"suspended": func() string { return "suspended" },
		"deleting":  func() string { return "" },
	}
	for name, codeOf := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, v, d, _ := setupAuth(t, nil)
			w, r := authRequest("user@example.com", testPassword, "")
			if _, ok := a.Authenticate(w, r); !ok {
				t.Fatalf("first auth: %d", w.Code)
			}
			calls := v.callCount()

			acct := testAccount()
			if name == "suspended" {
				acct.Suspended = true
			} else {
				now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
				acct.DeletingSince = &now
			}
			d.put(acct)

			w, r = authRequest("user@example.com", testPassword, "")
			if _, ok := a.Authenticate(w, r); ok {
				t.Fatalf("%s account served from the credential cache", name)
			}
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", w.Code)
			}
			if v.callCount() != calls {
				t.Fatal("a cached credential re-validated upstream; the refusal must come from the store check")
			}
			var p map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &p)
			if want := codeOf(); want != "" && p["code"] != want {
				t.Fatalf("body %s, want code %q", w.Body.String(), want)
			}

			// The same refusal on the by-id path (minted tokens, delegated
			// sessions).
			rec := httptest.NewRecorder()
			if _, ok := a.requireProvisionedByID(context.Background(), rec, acct.ID); ok {
				t.Fatalf("%s account admitted by id", name)
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("by id: status = %d, want 403", rec.Code)
			}
		})
	}
}
