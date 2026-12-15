package jmaphttp

import (
	"net/http"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/store"
)

// AUTH-1 / AUTHZ-3: an issuer is trusted for the mail domains it declares,
// not for every mailbox the daemon serves. The fixture's issuers are bound to
// example.com; a provisioned account of another organization must be exactly
// as unreachable through them as an account that does not exist.

func otherTenantAccount() store.Account {
	return store.Account{
		ID:        42,
		Email:     "victim@other.org",
		State:     store.AccountActive,
		UpdatedAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestDelegatedExchangeRefusesASubjectOutsideTheIssuersDomains(t *testing.T) {
	t.Parallel()
	fx := newDelegatedFixture(t, nil)
	fx.d.put(otherTenantAccount())
	now := fx.clock.Now()

	ghost := fx.exchange(signToken(t, fx.keys, now, tokenSpec{claims: map[string]any{"sub": "ghost@example.com"}}))
	if ghost.Code != http.StatusForbidden {
		t.Fatalf("ghost: %d %s", ghost.Code, ghost.Body.String())
	}

	for _, iss := range []string{issuerA, issuerB} {
		w := fx.exchange(signToken(t, fx.keys, now, tokenSpec{claims: map[string]any{
			"sub": "victim@other.org", "iss": iss,
		}}))
		if w.Code != ghost.Code || w.Body.String() != ghost.Body.String() ||
			w.Header().Get("Content-Type") != ghost.Header().Get("Content-Type") {
			t.Fatalf("%s: out-of-domain subject answered %d %s; want byte-identical to an unprovisioned one (%d %s)",
				iss, w.Code, w.Body.String(), ghost.Code, ghost.Body.String())
		}
	}
	if n := len(fx.store.sessions); n != 0 {
		t.Fatalf("%d sessions were issued for out-of-scope subjects", n)
	}
	if got := fx.obs.count(DelegatedExchangeAccount); got != 3 {
		t.Errorf("account refusals observed = %d, want 3 (one ghost, two out of domain)", got)
	}

	// The in-domain account still signs in: the binding narrows, it does not
	// break the feature.
	if w := fx.exchange(signToken(t, fx.keys, now, tokenSpec{})); w.Code != http.StatusOK {
		t.Fatalf("in-domain subject: %d %s", w.Code, w.Body.String())
	}
}

// A revoke token for an out-of-scope subject gets the same honest zero an
// unknown subject gets.
func TestDelegatedRevokeIgnoresASubjectOutsideTheIssuersDomains(t *testing.T) {
	t.Parallel()
	fx := newDelegatedFixture(t, nil)
	fx.d.put(otherTenantAccount())
	tok := signToken(t, fx.keys, fx.clock.Now(), tokenSpec{claims: map[string]any{
		"purpose": purposeRevoke, "sub": "victim@other.org",
	}})
	w := fx.do(http.MethodPost, PathDelegatedRevoke, exchangeBody(tok), nil)
	if w.Code != http.StatusOK || w.Body.String() != `{"revoked":0}` {
		t.Fatalf("out-of-domain revoke: %d %s", w.Code, w.Body.String())
	}
}

// A session minted while the issuer could reach the domain stops working once
// the running configuration no longer lets it: narrowing an issuer and
// restarting must not leave its sessions alive until the absolute lifetime.
func TestDelegatedSessionOutsideTheIssuersDomainsIsRefused(t *testing.T) {
	t.Parallel()
	before := newDelegatedFixture(t, nil)
	sess := before.session(t, tokenSpec{})
	if w := before.do(http.MethodGet, PathWellKnown, "", bearer(sess.SessionToken)); w.Code != http.StatusOK {
		t.Fatalf("session before narrowing: %d", w.Code)
	}

	after := newDelegatedFixture(t, func(c *DelegatedConfig) {
		c.Sessions = before.store
		for i := range c.Issuers {
			c.Issuers[i].Domains = []string{"other.org"}
		}
	})
	w := after.do(http.MethodGet, PathWellKnown, "", bearer(sess.SessionToken))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("session after narrowing: %d %s, want 401", w.Code, w.Body.String())
	}
	if w := after.do(http.MethodPost, PathDelegatedRenew, "", bearer(sess.SessionToken)); w.Code != http.StatusUnauthorized {
		t.Fatalf("renew after narrowing: %d %s, want 401", w.Code, w.Body.String())
	}
}
