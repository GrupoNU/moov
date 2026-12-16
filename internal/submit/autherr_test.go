package submit

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// The AUTH refusals the credential diagnosis (L2 credential lifecycle §4.3)
// must tell apart, over the wire. RFC 4954 §6: 535 5.7.8 is "authentication
// credentials invalid" — the verdict — while 454 4.7.0 is "temporary
// authentication failure", which Postfix answers when its Dovecot SASL
// backend is unreachable. A network failure is neither: the server said
// nothing about the credential.
func TestAuthRefusalsAreClassified(t *testing.T) {
	cases := []struct {
		reply       string
		rejected    bool
		unavailable bool
	}{
		{"535 5.7.8 Error: authentication failed: UGFzc3dvcmQ6", true, false},
		{"454 4.7.0 Temporary authentication failure", false, true},
		{"421 4.7.0 fake.test closing connection", false, true},
		// 534 and 538 name a mechanism or transport problem, not the password.
		{"538 5.7.11 Encryption required for requested authentication mechanism", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.reply[:3], func(t *testing.T) {
			srv := newFakeSMTPServer(t)
			srv.authReply = tc.reply
			_, err := Send(context.Background(), testConfig(srv), testEnvelope(), strings.NewReader("x\r\n"), nil)
			if err == nil {
				t.Fatal("Send succeeded with a refused AUTH")
			}
			if got := IsAuthRejected(err); got != tc.rejected {
				t.Errorf("IsAuthRejected = %v, want %v (%v)", got, tc.rejected, err)
			}
			if got := IsAuthUnavailable(err); got != tc.unavailable {
				t.Errorf("IsAuthUnavailable = %v, want %v (%v)", got, tc.unavailable, err)
			}
		})
	}
}

// A 535 outside the AUTH phase is not about the credential, and a network
// error during AUTH (code 0) is a network error, not a refusal.
func TestAuthClassificationIsPhaseBound(t *testing.T) {
	if IsAuthRejected(&Error{Phase: PhaseMail, Code: 535, Err: fmt.Errorf("x")}) {
		t.Error("a 535 to MAIL FROM classified as a credential rejection")
	}
	netErr := &Error{Phase: PhaseAuth, Err: fmt.Errorf("read tcp: connection reset by peer")}
	if IsAuthRejected(netErr) || IsAuthUnavailable(netErr) {
		t.Error("a network error during AUTH classified as an AUTH refusal")
	}
}
