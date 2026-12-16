package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Environment variables that describe the store connection.
const (
	// EnvDatabaseURL is the PostgreSQL connection string, in URL form
	// (postgres://user@host/db?…) or keyword form (host=… user=…).
	EnvDatabaseURL = "MOOV_DATABASE_URL"

	// EnvDatabasePasswordFile points at a file holding ONLY the password,
	// which is inserted into EnvDatabaseURL (security audit 2026-12-15,
	// INFRA-5: no secret in the environment).
	//
	// A password file rather than a MOOV_DATABASE_URL_FILE, deliberately: the
	// official postgres image reads its own password from a file
	// (POSTGRES_PASSWORD_FILE), so with this variable the operator creates
	// ONE secret and mounts it into both containers. A URL file would make the
	// operator write the same password twice, in two formats, one of them
	// URL-escaped — two copies that drift, and a base64 password with / + =
	// that breaks the URL nobody escaped. The URL itself (host, user,
	// database, sslmode) is not a secret and stays an ordinary variable.
	//
	// #nosec G101 -- the NAME of an environment variable, not a credential.
	EnvDatabasePasswordFile = "MOOV_DATABASE_PASSWORD_FILE"
)

// keywordPassword matches a password key in a keyword/value DSN, with the
// optional whitespace around '=' libpq allows.
var keywordPassword = regexp.MustCompile(`(^|\s)password\s*=`)

// DatabaseURLFromEnv returns the store's connection string: MOOV_DATABASE_URL,
// with the password from MOOV_DATABASE_PASSWORD_FILE inserted when that is set.
//
// Shared by moovd and moovctl, which run in the same container with the same
// environment (`docker compose exec moovd moovctl …`), so they cannot disagree
// about where the store is or how to log in to it.
//
// An empty MOOV_DATABASE_URL is returned as "" with no error: whether the URL
// is required is the caller's decision (Config.Validate makes it one). Errors
// never quote the password or the file's contents.
func DatabaseURLFromEnv() (string, error) {
	dsn := os.Getenv(EnvDatabaseURL)
	path := strings.TrimSpace(os.Getenv(EnvDatabasePasswordFile))
	if path == "" || dsn == "" {
		return dsn, nil
	}

	raw, err := os.ReadFile(path) // #nosec G304 G703 -- operator-supplied configuration path, which is the point of the variable.
	if err != nil {
		return "", fmt.Errorf("%s: %w", EnvDatabasePasswordFile, err)
	}
	// Trailing newlines only, nothing else: the same file is POSTGRES_PASSWORD_FILE,
	// which the postgres image reads with the shell's "$(< file)" — that strips
	// trailing newlines and keeps every other byte. Trimming more here (spaces,
	// a leading newline) would make the two readers derive different passwords
	// from one file.
	password := strings.TrimRight(string(raw), "\n")
	if password == "" {
		return "", fmt.Errorf("%s: the file %s is empty", EnvDatabasePasswordFile, path)
	}

	if strings.Contains(dsn, "://") {
		return withURLPassword(dsn, password)
	}
	return withKeywordPassword(dsn, password)
}

// errBothPasswords is the "set exactly one" rule of every *_FILE variable:
// an operator who set both believes one of them is the live one, and picking
// for them leaves that belief intact until it matters.
var errBothPasswords = fmt.Errorf(
	"%s already carries a password and %s is set; set exactly one", EnvDatabaseURL, EnvDatabasePasswordFile)

func withURLPassword(dsn, password string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		// url.Parse errors quote the input, which may hold a password: report
		// the failure without them.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return "", fmt.Errorf("%s: not a valid URL: %w", EnvDatabaseURL, err)
	}
	if u.User == nil || u.User.Username() == "" {
		return "", fmt.Errorf("%s: %s is set but the URL names no user (postgres://USER@host/db)",
			EnvDatabaseURL, EnvDatabasePasswordFile)
	}
	if _, has := u.User.Password(); has {
		return "", errBothPasswords
	}
	// url.UserPassword escapes whatever the password holds; pgx unescapes it.
	u.User = url.UserPassword(u.User.Username(), password)
	return u.String(), nil
}

func withKeywordPassword(dsn, password string) (string, error) {
	if keywordPassword.MatchString(dsn) {
		return "", errBothPasswords
	}
	// libpq keyword syntax: a single-quoted value in which \ and ' are
	// backslash-escaped. Quoting always is simpler than deciding when to.
	quoted := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(password)
	return strings.TrimRight(dsn, " \t") + " password='" + quoted + "'", nil
}
