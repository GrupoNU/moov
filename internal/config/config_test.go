package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoadRequiresDatabaseURL(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "")

	if _, err := Load(); !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("Load() error = %v, want ErrMissingRequired", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://moov@localhost/moov")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got.LogLevel != DefaultLogLevel {
		t.Errorf("LogLevel = %q, want %q", got.LogLevel, DefaultLogLevel)
	}
	if got.LogFormat != DefaultLogFormat {
		t.Errorf("LogFormat = %q, want %q", got.LogFormat, DefaultLogFormat)
	}
	if got.HTTPAddr != DefaultHTTPAddr {
		t.Errorf("HTTPAddr = %q, want %q", got.HTTPAddr, DefaultHTTPAddr)
	}
	if got.ShutdownTimeout != DefaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %v, want %v", got.ShutdownTimeout, DefaultShutdownTimeout)
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	tests := []struct {
		name string
		key  string
		val  string
	}{
		{"log level", "MOOV_LOG_LEVEL", "verbose"},
		{"log format", "MOOV_LOG_FORMAT", "xml"},
		{"shutdown timeout syntax", "MOOV_SHUTDOWN_TIMEOUT", "soon"},
		{"shutdown timeout sign", "MOOV_SHUTDOWN_TIMEOUT", "-5s"},
		{"credential check interval syntax", "MOOV_CREDENTIAL_CHECK_INTERVAL", "often"},
		{"credential check interval sign", "MOOV_CREDENTIAL_CHECK_INTERVAL", "-1m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MOOV_DATABASE_URL", "postgres://moov@localhost/moov")
			t.Setenv(tt.key, tt.val)

			if _, err := Load(); err == nil {
				t.Fatalf("Load() with %s=%q succeeded, want error", tt.key, tt.val)
			}
		})
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://moov@localhost/moov")
	t.Setenv("MOOV_LOG_LEVEL", "debug")
	t.Setenv("MOOV_LOG_FORMAT", "text")
	t.Setenv("MOOV_HTTP_ADDR", "127.0.0.1:9999")
	t.Setenv("MOOV_SHUTDOWN_TIMEOUT", "5s")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got.LogLevel != "debug" || got.LogFormat != "text" || got.HTTPAddr != "127.0.0.1:9999" {
		t.Errorf("overrides not applied: %+v", got)
	}
	if got.ShutdownTimeout != 5*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 5s", got.ShutdownTimeout)
	}
}

// The credential diagnosis throttle (L2 credential lifecycle §4.3) is
// configurable; unset means the package default (zero here).
func TestLoadCredentialCheckInterval(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://moov@localhost/moov")
	got, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got.Accounts.CredentialCheckInterval != 0 {
		t.Errorf("unset interval = %v, want 0 (the package default)", got.Accounts.CredentialCheckInterval)
	}

	t.Setenv("MOOV_CREDENTIAL_CHECK_INTERVAL", "30m")
	if got, err = Load(); err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got.Accounts.CredentialCheckInterval != 30*time.Minute {
		t.Errorf("interval = %v, want 30m", got.Accounts.CredentialCheckInterval)
	}
}

// The password must never reach a log line. This test is the guard for that
// promise; it is deliberately exhaustive about DSN shapes because the redactor
// silently doing nothing is the failure mode that matters.
func TestStringRedactsPassword(t *testing.T) {
	const secret = "sup3rs3cr3t"

	tests := []struct {
		name string
		dsn  string
		keep string // a substring that must survive redaction, for diagnosability
	}{
		{"url form", "postgres://moov:" + secret + "@db:5432/moov?sslmode=disable", "db:5432"},
		{"keyword form", "host=db user=moov password=" + secret + " dbname=moov", "dbname=moov"},
		{"url without password", "postgres://moov@db:5432/moov", "moov@db"},
		{"no credentials", "host=db dbname=moov", "dbname=moov"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Config{
				LogLevel: "info", LogFormat: "json",
				HTTPAddr: ":8080", DatabaseURL: tt.dsn,
			}
			out := c.String()
			if strings.Contains(out, secret) {
				t.Fatalf("String() leaked the password: %s", out)
			}
			if !strings.Contains(out, tt.keep) {
				t.Errorf("String() dropped diagnostic detail %q: %s", tt.keep, out)
			}
		})
	}
}

func TestStringHandlesUnsetDSN(t *testing.T) {
	c := Config{LogLevel: "info", LogFormat: "json"}
	if !strings.Contains(c.String(), "(unset)") {
		t.Errorf("String() = %q, want it to mark the DSN as unset", c.String())
	}
}

// INFRA-8: the /metrics bearer token, in either form, never both, never short.
func TestLoadMetricsToken(t *testing.T) {
	t.Setenv("MOOV_DATABASE_URL", "postgres://moov@localhost/moov")
	long := strings.Repeat("t", 40)

	t.Setenv("MOOV_METRICS_TOKEN", "")
	t.Setenv("MOOV_METRICS_TOKEN_FILE", "")
	c, err := Load()
	if err != nil || c.MetricsToken != "" {
		t.Fatalf("default = %v / set=%t, want no token", err, c.MetricsToken != "")
	}

	t.Setenv("MOOV_METRICS_TOKEN", long)
	c, err = Load()
	if err != nil || c.MetricsToken != long {
		t.Fatalf("token from the environment not loaded: %v", err)
	}
	if strings.Contains(c.String(), long) {
		t.Fatal("String() prints the metrics token")
	}
	if !strings.Contains(c.String(), "metrics_token=set") {
		t.Errorf("String() does not say the token is set: %s", c.String())
	}

	path := t.TempDir() + "/metrics-token"
	if err := os.WriteFile(path, []byte(long+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOOV_METRICS_TOKEN_FILE", path)
	if _, err := Load(); err == nil {
		t.Fatal("both MOOV_METRICS_TOKEN and _FILE were accepted")
	}
	t.Setenv("MOOV_METRICS_TOKEN", "")
	c, err = Load()
	if err != nil || c.MetricsToken != long {
		t.Fatalf("token from the file not loaded (trimmed): %v", err)
	}

	t.Setenv("MOOV_METRICS_TOKEN_FILE", "")
	t.Setenv("MOOV_METRICS_TOKEN", "short")
	if _, err := Load(); err == nil {
		t.Fatal("a short metrics token was accepted")
	}
}
