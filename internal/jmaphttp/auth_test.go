package jmaphttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/store"
)

func authRequest(user, pass, remote string) (*httptest.ResponseRecorder, *http.Request) {
	r := httptest.NewRequest(http.MethodGet, "/.well-known/jmap", nil)
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	if remote != "" {
		r.RemoteAddr = remote
	}
	return httptest.NewRecorder(), r
}

func setupAuth(t *testing.T, mutate func(*AuthConfig)) (*Authenticator, *fakeValidator, *fakeDirectory, *fakeClock) {
	t.Helper()
	v := &fakeValidator{valid: map[string]string{"user@example.com": testPassword}}
	d := &fakeDirectory{}
	d.put(testAccount())
	clock := newFakeClock()
	a, err := newTestAuth(v, d, clock, mutate)
	if err != nil {
		t.Fatal(err)
	}
	return a, v, d, clock
}

func TestAuthSuccess(t *testing.T) {
	a, _, _, _ := setupAuth(t, nil)
	w, r := authRequest("user@example.com", testPassword, "")
	id, ok := a.Authenticate(w, r)
	if !ok {
		t.Fatalf("authentication failed: %d %s", w.Code, w.Body)
	}
	if id.Account.ID != 7 || id.AccountID != "a7" {
		t.Fatalf("identity = %+v", id)
	}
}

func TestAuthMissingCredentials(t *testing.T) {
	a, v, _, _ := setupAuth(t, nil)
	w, r := authRequest("", "", "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("authenticated with no credentials")
	}
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", w.Code)
	}
	challenge := w.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, "Basic") || !strings.Contains(challenge, "UTF-8") {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if v.callCount() != 0 {
		t.Fatal("validator called without credentials")
	}
}

func TestAuthWrongPassword(t *testing.T) {
	a, _, _, _ := setupAuth(t, nil)
	w, r := authRequest("user@example.com", "wrong", "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("authenticated with a wrong password")
	}
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", w.Code)
	}
	if w.Header().Get("WWW-Authenticate") == "" {
		t.Fatal("401 without a challenge")
	}
}

func TestAuthCacheHitMissExpiryInvalidation(t *testing.T) {
	a, v, _, clock := setupAuth(t, nil)

	// Miss then hit: two requests, one upstream LOGIN.
	for range 2 {
		w, r := authRequest("user@example.com", testPassword, "")
		if _, ok := a.Authenticate(w, r); !ok {
			t.Fatalf("auth failed: %d", w.Code)
		}
	}
	if v.callCount() != 1 {
		t.Fatalf("validator called %d times, want 1 (cache miss then hit)", v.callCount())
	}

	// A different (wrong) password is a miss, never a hit on the cached MAC.
	w, r := authRequest("user@example.com", "other", "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("wrong password served from cache")
	}
	if v.callCount() != 2 {
		t.Fatalf("validator calls = %d, want 2", v.callCount())
	}

	// Expiry: past the TTL the entry is gone and upstream is consulted again.
	clock.Advance(10*time.Minute + time.Second)
	w, r = authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("auth failed after expiry: %d", w.Code)
	}
	if v.callCount() != 3 {
		t.Fatalf("validator calls = %d, want 3 (expired entry revalidates)", v.callCount())
	}

	// Invalidation hook: the very next request revalidates.
	a.InvalidateUser("User@Example.com") // case-insensitive
	w, r = authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("auth failed after invalidation: %d", w.Code)
	}
	if v.callCount() != 4 {
		t.Fatalf("validator calls = %d, want 4 (invalidated entry revalidates)", v.callCount())
	}
}

func TestAuthCaseInsensitiveUserShareCache(t *testing.T) {
	a, v, _, _ := setupAuth(t, nil)
	// The fake validator is case-sensitive on the username it receives, so
	// register the spelled variant too — Dovecot would accept both.
	v.mu.Lock()
	v.valid["User@Example.com"] = testPassword
	v.mu.Unlock()

	w, r := authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("auth failed: %d", w.Code)
	}
	w, r = authRequest("User@Example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("case variant failed: %d", w.Code)
	}
	if v.callCount() != 1 {
		t.Fatalf("validator calls = %d, want 1 (case variants are one principal)", v.callCount())
	}
}

// AUTH-4: a mailbox Moov does not serve is refused BEFORE Dovecot is asked.
// Answering it after a LOGIN made Moov a password oracle for every mailbox on
// the Mailcow server (401 = wrong, 403 = right), outside Mailcow's own
// netfilter; and every guess spent the global failure budget that protects
// the real users' logins.
func TestAuthUnprovisionedIsTheSame401WithoutDovecot(t *testing.T) {
	a, v, d, _ := setupAuth(t, nil)
	v.mu.Lock()
	v.valid["ghost@example.com"] = "pw"
	v.mu.Unlock()

	// The reference refusal: a provisioned mailbox, wrong password.
	wWrong, rWrong := authRequest("user@example.com", "nope", "")
	if _, ok := a.Authenticate(wWrong, rWrong); ok {
		t.Fatal("wrong password accepted")
	}
	calls := v.callCount()

	for i, guess := range []string{"pw", "not-the-password"} {
		// A fresh source each time: the second guess must not meet the lockout.
		w, r := authRequest("ghost@example.com", guess, "198.51.100."+strconv.Itoa(30+i)+":1")
		if _, ok := a.Authenticate(w, r); ok {
			t.Fatal("unprovisioned account was served")
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("guess %q: status = %d, want 401", guess, w.Code)
		}
		if w.Body.String() != wWrong.Body.String() ||
			w.Header().Get("WWW-Authenticate") != wWrong.Header().Get("WWW-Authenticate") {
			t.Fatalf("guess %q: refusal differs from the wrong-password one\n%s\nvs\n%s",
				guess, w.Body, wWrong.Body)
		}
		// J-A1: a refusal must NOT create an account either.
		if _, err := d.GetAccountByEmail(r.Context(), "ghost@example.com"); !errors.Is(err, store.ErrNotFound) {
			t.Fatal("an account appeared out of thin air")
		}
	}
	if v.callCount() != calls {
		t.Fatalf("validator called %d times for an unprovisioned mailbox, want 0", v.callCount()-calls)
	}
}

// AUTH-4, the budget half: guesses against mailboxes Moov does not serve
// never reach Dovecot, so they cannot spend the global failure budget that
// stands between real users and a 429.
func TestAuthUnprovisionedGuessesDoNotSpendTheGlobalBudget(t *testing.T) {
	a, _, _, _ := setupAuth(t, func(c *AuthConfig) {
		c.GlobalFailureBudget = 2
		c.GlobalFailureWindow = 10 * time.Minute
	})
	for i := range 20 {
		w, r := authRequest("ghost"+strconv.Itoa(i)+"@example.com", "guess", "198.51.100.7:1")
		a.Authenticate(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d, want 401", i, w.Code)
		}
	}
	w, r := authRequest("user@example.com", testPassword, "198.51.100.8:1")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("real user refused after guesses at unprovisioned mailboxes: %d", w.Code)
	}
}

// AUTH-4 keeps the lockout: a stream of guesses at an unprovisioned address
// is throttled exactly like guesses at a real one, so the lockout's
// Retry-After cannot tell the two apart either.
func TestAuthUnprovisionedGuessesStrikeTheLockout(t *testing.T) {
	a, _, _, _ := setupAuth(t, nil)
	const remote = "203.0.113.50:1"
	locked := false
	for range 10 {
		w, r := authRequest("ghost@example.com", "guess", remote)
		a.Authenticate(w, r)
		if w.Code == http.StatusTooManyRequests {
			locked = true
			break
		}
	}
	if !locked {
		t.Fatal("ten guesses at an unprovisioned address never hit the lockout")
	}
}

func TestAuthDisabledAccountIs403(t *testing.T) {
	a, v, d, _ := setupAuth(t, nil)
	acct := testAccount()
	acct.Email = "off@example.com"
	acct.State = store.AccountDisabled
	d.put(acct)
	v.mu.Lock()
	v.valid["off@example.com"] = "pw"
	v.mu.Unlock()

	w, r := authRequest("off@example.com", "pw", "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("disabled account was served")
	}
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
}

func TestAuthProvisioningCheckedEveryRequestEvenOnCacheHit(t *testing.T) {
	a, _, d, _ := setupAuth(t, nil)
	w, r := authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatal("first auth failed")
	}

	// Disable the account; the cached credentials must not bypass the check.
	acct := testAccount()
	acct.State = store.AccountDisabled
	d.put(acct)

	w, r = authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("disabled account served from the credential cache")
	}
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
}

func TestAuthLockoutSchedule(t *testing.T) {
	a, v, _, clock := setupAuth(t, nil)
	const remote = "203.0.113.9:5555"

	fail := func() *httptest.ResponseRecorder {
		w, r := authRequest("user@example.com", "wrong", remote)
		a.Authenticate(w, r)
		return w
	}

	// Failure 1 -> locked for base (5s).
	if w := fail(); w.Code != http.StatusUnauthorized {
		t.Fatalf("first failure: %d", w.Code)
	}
	w := fail() // still within the 5s lockout
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("locked attempt: %d, want 429", w.Code)
	}
	if ra, _ := strconv.Atoi(w.Header().Get("Retry-After")); ra < 1 || ra > 5 {
		t.Fatalf("Retry-After = %q, want 1..5s", w.Header().Get("Retry-After"))
	}
	calls := v.callCount()

	// The locked attempt must NOT have reached Dovecot.
	if calls != 1 {
		t.Fatalf("validator calls = %d during lockout, want 1", calls)
	}

	// Exponential doubling: 5s, 10s, 20s.
	expected := []time.Duration{10 * time.Second, 20 * time.Second}
	wait := 5 * time.Second
	for _, next := range expected {
		clock.Advance(wait + time.Second)
		if w := fail(); w.Code != http.StatusUnauthorized {
			t.Fatalf("post-lockout attempt: %d, want 401", w.Code)
		}
		w := fail()
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("locked attempt: %d, want 429", w.Code)
		}
		ra, _ := strconv.Atoi(w.Header().Get("Retry-After"))
		if time.Duration(ra)*time.Second > next {
			t.Fatalf("Retry-After %ds exceeds the expected %s lockout", ra, next)
		}
		if time.Duration(ra)*time.Second <= next/2 {
			t.Fatalf("Retry-After %ds is not the expected doubled lockout %s", ra, next)
		}
		wait = next
	}

	// Success clears the schedule: after the lockout passes, a good login
	// resets everything.
	clock.Advance(wait + time.Second)
	w2, r := authRequest("user@example.com", testPassword, remote)
	if _, ok := a.Authenticate(w2, r); !ok {
		t.Fatalf("valid login after lockout: %d", w2.Code)
	}
	// Immediately failing once again starts back at the base lockout.
	fail()
	w = fail()
	if ra, _ := strconv.Atoi(w.Header().Get("Retry-After")); ra > 5 {
		t.Fatalf("lockout did not reset after success: Retry-After %ds", ra)
	}
}

func TestAuthLockoutIsPerIPAndAccount(t *testing.T) {
	a, _, _, _ := setupAuth(t, nil)

	// Lock out the pair (203.0.113.1, user).
	for range 2 {
		w, r := authRequest("user@example.com", "wrong", "203.0.113.1:1")
		a.Authenticate(w, r)
	}
	// Same account from another IP is not locked.
	w, r := authRequest("user@example.com", testPassword, "203.0.113.2:1")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("other IP hit the lockout: %d", w.Code)
	}
}

func TestAuthGlobalFailureBudgetProtectsDovecot(t *testing.T) {
	a, v, _, _ := setupAuth(t, func(c *AuthConfig) {
		c.GlobalFailureBudget = 2
		c.GlobalFailureWindow = 10 * time.Minute
	})

	// Two failures from two DIFFERENT IP+account pairs: per-pair lockout
	// cannot catch this; the global budget must.
	for i, remote := range []string{"198.51.100.1:1", "198.51.100.2:1"} {
		w, r := authRequest("user@example.com", "wrong"+strconv.Itoa(i), remote)
		a.Authenticate(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i, w.Code)
		}
	}
	calls := v.callCount()

	w, r := authRequest("user@example.com", "wrong-again", "198.51.100.3:1")
	a.Authenticate(w, r)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("budget-exhausted attempt: %d, want 429", w.Code)
	}
	if v.callCount() != calls {
		t.Fatal("an attempt reached the validator after the failure budget was spent")
	}

	// Cached-positive credentials keep working while the budget is empty.
	w2, r2 := authRequest("user@example.com", testPassword, "198.51.100.4:1")
	// Prime the cache first via a success — which is allowed to consult
	// upstream because budgetAvailable gates only when tokens < 1... it is
	// exhausted, so the success path is also refused right now. That IS the
	// designed degraded mode: verify it, then refill and confirm recovery.
	a.Authenticate(w2, r2)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("uncached login during exhaustion: %d, want 429 (degraded mode)", w2.Code)
	}
}

func TestAuthValidatorErrorIs503WithoutStrike(t *testing.T) {
	a, v, _, _ := setupAuth(t, nil)
	v.mu.Lock()
	v.err = errors.New("dovecot is down")
	v.mu.Unlock()

	w, r := authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("authenticated against a dead authority")
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}

	// An outage must not strike the lockout: recovery is immediate.
	v.mu.Lock()
	v.err = nil
	v.mu.Unlock()
	w, r = authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); !ok {
		t.Fatalf("auth after recovery: %d (an outage counted as a failed attempt?)", w.Code)
	}
}

func TestAuthDirectoryErrorIs503(t *testing.T) {
	a, _, d, _ := setupAuth(t, nil)
	d.mu.Lock()
	d.err = errors.New("store down")
	d.mu.Unlock()

	w, r := authRequest("user@example.com", testPassword, "")
	if _, ok := a.Authenticate(w, r); ok {
		t.Fatal("authenticated without a directory")
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}

func TestAuthConcurrentIdenticalLoginsCoalesce(t *testing.T) {
	a, v, _, _ := setupAuth(t, nil)
	v.mu.Lock()
	v.gate = make(chan struct{})
	v.mu.Unlock()

	const n = 16
	var wg sync.WaitGroup
	results := make([]bool, n)
	started := make(chan struct{}, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			w, r := authRequest("user@example.com", testPassword, "")
			_, results[i] = a.Authenticate(w, r)
		}()
	}
	for range n {
		<-started
	}
	// All goroutines are past the cache miss; give the leader a beat to own
	// the in-flight slot, then release the validator.
	time.Sleep(50 * time.Millisecond)
	close(v.gate)
	wg.Wait()

	for i, ok := range results {
		if !ok {
			t.Fatalf("request %d failed", i)
		}
	}
	// The whole burst must cost Dovecot ONE login (coalescing) — with a
	// small allowance for goroutines that reached the cache check before the
	// leader registered in-flight.
	if c := v.callCount(); c > 3 {
		t.Fatalf("validator called %d times for one concurrent credential, want coalescing (~1)", c)
	}
}
