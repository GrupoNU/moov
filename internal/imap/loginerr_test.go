package imap

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	goimap "github.com/emersion/go-imap/v2"
)

// A refused LOGIN is classified once, here, so the credential diagnosis
// (L2 credential lifecycle §4.3) can tell a verdict on the stored credential
// from a server that could not decide (review R7). Dovecot answers a passdb
// it could not consult with [UNAVAILABLE] "Temporary authentication failure";
// that must never read as a rejected password.
func TestLoginErrorClassification(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		rejected    bool
		unavailable bool
	}{
		{"AUTHENTICATIONFAILED is a rejection",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeAuthenticationFailed, Text: "Authentication failed."},
			true, false},
		{"AUTHORIZATIONFAILED is a rejection",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeAuthorizationFailed, Text: "Authorization failed"},
			true, false},
		{"EXPIRED is a rejection",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeExpired, Text: "Password expired"},
			true, false},
		{"a NO without a code is a rejection (pre-RFC 5530 servers)",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Text: "Login failed"},
			true, false},
		{"UNAVAILABLE is transient",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeUnavailable, Text: "Temporary authentication failure. [host:1]"},
			false, true},
		{"SERVERBUG is transient",
			&goimap.Error{Type: goimap.StatusResponseTypeNo, Code: goimap.ResponseCodeServerBug, Text: "Internal error"},
			false, true},
		{"BYE is transient",
			&goimap.Error{Type: goimap.StatusResponseTypeBye, Text: "Server shutting down"},
			false, true},
		{"a network error is neither",
			fmt.Errorf("read: %w", io.ErrUnexpectedEOF),
			false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := loginError(tc.err)
			if r := errors.Is(got, ErrAuthRejected); r != tc.rejected {
				t.Errorf("errors.Is(ErrAuthRejected) = %v, want %v (%v)", r, tc.rejected, got)
			}
			if u := errors.Is(got, ErrAuthUnavailable); u != tc.unavailable {
				t.Errorf("errors.Is(ErrAuthUnavailable) = %v, want %v (%v)", u, tc.unavailable, got)
			}
			// The redaction rule of redactErr still holds: the server's text
			// never reaches the error.
			var ge *goimap.Error
			if errors.As(tc.err, &ge) && ge.Text != "" && strings.Contains(got.Error(), ge.Text) {
				t.Errorf("the classified error carries the server's text: %v", got)
			}
			if !errors.As(tc.err, &ge) && !errors.Is(got, io.ErrUnexpectedEOF) {
				t.Errorf("a transport error lost its chain: %v", got)
			}
		})
	}
}
