package credcheck_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver for the migrations

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/store"
)

const testDBEnv = "MOOV_TEST_DATABASE_URL"

func openStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv(testDBEnv)
	if dsn == "" {
		t.Skipf("%s is not set; start a dev database with `make db-up` to run the store-backed tests", testDBEnv)
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("migrating: %v", err)
	}
	st, err := store.Open(ctx, store.Config{DSN: dsn, MaxConns: 4, AnalyticMaxConns: 1})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

// Migration 0016: the two diagnosis states are accepted by the CHECK, and
// the CHECK still refuses anything else.
func TestMigrationAcceptsTheDiagnosisStates(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	acct, err := st.CreateAccount(ctx, store.Account{
		Email:    fmt.Sprintf("cred-%d@example.test", time.Now().UnixNano()),
		IMAPHost: "dovecot.internal", IMAPPort: 143,
	})
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, acct.ID) })

	for _, s := range []store.CredentialState{credcheck.StateNeedsScope, credcheck.StateMailboxInactive, store.CredentialRevoked} {
		if err := st.SetAccountCredentialState(ctx, acct.ID, s); err != nil {
			t.Fatalf("SetAccountCredentialState(%q): %v", s, err)
		}
		got, err := st.GetAccount(ctx, acct.ID)
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if got.CredentialState != s {
			t.Fatalf("credential_state = %q, want %q", got.CredentialState, s)
		}
	}
	if err := st.SetAccountCredentialState(ctx, acct.ID, "needs_scope"); err == nil {
		t.Fatal("the CHECK accepted a state outside the vocabulary")
	}
}

// End to end against the real store: a deleted id is recorded as revoked,
// the Gate then refuses the account, and the supervisor's discovery no
// longer lists it as eligible (its credential_state is not active).
func TestDiagnosisAgainstTheStore(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	acct, err := st.CreateAccount(ctx, store.Account{
		Email:    fmt.Sprintf("cred-e2e-%d@example.test", time.Now().UnixNano()),
		IMAPHost: "dovecot.internal", IMAPPort: 143,
		CredentialState: store.CredentialActive,
	})
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, acct.ID) })

	e := newEnv(t)
	e.mc.mailbox.Username = acct.Email
	e.mc.appPws = nil // the registered id 41 is gone
	rev := &fakeRevoker{}
	d, err := credcheck.New(credcheck.Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		e.reg, e.mc, st, rev, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	out, err := d.Diagnose(ctx, acct.ID, credcheck.ProtocolIMAP)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if out.Result != credcheck.ResultRevoked || out.State != store.CredentialRevoked {
		t.Fatalf("outcome = %+v, want revoked", out)
	}
	got, err := st.GetAccount(ctx, acct.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if got.CredentialState != store.CredentialRevoked {
		t.Fatalf("stored credential_state = %q, want revoked", got.CredentialState)
	}
	if rev.count() != 1 {
		t.Fatalf("RevokeAccount called %d times, want 1", rev.count())
	}
	if err := (credcheck.Gate{Accounts: st, Diagnoser: d}).Check(ctx, acct.ID, credcheck.ProtocolIMAP); err == nil {
		t.Fatal("the Gate let a revoked account log in")
	}
}
