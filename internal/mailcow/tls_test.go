package mailcow

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// INFRA-6 (security audit 2026-12-15). The daemon reaches Mailcow's API at a
// container address whose certificate names the PUBLIC hostname, so the
// pilot ran with MOOV_MAILCOW_INSECURE_SKIP_VERIFY=1 — sending the read-write
// key to whatever answered on the bridge. These pin the two knobs that make
// verification possible there: the name to verify (defaulting to the Host
// header the request is addressed to) and a CA bundle for a private CA.

// tlsMailcow is an HTTPS fake whose certificate is valid for "example.com"
// (httptest's built-in cert), reached by IP as the daemon reaches nginx.
func tlsMailcow(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"username":"a@example.com","domain":"example.com"}`)
	}))
	t.Cleanup(srv.Close)
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, block, 0o600); err != nil {
		t.Fatal(err)
	}
	return srv, caPath
}

func getMailbox(t *testing.T, cfg Config) error {
	t.Helper()
	c, err := New(cfg)
	if err != nil {
		return err
	}
	_, err = c.GetMailbox(context.Background(), "a@example.com")
	return err
}

func TestTLSVerifiesAgainstTheCAFileAndTheServerName(t *testing.T) {
	srv, caPath := tlsMailcow(t)
	base := Config{BaseURL: srv.URL, APIKey: "TEST-KEY-000000", CAFile: caPath} // secret-guard:allow — test fixture

	t.Run("no CA: refused, the key never leaves", func(t *testing.T) {
		cfg := base
		cfg.CAFile = ""
		cfg.TLSServerName = "example.com"
		if err := getMailbox(t, cfg); err == nil {
			t.Fatal("an unknown CA was accepted")
		}
	})
	t.Run("CA and an explicit server name: verified", func(t *testing.T) {
		cfg := base
		cfg.TLSServerName = "example.com"
		if err := getMailbox(t, cfg); err != nil {
			t.Fatalf("verified call failed: %v", err)
		}
	})
	t.Run("the Host header names the certificate by default", func(t *testing.T) {
		cfg := base
		cfg.HostHeader = "example.com"
		if err := getMailbox(t, cfg); err != nil {
			t.Fatalf("call verified against the Host header failed: %v", err)
		}
	})
	t.Run("a name the certificate does not carry: refused", func(t *testing.T) {
		cfg := base
		cfg.TLSServerName = "not-mailcow.example"
		err := getMailbox(t, cfg)
		if err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("a wrong server name = %v, want a certificate error", err)
		}
	})
}

func TestTLSCAFileThatIsNotPEMIsAStartupError(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(bad, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{BaseURL: "https://172.22.1.11", APIKey: "k", CAFile: bad}); err == nil {
		t.Fatal("a CA file with no certificate was accepted")
	}
	if _, err := New(Config{BaseURL: "https://172.22.1.11", APIKey: "k", CAFile: bad + ".missing"}); err == nil {
		t.Fatal("a missing CA file was accepted")
	}
}

func TestLoadConfigReadsTheTLSKnobs(t *testing.T) {
	t.Setenv(EnvBaseURL, "https://172.22.1.11")
	t.Setenv(EnvAPIKey, "k")
	t.Setenv(EnvAPIKeyFile, "")
	t.Setenv(EnvTLSServerName, "mail.example.com")
	t.Setenv(EnvCAFile, "/etc/moov/mailcow-ca.pem")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.TLSServerName != "mail.example.com" || c.CAFile != "/etc/moov/mailcow-ca.pem" {
		t.Fatalf("TLS knobs not loaded: %s", c)
	}
	if s := c.String(); !strings.Contains(s, "tls_server_name=mail.example.com") ||
		!strings.Contains(s, "ca_file=/etc/moov/mailcow-ca.pem") {
		t.Fatalf("String() does not report the TLS knobs: %s", s)
	}
}
