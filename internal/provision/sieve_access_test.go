package provision

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/GrupoNU/moov/internal/sieve"
)

// The -app-password (pilot) path registers a credential an operator created
// by hand in the Mailcow UI. It used to be proven by an IMAP LOGIN only, so a
// credential created without sieve_access was accepted, stored, synced mail
// perfectly — and failed every Settings → Filters / Forwarding / Vacation
// call with serverFail for as long as it lived. In production that was 12 of
// 14 accounts. These tests pin that the hole is closed at registration time,
// while the operator is still at the terminal.

// fakeSieveValidator records the ManageSieve configs it was asked to prove.
type fakeSieveValidator struct {
	mu    sync.Mutex
	calls []sieve.Config
	err   error
}

func (f *fakeSieveValidator) ValidateSieve(_ context.Context, cfg sieve.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cfg)
	return f.err
}

func TestProvisionDirectModeProvesSieveAccess(t *testing.T) {
	h := newHarness(t)
	sv := &fakeSieveValidator{}
	h.p.WithSieveValidator(sv)
	const appPassword = "OPERATOR-SUPPLIED-APP-PASSWORD-42" // secret-guard:allow — test fixture

	if _, err := h.p.Provision(context.Background(), Request{
		Email: "user@example.com", AppPassword: appPassword,
	}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(sv.calls) != 1 {
		t.Fatalf("ManageSieve validations = %d, want exactly 1", len(sv.calls))
	}
	got := sv.calls[0]
	if got.Username != "user@example.com" || got.Password != appPassword {
		t.Error("the ManageSieve proof did not use the supplied app password for the mailbox")
	}
	if got.Host != "dovecot" || got.Port != sieve.DefaultPort {
		t.Errorf("ManageSieve endpoint = %s:%d, want dovecot:%d (the IMAP host, RFC 5804 port)",
			got.Host, got.Port, sieve.DefaultPort)
	}
	if got.TLSServerName != "mail.example.com" {
		t.Errorf("TLSServerName = %q, want the IMAP certificate name", got.TLSServerName)
	}
}

func TestProvisionDirectModeRefusesAnAppPasswordWithoutSieve(t *testing.T) {
	h := newHarness(t)
	h.p.WithSieveValidator(&fakeSieveValidator{err: ErrSieveAccessMissing})

	_, err := h.p.Provision(context.Background(), Request{
		Email: "user@example.com", AppPassword: "IMAP-ONLY-APP-PASSWORD", // secret-guard:allow — test fixture
	})
	if !errors.Is(err, ErrSieveAccessMissing) {
		t.Fatalf("got %v, want ErrSieveAccessMissing", err)
	}
	// The message must tell the operator what to do, in Mailcow's own terms.
	if !strings.Contains(err.Error(), "Sieve") {
		t.Errorf("error %q does not name the missing protocol", err)
	}
	assertNoCredentialStored(t, h, "a credential without Sieve access reached the store")
}

func TestProvisionDirectModeFailsLoudlyWhenSieveIsUnreachable(t *testing.T) {
	h := newHarness(t)
	h.p.WithSieveValidator(&fakeSieveValidator{err: errors.New("dial tcp: connection refused")})

	_, err := h.p.Provision(context.Background(), Request{
		Email: "user@example.com", AppPassword: "SOME-APP-PASSWORD", // secret-guard:allow — test fixture
	})
	if err == nil {
		t.Fatal("registration succeeded without proving ManageSieve")
	}
	if errors.Is(err, ErrSieveAccessMissing) {
		t.Error("a transport failure was reported as a missing permission")
	}
	assertNoCredentialStored(t, h, "an unproven credential reached the store")
}

// assertNoCredentialStored: no secret was written, and the pending account
// row the attempt created was removed again.
func assertNoCredentialStored(t *testing.T, h *harness, msg string) {
	t.Helper()
	for _, w := range h.store.writes {
		if w.Method == "SwapCredential" {
			t.Error(msg)
		}
	}
	if len(h.store.accounts) != 0 {
		t.Errorf("%s: an account row was left behind", msg)
	}
}

// A minted credential is proven against ManageSieve too. It used to be
// trusted "by construction" - and on a Mailcow where the mailbox's switches
// limit app passwords, or where the create silently dropped a protocol, that
// trust produced an account that synced mail and failed every Filters call.
func TestProvisionMintedModeProvesSieveWithTheMintedSecret(t *testing.T) {
	h := newHarness(t)
	sv := &fakeSieveValidator{}
	h.p.WithSieveValidator(sv)

	if _, err := h.p.Provision(context.Background(), Request{
		Email: "user@example.com", Password: userPassword,
	}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(sv.calls) != 1 {
		t.Fatalf("minted mode probed ManageSieve %d times, want 1", len(sv.calls))
	}
	if sv.calls[0].Password != h.api.lastCreated(t).Password {
		t.Error("the ManageSieve proof did not use the minted app password")
	}
	if sv.calls[0].Password == userPassword {
		t.Error("the ManageSieve proof used the user's own password")
	}
}

// --- the production validator ------------------------------------------------

type stubSieveClient struct {
	sieve.Client
	connectErr error
	closes     int
}

func (s *stubSieveClient) Connect(context.Context, sieve.Config) error { return s.connectErr }
func (s *stubSieveClient) Close() error                                { s.closes++; return nil }

func TestSieveValidatorClassifiesTheRefusal(t *testing.T) {
	for _, tc := range []struct {
		name        string
		connectErr  error
		wantMissing bool
		wantErr     bool
	}{
		{"accepted", nil, false, false},
		{"auth refused", fmt.Errorf("sieve: %w for u@example.com", sieve.ErrAuthFailed), true, true},
		{"no STARTTLS", sieve.ErrNoSTARTTLS, false, true},
		{"transport", errors.New("dial tcp: connection refused"), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubSieveClient{connectErr: tc.connectErr}
			v := &sieveValidator{
				log:  slog.New(slog.DiscardHandler),
				dial: func(*slog.Logger) sieve.Client { return stub },
			}
			err := v.ValidateSieve(context.Background(), sieve.Config{Host: "dovecot"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if errors.Is(err, ErrSieveAccessMissing) != tc.wantMissing {
				t.Errorf("errors.Is(err, ErrSieveAccessMissing) = %v, want %v", !tc.wantMissing, tc.wantMissing)
			}
			if tc.connectErr == nil && stub.closes != 1 {
				t.Error("a successful probe did not close its connection")
			}
		})
	}
}
