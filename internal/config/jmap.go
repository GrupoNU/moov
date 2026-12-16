package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// JMAPConfig is the JMAP HTTP server's configuration (epic J1, L2-jmap-server
// §2.1: same daemon, its own listener and settings).
type JMAPConfig struct {
	// Enabled turns the JMAP server on (MOOV_JMAP_ENABLED).
	//
	// Opt-in for the same reason the sync supervisor is: the daemon must stay
	// startable — CI, first boot — without a reachable Dovecot, and the JMAP
	// server cannot authenticate anyone without one.
	Enabled bool

	// Addr is the JMAP listener address (MOOV_JMAP_ADDR). The default port
	// 8620 is a mnemonic for RFC 8620.
	Addr string

	// ExternalURL is the base URL clients reach the server at
	// (MOOV_JMAP_EXTERNAL_URL, e.g. "https://mail.example.com"), used for the
	// absolute URLs in the session object. Empty means "derive from each
	// request", which is correct behind the S1 same-origin proxy.
	ExternalURL string

	// CORSOrigins is the allowed-origin list (MOOV_JMAP_CORS_ORIGINS,
	// comma-separated; the single value "*" allows any origin without
	// credential support — see internal/jmaphttp/cors.go). Empty disables
	// CORS: same-origin clients only.
	CORSOrigins []string

	// IMAPHost is the Dovecot host auth LOGIN validation dials
	// (MOOV_JMAP_IMAP_HOST). Required when Enabled: inside the deployment it
	// is the Mailcow container alias "dovecot".
	IMAPHost string

	// IMAPPort is the Dovecot IMAP port (MOOV_JMAP_IMAP_PORT, default 143 —
	// STARTTLS on the internal network, as everywhere else in Moov).
	IMAPPort int

	// IMAPServerName is the certificate name for the auth connection
	// (MOOV_JMAP_IMAP_SERVER_NAME, falling back to MOOV_IMAP_SERVER_NAME —
	// the same S1 H2 alias-vs-certificate split the sync engine handles).
	IMAPServerName string

	// AuthCacheTTL is how long a positive Basic-auth validation is cached
	// (MOOV_JMAP_AUTH_CACHE_TTL). Zero means the jmaphttp default of 10
	// minutes (arbitration J-A1).
	AuthCacheTTL time.Duration

	// MaxSSEPerAccount caps concurrent EventSource push connections per
	// account (MOOV_SSE_MAX_CONN_PER_ACCOUNT, W-A4, default 4).
	//
	// The cap is per ACCOUNT rather than per server for the same reason
	// maxConcurrentRequests is: an SSE connection is cheap but unbounded in
	// time, so the failure mode to prevent is one client's reconnect loop
	// accumulating streams — which is a per-account phenomenon.
	MaxSSEPerAccount int

	// SieveEnabled turns the E6 Sieve surfaces on (MOOV_SIEVE_ENABLED,
	// default true when the JMAP server is enabled): SieveScript,
	// VacationResponse, the vendor filter surface and Quota. Opt-out exists
	// for a deployment whose ManageSieve is firewalled off; the daemon also
	// degrades to disabled ON ITS OWN when the startup capability probe
	// cannot reach ManageSieve (cmd/moovd logs it loudly).
	SieveEnabled bool

	// SieveHost is the ManageSieve host (MOOV_SIEVE_HOST, defaulting to
	// IMAPHost — the same Dovecot serves both).
	SieveHost string

	// SievePort is the ManageSieve port (MOOV_SIEVE_PORT, default 4190).
	SievePort int

	// BrandingDir is the root of the per-host branding directories
	// (MOOV_BRANDING_DIR, e.g. /etc/moov/branding holding
	// <host>/branding.json). Arbitration W-A1 of L2-pwa: the PWA reads
	// GET /branding before login to paint the customer's brand.
	//
	// Empty is a complete configuration, not a missing one: every host is
	// answered with Moov's own brand, which is what the pilot serves and what
	// most installations will ever need.
	BrandingDir string

	// BrandingAdmin enables the authenticated brand administration API
	// (MOOV_BRANDING_ADMIN, default true). It only has an effect when
	// BrandingDir is set; false makes every /branding/admin route answer the
	// same 404 an unknown route gets.
	BrandingAdmin bool

	// TrustedProxies are the networks of the reverse proxies in front of moovd
	// (MOOV_TRUSTED_PROXIES, comma-separated CIDRs or bare addresses). Only
	// for a TCP peer inside one of them is the client address taken from
	// X-Forwarded-For (the right-most untrusted entry); every per-IP limiter
	// keys on that address. Empty — the default — keeps the TCP peer, which
	// behind a proxy means every client shares one limiter bucket.
	TrustedProxies []netip.Prefix

	// ImageProxyDeny are extra addresses the remote-image proxy refuses
	// (MOOV_IMGPROXY_DENY, comma-separated CIDRs or bare addresses). Private,
	// loopback and special-purpose ranges are always refused; this is for the
	// host's OWN public addresses, which are none of those and would let the
	// proxy reach the other public services on the same machine by hairpin
	// (security audit 2026-12-15, CONT-8).
	ImageProxyDeny []netip.Prefix
}

// DefaultJMAPAddr is the default JMAP listen address.
const DefaultJMAPAddr = ":8620"

// loadJMAP reads the JMAP server's settings.
func loadJMAP() (JMAPConfig, error) {
	var j JMAPConfig
	var err error

	if j.Enabled, err = ParseBool("MOOV_JMAP_ENABLED", false); err != nil {
		return JMAPConfig{}, err
	}
	j.Addr = envOr("MOOV_JMAP_ADDR", DefaultJMAPAddr)
	j.ExternalURL = strings.TrimRight(os.Getenv("MOOV_JMAP_EXTERNAL_URL"), "/")
	j.IMAPHost = os.Getenv("MOOV_JMAP_IMAP_HOST")

	if v := os.Getenv("MOOV_JMAP_CORS_ORIGINS"); v != "" {
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				j.CORSOrigins = append(j.CORSOrigins, o)
			}
		}
	}

	j.IMAPPort = 143
	if v := os.Getenv("MOOV_JMAP_IMAP_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return JMAPConfig{}, fmt.Errorf("MOOV_JMAP_IMAP_PORT: %w", err)
		}
		if n < 1 || n > 65535 {
			return JMAPConfig{}, fmt.Errorf("MOOV_JMAP_IMAP_PORT: %d out of range", n)
		}
		j.IMAPPort = n
	}

	j.IMAPServerName = envOr("MOOV_JMAP_IMAP_SERVER_NAME", os.Getenv("MOOV_IMAP_SERVER_NAME"))

	if j.AuthCacheTTL, err = envDuration("MOOV_JMAP_AUTH_CACHE_TTL"); err != nil {
		return JMAPConfig{}, err
	}

	// Zero is left as zero rather than defaulted here: jmaphttp owns the
	// default (DefaultMaxSSEPerAccount), and defaulting in both places is how
	// the two drift apart. Explicit values are validated, though — a
	// negative cap would silently disable push.
	j.MaxSSEPerAccount = DefaultMaxSSEPerAccount
	if v := os.Getenv("MOOV_SSE_MAX_CONN_PER_ACCOUNT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return JMAPConfig{}, fmt.Errorf("MOOV_SSE_MAX_CONN_PER_ACCOUNT: %w", err)
		}
		if n < 1 {
			return JMAPConfig{}, fmt.Errorf(
				"MOOV_SSE_MAX_CONN_PER_ACCOUNT: %d must be at least 1", n)
		}
		j.MaxSSEPerAccount = n
	}

	// Not validated for existence here: jmaphttp warns at construction and
	// falls back to the Moov defaults, so a mistyped path degrades the brand
	// rather than refusing to start the mail server.
	j.BrandingDir = strings.TrimSpace(os.Getenv("MOOV_BRANDING_DIR"))
	if j.BrandingAdmin, err = ParseBool("MOOV_BRANDING_ADMIN", true); err != nil {
		return JMAPConfig{}, err
	}

	if j.TrustedProxies, err = parseTrustedProxies(os.Getenv("MOOV_TRUSTED_PROXIES")); err != nil {
		return JMAPConfig{}, err
	}

	if j.ImageProxyDeny, err = parsePrefixList("MOOV_IMGPROXY_DENY", os.Getenv("MOOV_IMGPROXY_DENY")); err != nil {
		return JMAPConfig{}, err
	}

	if j.SieveEnabled, err = ParseBool("MOOV_SIEVE_ENABLED", true); err != nil {
		return JMAPConfig{}, err
	}
	j.SieveHost = envOr("MOOV_SIEVE_HOST", j.IMAPHost)
	j.SievePort = 4190
	if v := os.Getenv("MOOV_SIEVE_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return JMAPConfig{}, fmt.Errorf("MOOV_SIEVE_PORT: %w", err)
		}
		if n < 1 || n > 65535 {
			return JMAPConfig{}, fmt.Errorf("MOOV_SIEVE_PORT: %d out of range", n)
		}
		j.SievePort = n
	}

	return j, nil
}

// parseTrustedProxies reads MOOV_TRUSTED_PROXIES. A bare address is a
// single-host prefix. A prefix that trusts every peer (/0) is refused: it
// would let any client write its own address into X-Forwarded-For.
func parseTrustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		var p netip.Prefix
		if strings.Contains(item, "/") {
			var err error
			if p, err = netip.ParsePrefix(item); err != nil {
				return nil, fmt.Errorf("MOOV_TRUSTED_PROXIES: %q is not a CIDR prefix: %w", item, err)
			}
		} else {
			a, err := netip.ParseAddr(item)
			if err != nil {
				return nil, fmt.Errorf("MOOV_TRUSTED_PROXIES: %q is not an address or CIDR prefix: %w", item, err)
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Bits() == 0 {
			return nil, fmt.Errorf("MOOV_TRUSTED_PROXIES: %q trusts every peer, which makes "+
				"X-Forwarded-For client-controlled; list the proxy networks instead", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// parsePrefixList reads a comma-separated list of CIDR prefixes or bare
// addresses (a bare address is a single-host prefix), masked.
func parsePrefixList(name, v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("%s: %q is not a CIDR prefix: %w", name, item, err)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not an address or CIDR prefix: %w", name, item, err)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// DefaultMaxSSEPerAccount is the default per-account EventSource connection
// cap (W-A4). It mirrors jmaphttp.DefaultMaxSSEPerAccount; config does not
// import jmaphttp (the dependency runs the other way), so the value is
// restated here and the two are pinned together by a test.
const DefaultMaxSSEPerAccount = 4

// validate checks the invariants of an enabled JMAP server.
func (j JMAPConfig) validate() error {
	if !j.Enabled {
		return nil
	}
	if j.IMAPHost == "" {
		return fmt.Errorf("%w: MOOV_JMAP_IMAP_HOST (required when MOOV_JMAP_ENABLED=1)", ErrMissingRequired)
	}
	return nil
}

// String renders the JMAP settings for logging. Nothing here is a secret.
func (j JMAPConfig) String() string {
	return fmt.Sprintf(
		"jmap_enabled=%t jmap_addr=%s jmap_external_url=%s jmap_cors_origins=%s "+
			"jmap_imap_host=%s jmap_imap_port=%d jmap_imap_server_name=%s jmap_auth_cache_ttl=%s "+
			"sse_max_conn_per_account=%d branding_dir=%s branding_admin=%t sieve_enabled=%t sieve_host=%s sieve_port=%d "+
			"trusted_proxies=%s",
		j.Enabled, j.Addr, orUnset(j.ExternalURL), orUnset(strings.Join(j.CORSOrigins, ",")),
		orUnset(j.IMAPHost), j.IMAPPort, orUnset(j.IMAPServerName), orDefault(j.AuthCacheTTL),
		j.MaxSSEPerAccount, orUnset(j.BrandingDir), j.BrandingAdmin, j.SieveEnabled, orUnset(j.SieveHost), j.SievePort,
		orUnset(joinPrefixes(j.TrustedProxies)),
	)
}

func joinPrefixes(ps []netip.Prefix) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return strings.Join(out, ",")
}
