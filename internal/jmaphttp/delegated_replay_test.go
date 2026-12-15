package jmaphttp

import (
	"net/http"
	"testing"
	"time"
)

// AUTH-3: the verifier admits a token until exp + delegatedClockSkew, so the
// replay cache must remember its jti at least that long. Before the fix the
// jti was kept only until exp: a presentation in (exp, exp+skew] swept the
// row, found the id fresh and minted a SECOND session from the same token.
func TestDelegatedReplayIsRefusedInsideTheSkewAfterExp(t *testing.T) {
	t.Parallel()
	fx := newDelegatedFixture(t, nil)
	now := fx.clock.Now()
	exp := now.Add(2 * time.Minute)
	token := signToken(t, fx.keys, now, tokenSpec{claims: map[string]any{"exp": exp.Unix()}})

	if w := fx.exchange(token); w.Code != http.StatusOK {
		t.Fatalf("first presentation: %d %s", w.Code, w.Body.String())
	}

	// Past exp but inside the tolerance: the signature, aud and exp checks
	// all still pass, so only the replay cache stands between this request
	// and a second session.
	fx.clock.Advance(exp.Sub(now) + delegatedClockSkew/3)
	fx.freshIP()
	if w := fx.exchange(token); w.Code != http.StatusUnauthorized || w.Body.String() != invalidTokenBody {
		t.Fatalf("replay %s after exp: %d %s, want the single 401",
			delegatedClockSkew/3, w.Code, w.Body.String())
	}
	if n := len(fx.store.sessions); n != 1 {
		t.Fatalf("%d sessions exist for one token, want 1", n)
	}

	// Past the tolerance the token is refused on exp — the cache may forget.
	fx.clock.Advance(delegatedClockSkew)
	if w := fx.exchange(token); w.Code != http.StatusUnauthorized {
		t.Fatalf("after the skew: %d, want 401", w.Code)
	}
}
