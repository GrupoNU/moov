package jmaphttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The client address every per-IP limiter keys on (AUTH-2).
//
// # Why the TCP peer alone was not enough
//
// The Basic lockout (ip|user), the bearer-refusal budget and the delegated
// exchange budget are all "per client IP". Behind the public Caddy every
// request's TCP peer is Caddy's container address, so each of them was in
// fact ONE bucket shared by the whole Internet: twenty bad logins from anyone
// rate-limited every login, a few wrong passwords for a known address locked
// that mailbox for everyone, and a stream of junk bearer tokens signed out
// every delegated session. "Stricter, never looser" was true about brute
// force and false about availability: the limiter had become a remote off
// switch.
//
// # Why X-Forwarded-For is still not simply believed
//
// The header is client-supplied. Read unconditionally it lets an attacker
// pick a new lockout key per request, which is worse than the problem above.
// So it is read under two conditions, both of which must hold:
//
//  1. The TCP peer is a configured trusted proxy (MOOV_TRUSTED_PROXIES). A
//     request that reaches moovd any other way has its header ignored.
//  2. The address taken is the RIGHT-MOST entry that is not itself a trusted
//     proxy. Each proxy appends the peer it saw; everything to the left of
//     the first untrusted hop was written by the client and is worthless,
//     while the entry our own proxy appended is the one fact in the header
//     nobody else could forge.
//
// An entry that does not parse where a trusted hop's entry should be means
// the chain cannot be read; the resolver then falls back to the TCP peer,
// which is the old behaviour — stricter, never looser. Trusting every
// network (a /0 prefix) is refused at startup: it would make the header
// client-controlled again.
//
// The public front's Caddyfile sets `trusted_proxies static` with nothing in
// it, so Caddy discards any inbound X-Forwarded-For and writes its own with
// the real peer — the header moovd receives from it has exactly one entry.

// clientIPKey carries the resolved address in the request context.
type clientIPKey struct{}

// clientIPResolver maps a request to its client address.
type clientIPResolver struct {
	trusted []netip.Prefix
}

func newClientIPResolver(trusted []netip.Prefix) *clientIPResolver {
	cp := make([]netip.Prefix, len(trusted))
	for i, p := range trusted {
		cp[i] = p.Masked()
	}
	return &clientIPResolver{trusted: cp}
}

// validateTrustedProxies refuses a configuration that would hand the client
// address to the client.
func validateTrustedProxies(prefixes []netip.Prefix) error {
	for _, p := range prefixes {
		if !p.IsValid() {
			return errors.New("jmaphttp: an invalid trusted proxy prefix")
		}
		if p.Bits() == 0 {
			return fmt.Errorf("jmaphttp: trusted proxy prefix %s trusts every peer, "+
				"which makes X-Forwarded-For client-controlled; list the proxy networks instead", p)
		}
	}
	return nil
}

func (c *clientIPResolver) isTrusted(a netip.Addr) bool {
	for _, p := range c.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// resolve returns the client address of r under the rules above.
func (c *clientIPResolver) resolve(r *http.Request) string {
	peerStr := peerHost(r)
	peer, err := netip.ParseAddr(peerStr)
	if err != nil {
		return peerStr
	}
	peer = peer.Unmap()
	if !c.isTrusted(peer) {
		return peer.String()
	}

	var hops []string
	for _, line := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(line, ",")...)
	}
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		addr, ok := parseForwardedAddr(strings.TrimSpace(hops[i]))
		if !ok {
			return peer.String()
		}
		if !c.isTrusted(addr) {
			return addr.String()
		}
		client = addr
	}
	// Every hop was a trusted proxy (or there was no header): the left-most
	// one we could read is the best we know.
	return client.String()
}

// parseForwardedAddr reads one X-Forwarded-For entry: a bare address, or an
// address with a port (`192.0.2.9:4711`, `[2001:db8::7]:4711`).
func parseForwardedAddr(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

// peerHost is the TCP peer's address without its port.
func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientIPMiddleware resolves the client address once per request, before
// anything that logs or rate-limits by it. Installed only when trusted
// proxies are configured; without it clientIP is the TCP peer.
func (s *Server) clientIPMiddleware(next http.Handler) http.Handler {
	res := s.ipResolver
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), clientIPKey{}, res.resolve(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// clientIP is the key every per-IP limiter uses: the address the middleware
// resolved, or the TCP peer when no trusted proxy is configured.
func clientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(clientIPKey{}).(string); ok && ip != "" {
		return ip
	}
	return peerHost(r)
}
