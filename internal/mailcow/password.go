package mailcow

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"
)

// GeneratedPasswordLength is the minimum length of a generated app password
// in characters.
//
// 32 characters of the alphabets below is ~165 bits of entropy. That is far more
// than a password policy requires, and the reason is that this credential is
// never typed by a human and never remembered: its only cost is bytes, and the
// only thing that could ever attack it is an offline crack of the hash Mailcow
// stores. There is no reason to be modest.
const GeneratedPasswordLength = 32

// maxGeneratedPasswordLength bounds what a policy can ask for. Mailcow's own
// form allows any length >= 3; a policy asking for more than this is a
// misconfiguration Moov reports instead of obeying.
const maxGeneratedPasswordLength = 256

// The character classes of a generated password, one per rule of Mailcow's
// password_check (functions.inc.php): lowerupper needs a lower AND an upper
// case letter, numbers a digit, special_chars anything outside [a-zA-Z0-9].
//
// Absent on purpose: quotes and backslashes (IMAP literals and shell quoting),
// whitespace, and the visually ambiguous 0/O and 1/l/I - not because a machine
// confuses them, but because a human reading one out of a log during an
// incident does. The specials are the two that are inert in IMAP atoms, SASL
// PLAIN, a shell word and a URL: '-' and '_'.
const (
	lowerChars   = "abcdefghijkmnopqrstuvwxyz"
	upperChars   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	digitChars   = "23456789"
	specialChars = "-_"

	passwordAlphabet = lowerChars + upperChars + digitChars + specialChars
)

// PasswordPolicy is Mailcow's password complexity policy, as
// GET /api/v1/get/passwordpolicy reports it. Mailcow applies it to app
// passwords as well as mailbox passwords (app_passwd 'add' calls
// password_check).
type PasswordPolicy struct {
	Length       int
	Chars        bool
	LowerUpper   bool
	Numbers      bool
	SpecialChars bool
}

// UnmarshalJSON accepts the string-typed numbers Mailcow stores in Redis.
func (p *PasswordPolicy) UnmarshalJSON(b []byte) error {
	var raw struct {
		Length       flexInt `json:"length"`
		Chars        flexInt `json:"chars"`
		LowerUpper   flexInt `json:"lowerupper"`
		Numbers      flexInt `json:"numbers"`
		SpecialChars flexInt `json:"special_chars"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = PasswordPolicy{
		Length:       int(raw.Length),
		Chars:        raw.Chars != 0,
		LowerUpper:   raw.LowerUpper != 0,
		Numbers:      raw.Numbers != 0,
		SpecialChars: raw.SpecialChars != 0,
	}
	return nil
}

// Satisfies reports whether a password passes the policy, by the same tests
// password_check applies.
func (p PasswordPolicy) Satisfies(password string) bool {
	if len(password) < p.Length {
		return false
	}
	hasLower := strings.ContainsAny(password, "abcdefghijklmnopqrstuvwxyz")
	hasUpper := strings.ContainsAny(password, "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	hasDigit := strings.ContainsAny(password, "0123456789")
	hasSpecial := strings.IndexFunc(password, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}) >= 0
	switch {
	case p.Chars && !hasLower && !hasUpper:
		return false
	case p.LowerUpper && (!hasLower || !hasUpper):
		return false
	case p.Numbers && !hasDigit:
		return false
	case p.SpecialChars && !hasSpecial:
		return false
	}
	return true
}

// GetPasswordPolicy reads the installation's password policy.
//
// An installation that never saved a policy answers an object with empty
// fields, which decodes to the zero policy - "anything goes" - and that is
// correct. A generated password satisfies every rule regardless (see
// GeneratePasswordFor), so the only field that changes the outcome is Length.
func (c *Client) GetPasswordPolicy(ctx context.Context) (PasswordPolicy, error) {
	body, err := c.do(ctx, http.MethodGet, "/get/passwordpolicy", nil)
	if err != nil {
		return PasswordPolicy{}, err
	}
	var p PasswordPolicy
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("[]")) {
		return p, nil
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return PasswordPolicy{}, fmt.Errorf("%w: decoding password policy: %w", ErrUnexpectedResponse, err)
	}
	return p, nil
}

// GeneratePassword returns a new app password from the system CSPRNG that
// satisfies every rule Mailcow's policy can impose, at the default length.
//
// The plaintext is returned to the caller and exists nowhere else: Mailcow
// stores only a hash of it, and Moov stores only the AES-256-GCM sealed form.
// Losing it means re-provisioning, which is the correct trade.
func GeneratePassword() (string, error) { return GeneratePasswordFor(PasswordPolicy{}) }

// GeneratePasswordFor returns a new app password that satisfies policy.
//
// # Policy-proof by construction
//
// The password always contains at least one lower-case letter, one upper-case
// letter, one digit and one special character, whatever the policy says. The
// previous generator drew 32 characters from letters and digits only: with
// special_chars on, EVERY mint failed with password_complexity, and with
// numbers on, about one mint in 127 failed ((49/57)^32), which is the kind of
// intermittent failure nobody diagnoses. Guaranteeing every class makes the
// policy's switches irrelevant; only its length is read, and the password is
// never shorter than GeneratedPasswordLength.
//
// The guaranteed characters are placed at random positions (a Fisher-Yates
// shuffle from the CSPRNG), so the structure costs no entropy worth naming.
func GeneratePasswordFor(policy PasswordPolicy) (string, error) {
	length := GeneratedPasswordLength
	if policy.Length > length {
		length = policy.Length
	}
	if length > maxGeneratedPasswordLength {
		return "", fmt.Errorf("%w: Mailcow's password policy asks for %d characters; Moov generates at most %d",
			ErrInvalidConfig, policy.Length, maxGeneratedPasswordLength)
	}

	out := make([]byte, 0, length)
	for _, class := range []string{lowerChars, upperChars, digitChars, specialChars} {
		c, err := randomChar(class)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	for len(out) < length {
		c, err := randomChar(passwordAlphabet)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	for i := len(out) - 1; i > 0; i-- {
		j, err := randomIndex(i + 1)
		if err != nil {
			return "", err
		}
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

func randomChar(alphabet string) (byte, error) {
	i, err := randomIndex(len(alphabet))
	if err != nil {
		return 0, err
	}
	return alphabet[i], nil
}

// randomIndex draws uniformly from [0, n). rand.Int rather than a byte
// modulo: modulo bias is small here but free to avoid, and "we did the
// unbiased thing" is the only answer worth having in a public security
// review.
func randomIndex(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, fmt.Errorf("mailcow: generating app password: %w", err)
	}
	return int(v.Int64()), nil
}
