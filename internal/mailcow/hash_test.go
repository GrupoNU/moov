package mailcow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// appPasswordWithHash decodes a row carrying the given hash, the only way a
// hash can enter an AppPassword.
func appPasswordWithHash(t *testing.T, hash string) AppPassword {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": 7, "name": "phone", "mailbox": "user@example.com", "password": hash})
	if err != nil {
		t.Fatal(err)
	}
	var ap AppPassword
	if err := json.Unmarshal(raw, &ap); err != nil {
		t.Fatalf("decoding the row: %v", err)
	}
	return ap
}

func bcryptOf(t *testing.T, secret string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

// TestAppPasswordMatches: the stored secret identifies its own app password
// among a mailbox's, by Mailcow's hash. Mailcow writes "{BLF-CRYPT}$2y$..."
// (PHP's password_hash); "$2y$" and Go's "$2a$" are the same algorithm.
func TestAppPasswordMatches(t *testing.T) {
	const secret = "TEST-app-password-0123456789-abcdef" // secret-guard:allow — test fixture
	hash := bcryptOf(t, secret)
	phpStyle := "{BLF-CRYPT}$2y$" + strings.TrimPrefix(hash, "$2a$")

	cases := []struct {
		name                 string
		hash, candidate      string
		wantMatch, wantKnown bool
	}{
		{"mailcow's own form matches", phpStyle, secret, true, true},
		{"a bare bcrypt hash matches", hash, secret, true, true},
		{"the wrong secret is a definite no", phpStyle, "TEST-another-secret", false, true},
		{"another scheme is unknown, not a no", "{SSHA256}c29tZXRoaW5n", secret, false, false},
		{"no hash at all is unknown", "", secret, false, false},
		{"a malformed hash is unknown", "{BLF-CRYPT}$2y$garbage", secret, false, false},
		{"an unterminated scheme is unknown", "{BLF-CRYPT", secret, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matched, known := appPasswordWithHash(t, tc.hash).Matches(tc.candidate)
			if matched != tc.wantMatch || known != tc.wantKnown {
				t.Errorf("Matches = (%t, %t), want (%t, %t)", matched, known, tc.wantMatch, tc.wantKnown)
			}
		})
	}
}

// TestAppPasswordHashNeverLeaves: the hash is compared and dropped. It must
// not be reachable by formatting or re-encoding the row, which is how it would
// end up in a log line or a report.
func TestAppPasswordHashNeverLeaves(t *testing.T) {
	const marker = "TESTHASHMARKER"
	ap := appPasswordWithHash(t, "{BLF-CRYPT}$2y$10$"+marker)

	encoded, err := json.Marshal(ap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), marker) {
		t.Errorf("the hash survives re-encoding: %s", encoded)
	}
	for _, verb := range []string{"%v", "%+v", "%s", "%#v"} {
		if out := fmt.Sprintf(verb, ap); strings.Contains(out, marker) {
			t.Errorf("the hash appears under %s: %s", verb, out)
		}
		if out := fmt.Sprintf(verb, []AppPassword{ap}); strings.Contains(out, marker) {
			t.Errorf("the hash appears under %s in a slice: %s", verb, out)
		}
	}
}
