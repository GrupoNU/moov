package jmaphttp

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// AUTH-2: behind the public Caddy every request's TCP peer is the proxy, so
// without MOOV_TRUSTED_PROXIES the per-IP limiters are one global limiter
// that any anonymous client can drain for everybody.

// pilotProxies is the shape of the pilot's configuration: the front network.
var pilotProxies = []netip.Prefix{netip.MustParsePrefix("172.19.0.0/16")}

const proxyPeer = "172.19.0.5:41234"

func newProxiedServer(t *testing.T, trusted []netip.Prefix) (*Server, *fakeClock) {
	t.Helper()
	v := &fakeValidator{valid: map[string]string{"user@example.com": testPassword}}
	d := &fakeDirectory{}
	d.put(testAccount())
	clock := newFakeClock()
	auth, err := newTestAuth(v, d, clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{TrustedProxies: trusted}, auth)
	if err != nil {
		t.Fatal(err)
	}
	return s, clock
}

func basicVia(s *Server, peer, xff, password string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, PathWellKnown, nil)
	r.RemoteAddr = peer
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	r.SetBasicAuth("user@example.com", password)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// Two clients behind the trusted proxy are two clients: one locking itself
// out of an account does not lock the other out.
func TestLockoutBehindATrustedProxyIsPerRealClient(t *testing.T) {
	t.Parallel()
	s, _ := newProxiedServer(t, pilotProxies)
	for range 2 {
		basicVia(s, proxyPeer, "203.0.113.1", "wrong")
	}
	if w := basicVia(s, proxyPeer, "203.0.113.1", "wrong"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("attacker after failures: %d, want 429", w.Code)
	}
	if w := basicVia(s, proxyPeer, "198.51.100.20", testPassword); w.Code != http.StatusOK {
		t.Fatalf("another client behind the same proxy: %d %s, want 200", w.Code, w.Body.String())
	}
}

// X-Forwarded-For from a peer that is NOT a trusted proxy is ignored: a
// client cannot rotate its lockout key by rotating a header.
func TestForwardedForFromAnUntrustedPeerIsIgnored(t *testing.T) {
	t.Parallel()
	s, _ := newProxiedServer(t, pilotProxies)
	const attacker = "203.0.113.66:5555"
	basicVia(s, attacker, "192.0.2.1", "wrong")
	if w := basicVia(s, attacker, "192.0.2.2", "wrong"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed XFF rotated the lockout key: %d, want 429", w.Code)
	}
	// And with no trusted proxies at all, the header is ignored from anyone —
	// the pre-existing behaviour, kept as the default.
	s2, _ := newProxiedServer(t, nil)
	basicVia(s2, proxyPeer, "192.0.2.1", "wrong")
	if w := basicVia(s2, proxyPeer, "192.0.2.2", "wrong"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("XFF honoured with no trusted proxies: %d, want 429", w.Code)
	}
}

func TestClientAddressResolution(t *testing.T) {
	t.Parallel()
	trusted := []netip.Prefix{
		netip.MustParsePrefix("172.19.0.0/16"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("fd00::/8"),
	}
	cases := []struct {
		name, peer string
		xff        []string
		want       string
	}{
		{"untrusted peer, no header", "203.0.113.1:1", nil, "203.0.113.1"},
		{"untrusted peer, header ignored", "203.0.113.1:1", []string{"192.0.2.9"}, "203.0.113.1"},
		{"trusted peer, no header", "172.19.0.5:1", nil, "172.19.0.5"},
		{"trusted peer, one client", "172.19.0.5:1", []string{"192.0.2.9"}, "192.0.2.9"},
		{"client-supplied prefix is not believed", "172.19.0.5:1", []string{"6.6.6.6, 192.0.2.9"}, "192.0.2.9"},
		{"chain of trusted proxies is skipped", "172.19.0.5:1", []string{"192.0.2.9, 10.1.2.3"}, "192.0.2.9"},
		{"several header lines are one list", "172.19.0.5:1", []string{"6.6.6.6", "192.0.2.9, 10.1.2.3"}, "192.0.2.9"},
		{"spaces and IPv6", "[fd00::1]:1", []string{" 2001:db8::7 "}, "2001:db8::7"},
		{"IPv4-mapped peer is unmapped", "[::ffff:172.19.0.5]:1", []string{"192.0.2.9"}, "192.0.2.9"},
		{"entry with a port", "172.19.0.5:1", []string{"192.0.2.9:4711"}, "192.0.2.9"},
		{"bracketed IPv6 with a port", "172.19.0.5:1", []string{"[2001:db8::7]:4711"}, "2001:db8::7"},
		// Garbage where the trusted proxy's own entry should be means the
		// chain cannot be trusted: fall back to the peer (stricter, never
		// looser).
		{"garbage entry", "172.19.0.5:1", []string{"6.6.6.6, not-an-ip"}, "172.19.0.5"},
		{"all hops trusted", "172.19.0.5:1", []string{"10.0.0.1, 10.0.0.2"}, "10.0.0.1"},
	}
	res := newClientIPResolver(trusted)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = c.peer
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := res.resolve(r); got != c.want {
				t.Fatalf("resolve = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTrustEveryoneIsRefused(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"0.0.0.0/0", "::/0"} {
		auth, _ := newTestAuth(&fakeValidator{}, &fakeDirectory{}, newFakeClock(), nil)
		if _, err := New(Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix(p)}}, auth); err == nil {
			t.Fatalf("%s accepted: trusting every peer makes X-Forwarded-For client-controlled", p)
		}
	}
}
