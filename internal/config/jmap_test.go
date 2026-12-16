package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// The JMAP settings (J1). Same conventions as the sync settings tests:
// t.Setenv scopes every variable to the test, and Load is exercised whole so
// interactions (validation, String) are covered.

func TestJMAPDefaults(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	j := cfg.JMAP
	if j.Enabled {
		t.Fatal("JMAP must be opt-in")
	}
	if j.Addr != DefaultJMAPAddr {
		t.Fatalf("Addr = %q", j.Addr)
	}
	if j.IMAPPort != 143 {
		t.Fatalf("IMAPPort = %d", j.IMAPPort)
	}
	if j.AuthCacheTTL != 0 {
		t.Fatalf("AuthCacheTTL = %s, want 0 (meaning the jmaphttp default)", j.AuthCacheTTL)
	}
}

func TestJMAPFullConfiguration(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("MOOV_JMAP_ENABLED", "1")
	t.Setenv("MOOV_JMAP_ADDR", ":9999")
	t.Setenv("MOOV_JMAP_EXTERNAL_URL", "https://mail.example.com/")
	t.Setenv("MOOV_JMAP_CORS_ORIGINS", "https://a.example, https://b.example ,")
	t.Setenv("MOOV_JMAP_IMAP_HOST", "dovecot")
	t.Setenv("MOOV_JMAP_IMAP_PORT", "10143")
	t.Setenv("MOOV_JMAP_IMAP_SERVER_NAME", "mail.example.com")
	t.Setenv("MOOV_JMAP_AUTH_CACHE_TTL", "5m")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	j := cfg.JMAP
	if !j.Enabled || j.Addr != ":9999" || j.IMAPHost != "dovecot" || j.IMAPPort != 10143 {
		t.Fatalf("parsed = %+v", j)
	}
	if j.ExternalURL != "https://mail.example.com" {
		t.Fatalf("ExternalURL = %q (trailing slash must be trimmed)", j.ExternalURL)
	}
	if len(j.CORSOrigins) != 2 || j.CORSOrigins[0] != "https://a.example" || j.CORSOrigins[1] != "https://b.example" {
		t.Fatalf("CORSOrigins = %v", j.CORSOrigins)
	}
	if j.IMAPServerName != "mail.example.com" {
		t.Fatalf("IMAPServerName = %q", j.IMAPServerName)
	}
	if j.AuthCacheTTL != 5*time.Minute {
		t.Fatalf("AuthCacheTTL = %s", j.AuthCacheTTL)
	}
}

func TestJMAPServerNameFallsBackToSyncVariable(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("MOOV_IMAP_SERVER_NAME", "mail.example.com")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JMAP.IMAPServerName != "mail.example.com" {
		t.Fatalf("IMAPServerName = %q, want the MOOV_IMAP_SERVER_NAME fallback", cfg.JMAP.IMAPServerName)
	}
}

func TestJMAPEnabledRequiresIMAPHost(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("MOOV_JMAP_ENABLED", "1")

	_, err := Load()
	if !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("err = %v, want ErrMissingRequired for MOOV_JMAP_IMAP_HOST", err)
	}
}

func TestJMAPRejectsBadValues(t *testing.T) {
	for name, env := range map[string][2]string{
		"bad port":     {"MOOV_JMAP_IMAP_PORT", "eighty"},
		"port range":   {"MOOV_JMAP_IMAP_PORT", "70000"},
		"bad ttl":      {"MOOV_JMAP_AUTH_CACHE_TTL", "soon"},
		"negative ttl": {"MOOV_JMAP_AUTH_CACHE_TTL", "-1m"},
		"bad enabled":  {"MOOV_JMAP_ENABLED", "yes please"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
			t.Setenv(env[0], env[1])
			if _, err := Load(); err == nil {
				t.Fatalf("%s=%q was accepted", env[0], env[1])
			}
		})
	}
}

func TestJMAPStringIsGreppableAndSecretFree(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:secret@h/db")
	t.Setenv("MOOV_JMAP_ENABLED", "1")
	t.Setenv("MOOV_JMAP_IMAP_HOST", "dovecot")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := cfg.String()
	for _, want := range []string{"jmap_enabled=true", "jmap_addr=", "jmap_imap_host=dovecot"} {
		if !strings.Contains(s, want) {
			t.Errorf("Config.String() lacks %q: %s", want, s)
		}
	}
	if strings.Contains(s, "secret") {
		t.Fatalf("Config.String() leaks the database password: %s", s)
	}
}

// The SSE push cap (W4a, W-A4).

func TestJMAPSSECapDefault(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.JMAP.MaxSSEPerAccount; got != DefaultMaxSSEPerAccount {
		t.Errorf("MaxSSEPerAccount = %d, want the W-A4 default %d", got, DefaultMaxSSEPerAccount)
	}
}

func TestJMAPSSECapFromEnv(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("MOOV_SSE_MAX_CONN_PER_ACCOUNT", "9")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.JMAP.MaxSSEPerAccount; got != 9 {
		t.Errorf("MaxSSEPerAccount = %d, want 9", got)
	}
	if !strings.Contains(cfg.JMAP.String(), "sse_max_conn_per_account=9") {
		t.Errorf("String() does not report the cap: %s", cfg.JMAP.String())
	}
}

// A cap below 1 would silently disable push for every account, so it is a
// configuration error rather than a value to clamp.
func TestJMAPSSECapRejectsNonPositive(t *testing.T) {
	for _, v := range []string{"0", "-1", "many"} {
		t.Run(v, func(t *testing.T) {
			t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")
			t.Setenv("MOOV_SSE_MAX_CONN_PER_ACCOUNT", v)

			if _, err := Load(); err == nil {
				t.Errorf("MOOV_SSE_MAX_CONN_PER_ACCOUNT=%q was accepted", v)
			}
		})
	}
}

// AUTH-2: MOOV_TRUSTED_PROXIES. Empty is the default and means "the TCP peer
// is the client"; anything malformed, or a prefix that trusts every peer, is
// a startup error rather than a silently spoofable limiter.
func TestJMAPTrustedProxies(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")

	t.Setenv("MOOV_TRUSTED_PROXIES", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.JMAP.TrustedProxies) != 0 {
		t.Fatalf("default TrustedProxies = %v, want none", cfg.JMAP.TrustedProxies)
	}

	t.Setenv("MOOV_TRUSTED_PROXIES", " 172.19.0.0/16, 10.1.2.3 ,fd00::/8,172.20.5.9/16")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var got []string
	for _, p := range cfg.JMAP.TrustedProxies {
		got = append(got, p.String())
	}
	want := "172.19.0.0/16,10.1.2.3/32,fd00::/8,172.20.0.0/16"
	if strings.Join(got, ",") != want {
		t.Fatalf("TrustedProxies = %v, want %s (bare address = single host, prefixes masked)", got, want)
	}
	if !strings.Contains(cfg.JMAP.String(), "trusted_proxies="+want) {
		t.Errorf("String() does not report the proxies: %s", cfg.JMAP.String())
	}

	for _, bad := range []string{"0.0.0.0/0", "::/0", "not-an-ip", "172.19.0.0/33"} {
		t.Setenv("MOOV_TRUSTED_PROXIES", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "MOOV_TRUSTED_PROXIES") {
			t.Errorf("%q: err = %v, want a MOOV_TRUSTED_PROXIES error", bad, err)
		}
	}
}

// CONT-8: MOOV_IMGPROXY_DENY, the host's own addresses the image proxy must
// never fetch from.
func TestJMAPImageProxyDeny(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://u:p@h/db")

	t.Setenv("MOOV_IMGPROXY_DENY", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.JMAP.ImageProxyDeny) != 0 {
		t.Fatalf("default ImageProxyDeny = %v, want none", cfg.JMAP.ImageProxyDeny)
	}

	t.Setenv("MOOV_IMGPROXY_DENY", "203.0.113.10, 203.0.113.0/24,2001:db8::1")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var got []string
	for _, p := range cfg.JMAP.ImageProxyDeny {
		got = append(got, p.String())
	}
	if want := "203.0.113.10/32,203.0.113.0/24,2001:db8::1/128"; strings.Join(got, ",") != want {
		t.Fatalf("ImageProxyDeny = %v, want %s", got, want)
	}

	t.Setenv("MOOV_IMGPROXY_DENY", "not-an-ip")
	if _, err := Load(); err == nil {
		t.Fatal("a malformed MOOV_IMGPROXY_DENY was accepted")
	}
}
