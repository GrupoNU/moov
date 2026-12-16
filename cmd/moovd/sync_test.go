package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/config"
	"github.com/GrupoNU/moov/internal/crypto"
	"github.com/GrupoNU/moov/internal/metrics"
	"github.com/GrupoNU/moov/internal/store"
	syncengine "github.com/GrupoNU/moov/internal/sync"
)

// testConfig is a minimal valid configuration for the wiring tests, which never
// reach a database.
func testConfig() config.Config {
	return config.Config{
		LogLevel:        "error",
		LogFormat:       "text",
		HTTPAddr:        ":0",
		DatabaseURL:     "postgres://moov@localhost/moov",
		ShutdownTimeout: time.Second,
	}
}

// TestStartSyncIsOptIn checks that the daemon starts without a database when
// the supervisor is not enabled.
//
// This is what lets `moovd` run in CI and on a freshly provisioned host that
// has no Dovecot yet. A daemon that crash-looped until every dependency existed
// would be undeployable in exactly the situations where it needs to be looked
// at.
func TestStartSyncIsOptIn(t *testing.T) {
	cfg := testConfig()
	cfg.Sync.Enabled = false
	logger := newLogger(cfg, discardFile(t))

	components, err := startSync(context.Background(), cfg, logger, nil, nil, nil)
	if err != nil {
		t.Fatalf("startSync with the supervisor disabled returned %v, want nil", err)
	}
	if components != nil {
		t.Error("startSync built components while disabled")
	}

	// close on the nil case must be safe: serve defers it unconditionally.
	components.close()
}

// TestStartSyncRequiresAKeyring is the security assertion at the daemon's
// boundary: an engine that cannot decrypt credentials must refuse to start.
//
// The failure it prevents is subtle. A daemon that started anyway would run,
// pass its health check, and report every account as a connection failure —
// which looks like a Dovecot outage and gets debugged as one, while the actual
// cause is a missing environment variable that nothing ever printed.
func TestStartSyncRequiresAKeyring(t *testing.T) {
	t.Setenv(crypto.EnvMasterKey, "")
	t.Setenv(crypto.EnvMasterKeyFile, "")

	cfg := testConfig()
	cfg.Sync.Enabled = true
	logger := newLogger(cfg, discardFile(t))

	components, err := startSync(context.Background(), cfg, logger, nil, nil, nil)
	if err == nil {
		components.close()
		t.Fatal("startSync built a sync engine with no master key")
	}
	if !strings.Contains(err.Error(), "keyring") {
		t.Errorf("startSync = %v, want an error naming the keyring", err)
	}
}

// TestRunSyncWaitsForCancellationWhenDisabled documents the shape serve()
// depends on: with no components, runSync still blocks until the signal
// arrives rather than returning immediately and looking like a crash.
func TestRunSyncWaitsForCancellationWhenDisabled(t *testing.T) {
	cfg := testConfig()
	logger := newLogger(cfg, discardFile(t))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runSync(ctx, nil, logger) }()

	select {
	case err := <-done:
		t.Fatalf("runSync returned before the context was canceled (err = %v)", err)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("runSync = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runSync did not return after cancellation")
	}
}

// testDialer builds a dialer over a fresh single-key keyring.
func testDialer(t *testing.T) (*accountDialer, *crypto.Keyring) {
	t.Helper()

	material, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	key, err := crypto.NewKey(1, material)
	if err != nil {
		t.Fatalf("NewKey: %v", err)
	}
	kr, err := crypto.NewKeyring(key)
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	cfg := testConfig()
	return &accountDialer{keyring: kr, logger: newLogger(cfg, discardFile(t))}, kr
}

// TestDialerDecryptsAStoredAppPassword is the E7 wiring this epic completed:
// what E5 left as a refusal is now a real round trip through internal/crypto.
func TestDialerDecryptsAStoredAppPassword(t *testing.T) {
	dialer, kr := testDialer(t)

	const secret = "an-app-password-from-mailcow"
	const accountID int64 = 42

	envelope, err := kr.Seal([]byte(secret), crypto.AccountAAD(accountID))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	// The ciphertext must not be the plaintext in disguise — the assertion that
	// would catch an encryption path quietly reduced to a copy.
	if strings.Contains(string(envelope), secret) {
		t.Fatal("the sealed envelope contains the plaintext password")
	}

	got, err := dialer.password(store.Account{ID: accountID, IMAPAppPassword: envelope})
	if err != nil {
		t.Fatalf("password: %v", err)
	}
	if got != secret {
		t.Errorf("password = %q, want %q", got, secret)
	}
}

// TestDialerRejectsAnEnvelopeFromAnotherAccount is the multi-tenancy assertion.
//
// The AAD binds a ciphertext to its account, so an envelope moved between rows
// — a bad restore, a mistaken UPDATE, a copied fixture — must fail to open. The
// alternative is an engine that logs into the wrong mailbox and reports success,
// which is the worst failure this system can have.
func TestDialerRejectsAnEnvelopeFromAnotherAccount(t *testing.T) {
	dialer, kr := testDialer(t)

	envelope, err := kr.Seal([]byte("secret"), crypto.AccountAAD(1))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if _, err := dialer.password(store.Account{ID: 2, IMAPAppPassword: envelope}); err == nil {
		t.Fatal("an envelope sealed for account 1 opened for account 2")
	}
}

// TestDialerRefusesWithoutCredentials keeps E5's guarantee: the connector must
// never invent a password for an account that has none.
func TestDialerRefusesWithoutCredentials(t *testing.T) {
	dialer, _ := testDialer(t)

	if _, err := dialer.password(store.Account{ID: 1}); err == nil {
		t.Fatal("password returned a credential for an account with none")
	}
}

// TestDialerRejectsAForeignKeyring proves the envelope is authenticated, not
// merely obscured: a keyring that did not seal it cannot open it.
func TestDialerRejectsAForeignKeyring(t *testing.T) {
	_, kr := testDialer(t)
	other, _ := testDialer(t)

	envelope, err := kr.Seal([]byte("secret"), crypto.AccountAAD(7))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if _, err := other.password(store.Account{ID: 7, IMAPAppPassword: envelope}); err == nil {
		t.Fatal("a foreign keyring opened the envelope")
	}
}

// TestWatcherActivityCountsAStuckDivergence pins the seam that carries the
// 2026-09-17 defect's one external signal.
//
// The engine cannot import internal/metrics, so nothing the compiler checks
// connects sync.ObsStuckDivergence to moov_sync_stuck_divergences_total. The
// two halves are joined by this adapter and by nothing else — exactly the shape
// the submission constants are pinned for in outbox_test.go — and an
// observation kind renamed on one side would otherwise silently stop counting,
// which is the same class of silent failure the counter exists to break.
func TestWatcherActivityCountsAStuckDivergence(t *testing.T) {
	m := metrics.New()
	a := newWatcherActivity(m)

	a.observe(syncengine.WatchObservation{AccountID: 7, Kind: syncengine.ObsStuckDivergence, Mailbox: "INBOX"})

	var b strings.Builder
	if err := m.Registry().Write(&b); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out := b.String()

	if !strings.Contains(out, `moov_sync_stuck_divergences_total{account="7"} 1`) {
		t.Errorf("the exporter does not carry the stuck divergence:\n%s", out)
	}

	// And an ordinary observation must NOT count: a counter that rose on every
	// healthy pass would be a rate nobody could alert on.
	a.observe(syncengine.WatchObservation{AccountID: 7, Kind: syncengine.ObsPass, Mailbox: "INBOX"})

	b.Reset()
	if err := m.Registry().Write(&b); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !strings.Contains(b.String(), `moov_sync_stuck_divergences_total{account="7"} 1`) {
		t.Errorf("an ordinary pass moved the stuck-divergence counter:\n%s", b.String())
	}
}

// TestWatcherActivityToleratesNoExporter keeps the engine buildable without
// one: startSync passes a nil *metrics.Metrics in several configurations, and
// an observer that panicked on it would turn a disabled metrics endpoint into a
// crashed watcher.
func TestWatcherActivityToleratesNoExporter(t *testing.T) {
	a := newWatcherActivity(nil)
	a.observe(syncengine.WatchObservation{AccountID: 3, Kind: syncengine.ObsStuckDivergence})
}

// TestSupervisionActivityReportsAStrandedAccount pins the other half of the
// 2026-09-17 defect: the series that would have shown it.
//
// The supervisor and the exporter are joined by this adapter and by nothing the
// compiler checks — same seam shape, same silent-rename risk as the stuck
// divergence counter above. The behavior it pins is the one that makes the
// gauge alertable at all: a supervised account that has never finished an
// initial sync EXPORTS A RISING NUMBER, and a synced one exports nothing.
func TestSupervisionActivityReportsAStrandedAccount(t *testing.T) {
	m := metrics.New()
	a := newSupervisionActivity(m)

	a.observe(syncengine.SupervisionObservation{AccountID: 7, Email: "unidos@events.example.test", Kind: syncengine.ObsSupervised})

	if !strings.Contains(render(t, m), `moov_sync_unsynced_seconds{account="7"}`) {
		t.Errorf("a supervised, never-synced account exports no series:\n%s", render(t, m))
	}

	// A failed attempt leaves it stranded: the account is still the thing an
	// operator needs to see.
	a.observe(syncengine.SupervisionObservation{AccountID: 7, Kind: syncengine.ObsInitialSyncFailed})
	if !strings.Contains(render(t, m), `moov_sync_unsynced_seconds{account="7"}`) {
		t.Errorf("a failed initial sync cleared the stranded gauge:\n%s", render(t, m))
	}

	// A completed initial sync REMOVES the series rather than zeroing it: the
	// alertable condition must be "present and rising", with no healthy value
	// to compare against.
	a.observe(syncengine.SupervisionObservation{AccountID: 7, Kind: syncengine.ObsInitialSynced})
	if strings.Contains(render(t, m), `moov_sync_unsynced_seconds{account="7"}`) {
		t.Errorf("a synced account still exports the stranded gauge:\n%s", render(t, m))
	}
}

// TestSupervisionActivityDoesNotRestartTheClock pins the one arithmetic
// property that makes the gauge honest: an account stranded for an hour must
// not look freshly adopted because something observed it again.
func TestSupervisionActivityDoesNotRestartTheClock(t *testing.T) {
	a := newSupervisionActivity(nil)

	a.observe(syncengine.SupervisionObservation{AccountID: 4, Kind: syncengine.ObsSupervised})
	a.mu.Lock()
	a.since[4] = time.Now().Add(-time.Hour)
	a.mu.Unlock()

	a.observe(syncengine.SupervisionObservation{AccountID: 4, Kind: syncengine.ObsSupervised})

	got := a.samples()
	if len(got) != 1 {
		t.Fatalf("got %d samples, want 1", len(got))
	}
	if got[0].Value < 3000 {
		t.Errorf("the gauge reports %.0f s; a re-observation restarted the clock and hid an hour of "+
			"strandedness", got[0].Value)
	}
}

// TestSupervisionActivityToleratesNoExporter keeps the engine buildable without
// one, for the same reason the watcher's adapter is.
func TestSupervisionActivityToleratesNoExporter(t *testing.T) {
	a := newSupervisionActivity(nil)
	a.observe(syncengine.SupervisionObservation{AccountID: 3, Kind: syncengine.ObsSupervised})
	a.observe(syncengine.SupervisionObservation{AccountID: 3, Kind: syncengine.ObsInitialSynced})
}

// render writes the exposition, for the assertions above.
func render(t *testing.T, m *metrics.Metrics) string {
	t.Helper()
	var b strings.Builder
	if err := m.Registry().Write(&b); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return b.String()
}

// TestDialerUsesTheCredentialTheAccountHoldsNow: the supervisor hands the
// dialer the account row as it was at adoption. A credential rotated since -
// by the accounts API, or by `moovctl` in another process, which cannot signal
// this one - exists only in the database, so the dialer re-reads it at connect
// time (L2-credential-lifecycle §4.2 step 8). Without that, the engine keeps
// presenting an app password that was already deleted from Mailcow.
func TestDialerUsesTheCredentialTheAccountHoldsNow(t *testing.T) {
	dialer, kr := testDialer(t)
	const accountID int64 = 42

	seal := func(secret string) []byte {
		t.Helper()
		env, err := kr.Seal([]byte(secret), crypto.AccountAAD(accountID))
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		return env
	}
	adopted := store.Account{ID: accountID, IMAPUsername: "user@example.test", IMAPAppPassword: seal("old-secret")}

	// The rotation, as the database now has it.
	dialer.fresh = func(_ context.Context, id int64) (store.Account, error) {
		if id != accountID {
			t.Errorf("re-read account %d, want %d", id, accountID)
		}
		return store.Account{ID: accountID, IMAPUsername: "user@example.test", IMAPAppPassword: seal("new-secret")}, nil
	}
	got, err := dialer.password(dialer.current(context.Background(), adopted))
	if err != nil {
		t.Fatalf("password: %v", err)
	}
	if got != "new-secret" {
		t.Errorf("the dialer used %q, want the rotated credential", got)
	}

	// A database blip must not stop a reconnect the snapshot could serve.
	dialer.fresh = func(context.Context, int64) (store.Account, error) {
		return store.Account{}, errors.New("connection refused")
	}
	if got, err := dialer.password(dialer.current(context.Background(), adopted)); err != nil || got != "old-secret" {
		t.Errorf("with the re-read failing: %q, %v; want the adopted credential", got, err)
	}

	// And a row with no secret never replaces one that has it.
	dialer.fresh = func(context.Context, int64) (store.Account, error) {
		return store.Account{ID: accountID}, nil
	}
	if got, err := dialer.password(dialer.current(context.Background(), adopted)); err != nil || got != "old-secret" {
		t.Errorf("with an empty fresh row: %q, %v; want the adopted credential", got, err)
	}
}
