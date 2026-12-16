package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// writeSecret writes a password file the way an operator would (often with
// a trailing newline from the editor or `echo`) and returns its path.
func writeSecret(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "postgres_password")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The password pgx will actually send, parsed the way store.Open parses the
// DSN — not the way this package built it. A DSN that only round-trips
// through our own helper proves nothing.
func pgxPassword(t *testing.T, dsn string) string {
	t.Helper()
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgconn.ParseConfig rejected the built DSN: %v", err)
	}
	return cfg.Password
}

func TestDatabaseURLFromEnvWithoutFileIsVerbatim(t *testing.T) {
	const dsn = "postgres://moov:inline@postgres:5432/moov?sslmode=disable"
	t.Setenv(EnvDatabaseURL, dsn)
	t.Setenv(EnvDatabasePasswordFile, "")

	got, err := DatabaseURLFromEnv()
	if err != nil || got != dsn {
		t.Fatalf("DatabaseURLFromEnv() = %q, %v; want the variable verbatim", got, err)
	}
}

// INFRA-5: the password comes from a file, and characters that are special in
// a URL (a base64 password routinely has / + =) survive intact. Hand-building
// "postgres://user:" + pw + "@host" would corrupt exactly these.
func TestDatabaseURLFromEnvInjectsPasswordIntoURL(t *testing.T) {
	const fixture = "s3c/r+t=?@#%:x"
	t.Setenv(EnvDatabaseURL, "postgres://moov@postgres:5432/moov?sslmode=disable")
	t.Setenv(EnvDatabasePasswordFile, writeSecret(t, fixture+"\n"))

	got, err := DatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("DatabaseURLFromEnv() error = %v", err)
	}
	if pw := pgxPassword(t, got); pw != fixture {
		t.Fatalf("pgx would send a different password (len %d, want %d)", len(pw), len(fixture))
	}
	cfg, _ := pgconn.ParseConfig(got)
	if cfg.Host != "postgres" || cfg.Port != 5432 || cfg.Database != "moov" || cfg.User != "moov" {
		t.Errorf("host/port/db/user not preserved: %s:%d/%s as %s", cfg.Host, cfg.Port, cfg.Database, cfg.User)
	}
	if cfg.TLSConfig != nil {
		t.Error("query parameters lost: sslmode=disable no longer applies")
	}
}

func TestDatabaseURLFromEnvInjectsPasswordIntoKeywordForm(t *testing.T) {
	const fixture = `it's a \ pass word`
	t.Setenv(EnvDatabaseURL, "host=postgres user=moov dbname=moov sslmode=disable")
	t.Setenv(EnvDatabasePasswordFile, writeSecret(t, fixture+"\n"))

	got, err := DatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("DatabaseURLFromEnv() error = %v", err)
	}
	if pw := pgxPassword(t, got); pw != fixture {
		t.Fatalf("pgx would send a different password (len %d, want %d)", len(pw), len(fixture))
	}
}

// The file is meant to be THE SAME file postgres reads through
// POSTGRES_PASSWORD_FILE, and the official image reads it with the shell's
// "$(< file)", which strips trailing newlines and nothing else. Both readers
// must derive the same bytes or the shared file is a login failure waiting
// for a password that happens to end in a space.
func TestDatabasePasswordFileStripsOnlyTrailingNewlines(t *testing.T) {
	t.Setenv(EnvDatabaseURL, "postgres://moov@postgres/moov")
	t.Setenv(EnvDatabasePasswordFile, writeSecret(t, " pw \n\n"))

	got, err := DatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("DatabaseURLFromEnv() error = %v", err)
	}
	if pw := pgxPassword(t, got); pw != " pw " {
		t.Fatalf("password = %q, want %q (only trailing newlines stripped)", pw, " pw ")
	}
}

// Both sources set is an error, never a precedence rule — the same stance as
// MOOV_MASTER_KEY / _FILE: whoever set both believes one of them is live.
func TestDatabasePasswordFileConflictsWithInlinePassword(t *testing.T) {
	const fixture = "from-the-file"
	path := writeSecret(t, fixture)
	for _, dsn := range []string{
		"postgres://moov:inline@postgres/moov",
		"postgres://moov:@postgres/moov",
		"host=postgres user=moov password=inline dbname=moov",
		"host=postgres password = 'x' dbname=moov",
	} {
		t.Run(dsn, func(t *testing.T) {
			t.Setenv(EnvDatabaseURL, dsn)
			t.Setenv(EnvDatabasePasswordFile, path)
			_, err := DatabaseURLFromEnv()
			if err == nil {
				t.Fatal("a DSN that already carries a password was combined with the file")
			}
			if strings.Contains(err.Error(), "inline") || strings.Contains(err.Error(), fixture) {
				t.Errorf("the error quotes a fixture: %v", err)
			}
		})
	}
}

func TestDatabasePasswordFileErrors(t *testing.T) {
	t.Run("unreadable", func(t *testing.T) {
		t.Setenv(EnvDatabaseURL, "postgres://moov@postgres/moov")
		t.Setenv(EnvDatabasePasswordFile, filepath.Join(t.TempDir(), "missing"))
		_, err := DatabaseURLFromEnv()
		if err == nil || !strings.Contains(err.Error(), EnvDatabasePasswordFile) {
			t.Fatalf("error = %v, want one naming %s", err, EnvDatabasePasswordFile)
		}
	})
	t.Run("empty", func(t *testing.T) {
		t.Setenv(EnvDatabaseURL, "postgres://moov@postgres/moov")
		t.Setenv(EnvDatabasePasswordFile, writeSecret(t, "\n"))
		if _, err := DatabaseURLFromEnv(); err == nil {
			t.Fatal("an empty password file was accepted")
		}
	})
	t.Run("URL without a user", func(t *testing.T) {
		t.Setenv(EnvDatabaseURL, "postgres://postgres/moov")
		t.Setenv(EnvDatabasePasswordFile, writeSecret(t, "pw"))
		if _, err := DatabaseURLFromEnv(); err == nil {
			t.Fatal("a password was attached to a URL with no user")
		}
	})
	t.Run("file without a URL", func(t *testing.T) {
		t.Setenv(EnvDatabaseURL, "")
		t.Setenv(EnvDatabasePasswordFile, writeSecret(t, "pw"))
		if _, err := Load(); !errors.Is(err, ErrMissingRequired) {
			t.Fatalf("Load() error = %v, want ErrMissingRequired: the URL still says where to connect", err)
		}
	})
}

// Load wires the file in, and the result is still redacted in String().
func TestLoadReadsDatabasePasswordFile(t *testing.T) {
	const fixture = "a-long-store-password"
	t.Setenv(EnvDatabaseURL, "postgres://moov@postgres:5432/moov?sslmode=disable")
	t.Setenv(EnvDatabasePasswordFile, writeSecret(t, fixture+"\n"))

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if pw := pgxPassword(t, c.DatabaseURL); pw != fixture {
		t.Fatal("Load() did not put the file's password into DatabaseURL")
	}
	if strings.Contains(c.String(), fixture) {
		t.Fatal("String() prints the database password read from the file")
	}
}
