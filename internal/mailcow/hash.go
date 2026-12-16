package mailcow

import (
	"errors"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// bcryptMaxInput is the number of password bytes bcrypt reads. PHP's
// password_hash, which Mailcow hashes with, silently truncates there; a
// comparison has to do the same or a longer secret could never match.
const bcryptMaxInput = 72

// Matches reports whether plaintext is THIS app password's secret, by
// verifying it against the hash Mailcow returned with the row.
//
// It answers the question the registry cannot answer for a credential a person
// created: which of the mailbox's app passwords is the one Moov holds. On the
// pilot a mailbox had two, and the in-use one was almost deleted as "unused";
// with this, the one in use is identified, not guessed.
//
// verifiable is false when the row carried no hash or one in a scheme this
// client does not verify. Mailcow's default is BLF-CRYPT (bcrypt), which is
// the only scheme handled: an installation that changed MAILCOW_PASS_SCHEME
// gets "unknown", never a wrong answer. A false match with verifiable true is
// a definite "not this one".
//
// The hash never leaves this package. It is compared and dropped.
func (a AppPassword) Matches(plaintext string) (matched, verifiable bool) {
	if a.hash == nil {
		return false, false
	}
	hash := *a.hash
	if strings.HasPrefix(hash, "{") {
		end := strings.IndexByte(hash, '}')
		if end < 0 {
			return false, false
		}
		if scheme := strings.ToUpper(hash[1:end]); scheme != "BLF-CRYPT" {
			return false, false
		}
		hash = hash[end+1:]
	}
	if !strings.HasPrefix(hash, "$2") {
		return false, false
	}
	secret := []byte(plaintext)
	if len(secret) > bcryptMaxInput {
		secret = secret[:bcryptMaxInput]
	}
	err := bcrypt.CompareHashAndPassword([]byte(hash), secret)
	switch {
	case err == nil:
		return true, true
	case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
		return false, true
	default:
		// A malformed hash, an unsupported bcrypt version: not an answer.
		return false, false
	}
}
