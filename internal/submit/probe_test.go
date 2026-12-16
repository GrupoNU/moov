package submit

import (
	"context"
	"strings"
	"testing"
)

// TestProbeAuthenticatesAndSendsNothing: the SMTP proof of a freshly minted
// credential is a login and nothing else - no envelope, no message.
func TestProbeAuthenticatesAndSendsNothing(t *testing.T) {
	srv := newFakeSMTPServer(t)

	if err := Probe(context.Background(), testConfig(srv)); err != nil {
		t.Fatalf("Probe: %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	var sawAuth bool
	for _, c := range srv.commands {
		verb := strings.ToUpper(strings.Fields(c + " ")[0])
		switch verb {
		case "AUTH":
			sawAuth = true
		case "MAIL", "RCPT", "DATA":
			t.Errorf("the probe started a mail transaction: %q", c)
		}
	}
	if !sawAuth {
		t.Errorf("the probe never authenticated; transcript: %v", srv.commands)
	}
	if len(srv.data) != 0 {
		t.Error("the probe sent a message")
	}
}

// TestProbeTellsARefusalFromAnOutage is what keeps a Mailcow maintenance
// window from reading as "this credential lacks SMTP": only a permanent 5yz at
// AUTH is a refusal. A 4yz (the authentication backend is down) is not.
func TestProbeTellsARefusalFromAnOutage(t *testing.T) {
	cases := []struct {
		name, reply string
		refused     bool
	}{
		{"535 is the credential being refused", "535 5.7.8 Error: authentication failed", true},
		{"454 is the backend being unavailable", "454 4.7.0 Temporary authentication failure", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newFakeSMTPServer(t)
			srv.authReply = tc.reply

			err := Probe(context.Background(), testConfig(srv))
			if err == nil {
				t.Fatal("Probe succeeded against a server that refused AUTH")
			}
			if got := IsAuthRefused(err); got != tc.refused {
				t.Errorf("IsAuthRefused = %t, want %t (%v)", got, tc.refused, err)
			}
		})
	}

	// A server that is not there says nothing about the credential either.
	if err := Probe(context.Background(), Config{Host: "127.0.0.1", Port: 1, Username: "u", Password: "p", DisableTLS: true}); err == nil || IsAuthRefused(err) {
		t.Errorf("an unreachable server: got %v, want a non-refusal error", err)
	}
	// And a probe without a credential is a programming error, not a pass.
	if err := Probe(context.Background(), Config{Host: "127.0.0.1", Port: 1}); err == nil {
		t.Error("Probe accepted an empty credential")
	}
}
