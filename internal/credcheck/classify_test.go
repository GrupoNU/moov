package credcheck_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/sieve"
	"github.com/GrupoNU/moov/internal/submit"
)

// One classifier for the three protocols (L2 credential lifecycle §4.3). The
// protocol packages each name their own verdict; this is the single place
// that says which of those is "Mailcow refused the stored credential", which
// is "the server could not decide", and which is a network problem that says
// nothing about the credential at all. Errors arrive wrapped the way the
// daemon's dialers wrap them, so the test wraps them too.
func TestClassifyDistinguishesAuthFromNetwork(t *testing.T) {
	wrap := func(err error) error { return fmt.Errorf("connecting account 7: %w", err) }
	cases := []struct {
		name string
		err  error
		want credcheck.Class
	}{
		{"nil", nil, credcheck.ClassNone},

		{"imap rejection", wrap(fmt.Errorf("imap: login failed for x: %w: NO AUTHENTICATIONFAILED", imap.ErrAuthRejected)), credcheck.ClassRejected},
		{"imap tempfail", wrap(fmt.Errorf("imap: login failed for x: %w: NO UNAVAILABLE", imap.ErrAuthUnavailable)), credcheck.ClassUnavailable},
		{"imap network", wrap(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}), credcheck.ClassNone},

		{"sieve rejection", wrap(fmt.Errorf("sieve: %w for x", sieve.ErrAuthFailed)), credcheck.ClassRejected},
		{"sieve TRYLATER", wrap(fmt.Errorf("sieve: %w for x: %w", sieve.ErrAuthUnavailable, &sieve.ServerError{Code: "TRYLATER"})), credcheck.ClassUnavailable},
		{"sieve network", wrap(io.ErrUnexpectedEOF), credcheck.ClassNone},

		{"smtp 535", wrap(&submit.Error{Phase: submit.PhaseAuth, Code: 535, Msg: "5.7.8 Error: authentication failed"}), credcheck.ClassRejected},
		{"smtp 454", wrap(&submit.Error{Phase: submit.PhaseAuth, Code: 454, Msg: "4.7.0 Temporary authentication failure"}), credcheck.ClassUnavailable},
		{"smtp network during auth", wrap(&submit.Error{Phase: submit.PhaseAuth, Err: io.ErrUnexpectedEOF}), credcheck.ClassNone},
		{"smtp 550 to RCPT", wrap(&submit.Error{Phase: submit.PhaseRcpt, Code: 550}), credcheck.ClassNone},

		{"context canceled", wrap(context.Canceled), credcheck.ClassNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := credcheck.Classify(tc.err); got != tc.want {
				t.Fatalf("Classify(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
