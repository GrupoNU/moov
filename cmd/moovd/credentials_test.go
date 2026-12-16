package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/metrics"
	"github.com/GrupoNU/moov/internal/store"
	"github.com/GrupoNU/moov/internal/submit"
)

// --- doubles ----------------------------------------------------------------

type hubAccounts struct {
	mu   sync.Mutex
	acct store.Account
}

func (h *hubAccounts) GetAccount(_ context.Context, id int64) (store.Account, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != h.acct.ID {
		return store.Account{}, store.ErrNotFound
	}
	return h.acct, nil
}

func (h *hubAccounts) ListAccounts(context.Context) ([]store.Account, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return []store.Account{h.acct}, nil
}

func (h *hubAccounts) SetAccountCredentialState(_ context.Context, _ int64, s store.CredentialState) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.acct.CredentialState = s
	return nil
}

func (h *hubAccounts) state() store.CredentialState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.acct.CredentialState
}

// hubMailcow answers like a Mailcow on which the registered app password
// (id 41) was deleted by an administrator.
type hubMailcow struct{ email string }

func (hubMailcow) ValidateKey(context.Context) error { return nil }
func (m hubMailcow) GetMailbox(context.Context, string) (mailcow.Mailbox, error) {
	return mailcow.Mailbox{Username: m.email, Active: 1}, nil
}

func (m hubMailcow) ListAppPasswords(context.Context, string) ([]mailcow.AppPassword, error) {
	return []mailcow.AppPassword{{ID: 7, Mailbox: m.email, Active: 1, IMAPAccess: 1}}, nil
}

type recordingRevoker struct {
	mu  sync.Mutex
	ids []int64
}

func (r *recordingRevoker) RevokeAccount(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	return nil
}

func (r *recordingRevoker) revoked() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.ids)
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newBoundHub(t *testing.T, accts *hubAccounts, rev credcheck.SessionRevoker, m *metrics.Metrics) *credentialHub {
	t.Helper()
	hub := newCredentialHub(context.Background(), quietLogger(), m)
	id := int64(41)
	accts.acct.MailcowAppPasswordID = &id
	if err := hub.bindWith(accts, accountRegistry{accounts: accts}, hubMailcow{email: accts.acct.Email}, rev, time.Minute); err != nil {
		t.Fatalf("bindWith: %v", err)
	}
	return hub
}

// --- tests ------------------------------------------------------------------

// The daemon seam, end to end: a refused IMAP login reported by the dialer
// becomes a diagnosis; the deleted id is recorded as revoked; the account's
// sessions end through the revoker the hub was bound with; the next dial is
// refused by the Gate WITHOUT touching the network; and the result is
// counted. Each half of this is tested in internal/credcheck against
// doubles — this is the test that fails if the one line joining them in
// cmd/moovd is lost.
func TestRefusedLoginRevokesThroughTheHub(t *testing.T) {
	accts := &hubAccounts{acct: store.Account{
		ID: 9, Email: "moov-test@example.test", State: store.AccountActive,
		CredentialState: store.CredentialActive, IMAPHost: "127.0.0.1", IMAPPort: 1,
	}}
	rev := &recordingRevoker{}
	m := metrics.New()
	hub := newBoundHub(t, accts, rev, m)

	hub.report(9, credcheck.ProtocolIMAP, fmt.Errorf("connecting account 9: %w", imap.ErrAuthRejected))
	hub.wait()

	if got := accts.state(); got != store.CredentialRevoked {
		t.Fatalf("credential_state = %q, want revoked", got)
	}
	if got := rev.revoked(); len(got) != 1 || got[0] != 9 {
		t.Fatalf("revoked sessions of %v, want [9]", got)
	}

	dialer, _ := testDialer(t)
	dialer.cred = hub
	_, err := dialer.connect(context.Background(), accts.acct, 1)
	if !errors.Is(err, credcheck.ErrCredentialUnusable) {
		t.Fatalf("connect after revocation = %v, want ErrCredentialUnusable (and no dial)", err)
	}

	var b strings.Builder
	if err := m.Registry().Write(&b); err != nil {
		t.Fatalf("metrics: %v", err)
	}
	if !strings.Contains(b.String(), `moov_credential_check_total{result="revoked"} 1`) {
		t.Errorf("the diagnosis was not counted:\n%s", b.String())
	}
}

// The outbox and ManageSieve go through the same Gate.
func TestGateCoversSMTPAndSieve(t *testing.T) {
	accts := &hubAccounts{acct: store.Account{
		ID: 9, Email: "moov-test@example.test", State: store.AccountActive,
		CredentialState: credcheck.StateMailboxInactive,
	}}
	hub := newCredentialHub(context.Background(), quietLogger(), nil)
	hub.mu.Lock()
	hub.gate.Accounts = accts
	hub.mu.Unlock()

	dialer, _ := testDialer(t)
	dialer.cred = hub

	tr := &smtpTransport{dialer: dialer, logger: quietLogger()}
	if _, err := tr.Send(context.Background(), accts.acct, submit.Envelope{}, strings.NewReader(""), nil); !errors.Is(err, credcheck.ErrCredentialUnusable) {
		t.Errorf("SMTP send for a disabled mailbox = %v, want ErrCredentialUnusable", err)
	}
	sd := &sieveDialer{inner: dialer, logger: quietLogger()}
	if _, err := sd.connect(context.Background(), accts.acct); !errors.Is(err, credcheck.ErrCredentialUnusable) {
		t.Errorf("ManageSieve connect for a disabled mailbox = %v, want ErrCredentialUnusable", err)
	}
}

// Without a Mailcow key the hub still gates, and a rejection is logged but
// never diagnosed (there is nothing to ask).
func TestUnboundHubOnlyGates(t *testing.T) {
	hub := newCredentialHub(context.Background(), quietLogger(), nil)
	hub.report(1, credcheck.ProtocolIMAP, imap.ErrAuthRejected) // must not panic
	hub.wait()
	if err := hub.check(context.Background(), 1, credcheck.ProtocolIMAP); err != nil {
		t.Fatalf("a hub with no store refused: %v", err)
	}
	var nilHub *credentialHub
	if err := nilHub.check(context.Background(), 1, credcheck.ProtocolIMAP); err != nil {
		t.Fatalf("nil hub refused: %v", err)
	}
	nilHub.report(1, credcheck.ProtocolIMAP, imap.ErrAuthRejected)
	nilHub.wait()
}

// The interim registry derives the scopes from the account's state
// (decision A-2): a read-only account's credential carries no SMTP, so its
// absence is not "needs-scope".
func TestAccountRegistryDerivesScopes(t *testing.T) {
	id := int64(5)
	accts := &hubAccounts{acct: store.Account{ID: 3, MailcowAppPasswordID: &id}}
	reg := accountRegistry{accounts: accts}

	got, ok, err := reg.Registered(context.Background(), 3)
	if err != nil || !ok {
		t.Fatalf("Registered = %v, %v", ok, err)
	}
	if !slices.Equal(got.Scopes, []string{"imap", "smtp", "sieve"}) || got.Source != "moov" {
		t.Errorf("normal account: %+v", got)
	}

	accts.acct.ReadOnly = true
	accts.acct.MailcowAppPasswordID = nil
	got, _, _ = reg.Registered(context.Background(), 3)
	if !slices.Equal(got.Scopes, []string{"imap", "sieve"}) || got.Source != "operator" || got.MailcowAppPasswordID != nil {
		t.Errorf("read-only operator account: %+v", got)
	}

	if _, ok, err := reg.Registered(context.Background(), 404); ok || err != nil {
		t.Errorf("missing account: ok=%v err=%v, want no row and no error", ok, err)
	}
}

func TestCredentialStateSamples(t *testing.T) {
	samples := credentialStateSamples([]store.Account{
		{State: store.AccountActive, CredentialState: store.CredentialActive},
		{State: store.AccountActive, CredentialState: store.CredentialActive},
		{State: store.AccountActive, CredentialState: credcheck.StateNeedsScope},
		{State: store.AccountDisabled, CredentialState: store.CredentialRevoked}, // deleting: not counted
	})
	got := map[string]float64{}
	for _, s := range samples {
		got[s.Labels["state"]] = s.Value
	}
	want := map[string]float64{
		"active": 2, "pending": 0, "invalid": 0, "revoked": 0, "needs-scope": 1, "mailbox-inactive": 0,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("state %q = %v, want %v (all: %v)", k, got[k], v, got)
		}
	}
}

type fakeCredentials struct {
	rec store.CredentialRecord
	err error
}

func (f fakeCredentials) ActiveCredential(context.Context, int64) (store.CredentialRecord, error) {
	return f.rec, f.err
}

// TestCredentialRegistryReadsTheRegistry pins the seam between the credential
// registry (account_credentials) and diagnosis: the id and scopes diagnosis
// checks Mailcow against are the registry's, and "no active row" is the
// unregistered case (no error, found=false), never a failure that could be
// mistaken for a revocation.
func TestCredentialRegistryReadsTheRegistry(t *testing.T) {
	id := int64(42)
	reg := credentialRegistry{credentials: fakeCredentials{rec: store.CredentialRecord{
		MailcowAppPasswordID: &id, Scopes: []string{"imap", "sieve"}, Source: "moov",
	}}}
	got, found, err := reg.Registered(context.Background(), 7)
	if err != nil || !found {
		t.Fatalf("Registered: found=%v err=%v, want found and no error", found, err)
	}
	if got.MailcowAppPasswordID == nil || *got.MailcowAppPasswordID != 42 ||
		!slices.Equal(got.Scopes, []string{"imap", "sieve"}) || got.Source != "moov" {
		t.Fatalf("Registered = %+v, want the registry row", got)
	}

	none := credentialRegistry{credentials: fakeCredentials{err: store.ErrNotFound}}
	if _, found, err := none.Registered(context.Background(), 7); err != nil || found {
		t.Fatalf("no active credential: found=%v err=%v, want not found and no error", found, err)
	}

	boom := errors.New("db down")
	failing := credentialRegistry{credentials: fakeCredentials{err: boom}}
	if _, _, err := failing.Registered(context.Background(), 7); !errors.Is(err, boom) {
		t.Fatalf("store failure: err=%v, want it surfaced", err)
	}
}
