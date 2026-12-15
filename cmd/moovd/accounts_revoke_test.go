package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/jmaphttp"
	"github.com/GrupoNU/moov/internal/store"
)

// AUTHZ-5, the behavioural half of the seam TestSuspendRevokesDelegatedSessions
// pins by source: when revoking the delegated sessions fails (a database
// hiccup), suspend must STILL evict the account's cached Basic credentials.
// Before the fix the error returned early and the eviction below it never
// ran, so a suspended user kept reading mail from Moov's store until the
// credential cache's TTL — the opposite of what the function's own comment
// promised.

const revokeTestEmail = "user@example.com"
const revokeTestPassword = "app-password-123" // secret-guard:allow — test fixture, not a credential

type countingValidator struct{ calls atomic.Int64 }

func (v *countingValidator) Validate(_ context.Context, user, pass string) (bool, error) {
	v.calls.Add(1)
	return user == revokeTestEmail && pass == revokeTestPassword, nil
}

type oneAccountDirectory struct{ acct store.Account }

func (d oneAccountDirectory) GetAccountByEmail(_ context.Context, email string) (store.Account, error) {
	if email == d.acct.Email {
		return d.acct, nil
	}
	return store.Account{}, store.ErrNotFound
}

func (d oneAccountDirectory) GetAccount(_ context.Context, id int64) (store.Account, error) {
	if id == d.acct.ID {
		return d.acct, nil
	}
	return store.Account{}, store.ErrNotFound
}

// failingSessions is a delegated session store whose bulk revoke fails.
type failingSessions struct{}

func (*failingSessions) CreateDelegatedSession(context.Context, store.DelegatedSession) (store.DelegatedSession, error) {
	return store.DelegatedSession{}, errors.New("unused")
}
func (*failingSessions) GetDelegatedSession(context.Context, []byte) (store.DelegatedSession, error) {
	return store.DelegatedSession{}, store.ErrNotFound
}
func (*failingSessions) TouchDelegatedSession(context.Context, int64, time.Time) error { return nil }
func (*failingSessions) SetDelegatedSessionExpiry(context.Context, int64, time.Time) error {
	return nil
}
func (*failingSessions) RevokeDelegatedSession(context.Context, int64, time.Time) error { return nil }
func (*failingSessions) RevokeDelegatedSessionsByIssuer(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}
func (*failingSessions) RevokeDelegatedSessionsForAccount(context.Context, int64, time.Time) (int64, error) {
	return 0, errors.New("pg: connection reset")
}
func (*failingSessions) ConsumeDelegatedJTI(context.Context, string, string, time.Time, time.Time) (bool, error) {
	return true, nil
}

func TestSuspendEvictsBasicCredentialsEvenWhenDelegatedRevokeFails(t *testing.T) {
	t.Parallel()
	acct := store.Account{ID: 7, Email: revokeTestEmail, State: store.AccountActive}
	dir := oneAccountDirectory{acct: acct}
	v := &countingValidator{}
	auth, err := jmaphttp.NewAuthenticator(jmaphttp.AuthConfig{Validator: v, Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := jmaphttp.New(jmaphttp.Config{Delegated: &jmaphttp.DelegatedConfig{
		Issuers: []jmaphttp.DelegatedIssuer{{
			Host: "mail.example.test", Issuer: "https://id.example.test",
			JWKSURL: "https://id.example.test/jwks", Domains: []string{"example.com"},
		}},
		Sessions: &failingSessions{},
	}}, auth)
	if err != nil {
		t.Fatal(err)
	}

	login := func() int {
		r := httptest.NewRequest(http.MethodGet, jmaphttp.PathWellKnown, nil)
		r.SetBasicAuth(revokeTestEmail, revokeTestPassword)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if code := login(); code != http.StatusOK {
		t.Fatalf("first login: %d", code)
	}
	if code := login(); code != http.StatusOK || v.calls.Load() != 1 {
		t.Fatalf("second login: %d after %d upstream validations, want a cache hit", code, v.calls.Load())
	}

	p := &atomic.Pointer[jmaphttp.Server]{}
	p.Store(srv)
	r := serverRevoker{server: p, auth: auth, store: dir}
	if err := r.RevokeAccount(context.Background(), acct.ID); err == nil {
		t.Fatal("the delegated revoke failure was swallowed; the caller must see it to log and retry")
	}

	// The credential cache was evicted regardless: the next login has to go
	// back upstream.
	login()
	if got := v.calls.Load(); got != 2 {
		t.Fatalf("upstream validations after suspend = %d, want 2: the cached Basic credential survived "+
			"a failed delegated revoke", got)
	}
}
