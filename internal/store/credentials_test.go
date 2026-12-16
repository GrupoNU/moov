package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/store"
)

// Migration 0015 and the credential registry (L2-credential-lifecycle §4.1),
// against a real PostgreSQL 17. What is proven here is what a fake cannot
// show: that the secret and its registry row really are one transaction, that
// "at most one active credential" is the database's rule and not the code's
// habit, and that the minting lock holds across separate connections - which
// is to say, across processes.

func mintedRecord(id int64, mailbox string, scopes ...string) store.CredentialRecord {
	now := time.Now().UTC()
	return store.CredentialRecord{
		MailcowAppPasswordID: &id,
		Mailbox:              mailbox,
		Name:                 fmt.Sprintf("moov-webmail-%d", id),
		Scopes:               scopes,
		Source:               store.CredentialSourceMoov,
		VerifiedAt:           &now,
	}
}

func fullScopes() []string {
	return []string{store.ScopeIMAP, store.ScopeSMTP, store.ScopeSieve}
}

func TestMigration0015SchemaExists(t *testing.T) {
	db := migrated(t)
	ctx := context.Background()

	rows, err := db.QueryContext(ctx, `
		SELECT column_name, data_type FROM information_schema.columns
		 WHERE table_schema = 'public' AND table_name = 'account_credentials'`)
	if err != nil {
		t.Fatalf("querying information_schema: %v", err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			t.Fatal(err)
		}
		got[name] = kind
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterating information_schema: %v", err)
	}
	for name, kind := range map[string]string{
		"account_id":              "bigint",
		"mailcow_app_password_id": "bigint",
		"mailbox":                 "text",
		"name":                    "text",
		"scopes":                  "ARRAY",
		"source":                  "text",
		"state":                   "text",
		"created_at":              "timestamp with time zone",
		"verified_at":             "timestamp with time zone",
		"state_changed_at":        "timestamp with time zone",
	} {
		if got[name] != kind {
			t.Errorf("account_credentials.%s is %q, want %q", name, got[name], kind)
		}
	}

	for _, index := range []string{"account_credentials_one_active", "account_credentials_live_id", "accounts_email_lower_key"} {
		var n int
		if err := db.QueryRowContext(ctx,
			`SELECT count(*) FROM pg_indexes WHERE schemaname = 'public' AND indexname = $1`, index).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("index %s does not exist", index)
		}
	}
}

// TestMigration0015Backfill runs the migration's backfill statement against
// accounts shaped like the ones it will meet: one the accounts API minted for,
// one of those already read-only, one an operator registered by hand, one that
// never received a credential, and one being deleted.
func TestMigration0015Backfill(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	mk := func(tag string) store.Account {
		t.Helper()
		a, err := s.CreateAccount(ctx, store.Account{
			Email: fmt.Sprintf("bf-%s-%d@example.test", tag, time.Now().UnixNano()), IMAPHost: "dovecot",
		})
		if err != nil {
			t.Fatalf("CreateAccount: %v", err)
		}
		t.Cleanup(func() { _ = s.DeleteAccount(context.Background(), a.ID) })
		return a
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	minted, readOnly, operator, pending, deleting := mk("minted"), mk("ro"), mk("op"), mk("pending"), mk("del")
	exec(`UPDATE accounts SET imap_app_password = '\x01', mailcow_app_password_id = 501 WHERE id = $1`, minted.ID)
	exec(`UPDATE accounts SET imap_app_password = '\x01', mailcow_app_password_id = 502, read_only = true WHERE id = $1`, readOnly.ID)
	exec(`UPDATE accounts SET imap_app_password = '\x01' WHERE id = $1`, operator.ID)
	exec(`UPDATE accounts SET imap_app_password = '\x01', mailcow_app_password_id = 503, deleting_since = now() WHERE id = $1`, deleting.ID)

	// The backfill, verbatim from the migration. Running it again is the
	// replay-safety assertion: NOT EXISTS makes it a no-op for accounts that
	// already have a row.
	const backfill = `
		INSERT INTO account_credentials
		    (account_id, mailcow_app_password_id, mailbox, name, scopes, source, state,
		     created_at, verified_at, state_changed_at)
		SELECT a.id, a.mailcow_app_password_id, lower(a.email), '',
		       CASE WHEN a.mailcow_app_password_id IS NULL THEN '{}'::text[]
		            WHEN a.read_only THEN ARRAY['imap', 'sieve']
		            ELSE ARRAY['imap', 'smtp', 'sieve'] END,
		       CASE WHEN a.mailcow_app_password_id IS NULL THEN 'operator' ELSE 'moov' END,
		       'active', a.updated_at, NULL, now()
		  FROM accounts a
		 WHERE a.imap_app_password IS NOT NULL
		   AND a.deleting_since IS NULL
		   AND NOT EXISTS (SELECT 1 FROM account_credentials c WHERE c.account_id = a.id)`
	exec(backfill)
	exec(backfill)

	check := func(a store.Account, wantSource string, wantID *int64, wantScopes string) {
		t.Helper()
		c, err := s.ActiveCredential(ctx, a.ID)
		if err != nil {
			t.Fatalf("ActiveCredential(%s): %v", a.Email, err)
		}
		if c.Source != wantSource {
			t.Errorf("%s: source = %q, want %q", a.Email, c.Source, wantSource)
		}
		switch {
		case wantID == nil && c.MailcowAppPasswordID != nil:
			t.Errorf("%s: id = %d, want unknown", a.Email, *c.MailcowAppPasswordID)
		case wantID != nil && (c.MailcowAppPasswordID == nil || *c.MailcowAppPasswordID != *wantID):
			t.Errorf("%s: id = %v, want %d", a.Email, c.MailcowAppPasswordID, *wantID)
		}
		if got := strings.Join(c.Scopes, "+"); got != wantScopes {
			t.Errorf("%s: scopes = %q, want %q", a.Email, got, wantScopes)
		}
		if c.VerifiedAt != nil {
			t.Errorf("%s: a backfilled credential claims to have been verified", a.Email)
		}
		all, err := s.ListCredentials(ctx, a.ID)
		if err != nil || len(all) != 1 {
			t.Errorf("%s: %d registry rows after two backfills (err %v), want 1", a.Email, len(all), err)
		}
	}
	id501, id502 := int64(501), int64(502)
	check(minted, store.CredentialSourceMoov, &id501, "imap+smtp+sieve")
	// A read-only account's backfilled row must not claim SMTP: the registry
	// would otherwise describe a lock that M1 already applied as absent.
	check(readOnly, store.CredentialSourceMoov, &id502, "imap+sieve")
	check(operator, store.CredentialSourceOperator, nil, "")

	for _, a := range []store.Account{pending, deleting} {
		if _, err := s.ActiveCredential(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound (no credential to register)", a.Email, err)
		}
	}
}

// TestSwapCredentialIsOneTransaction: the secret and the registry row appear
// together, the previous row is superseded, and there is never more than one
// active row.
func TestSwapCredentialIsOneTransaction(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	acct := newAccount(t, s)

	if _, err := s.ActiveCredential(ctx, acct.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a new account has an active credential: %v", err)
	}

	prev, err := s.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed-1"),
		Record: mintedRecord(101, acct.Email, fullScopes()...),
	})
	if err != nil {
		t.Fatalf("first SwapCredential: %v", err)
	}
	if prev != nil {
		t.Fatalf("the first swap superseded %+v; there was nothing to supersede", prev)
	}

	got, err := s.GetAccount(ctx, acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.IMAPAppPassword) != "sealed-1" || got.CredentialState != store.CredentialActive {
		t.Errorf("the secret was not stored: %q / %s", got.IMAPAppPassword, got.CredentialState)
	}
	if got.MailcowAppPasswordID == nil || *got.MailcowAppPasswordID != 101 {
		t.Errorf("accounts.mailcow_app_password_id = %v, want 101", got.MailcowAppPasswordID)
	}
	active, err := s.ActiveCredential(ctx, acct.ID)
	if err != nil {
		t.Fatalf("ActiveCredential: %v", err)
	}
	if *active.MailcowAppPasswordID != 101 || active.Source != store.CredentialSourceMoov ||
		active.State != store.CredentialRowActive || active.Mailbox != strings.ToLower(acct.Email) ||
		strings.Join(active.Scopes, "+") != "imap+smtp+sieve" || active.VerifiedAt == nil {
		t.Errorf("registry row = %+v", active)
	}

	prev, err = s.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed-2"),
		Record: mintedRecord(102, acct.Email, fullScopes()...),
	})
	if err != nil {
		t.Fatalf("second SwapCredential: %v", err)
	}
	if prev == nil || *prev.MailcowAppPasswordID != 101 || prev.State != store.CredentialRowSuperseded {
		t.Fatalf("the second swap returned %+v, want the superseded 101", prev)
	}

	all, err := s.ListCredentials(ctx, acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	states := map[int64]string{}
	activeRows := 0
	for _, c := range all {
		states[*c.MailcowAppPasswordID] = c.State
		if c.State == store.CredentialRowActive {
			activeRows++
		}
	}
	if activeRows != 1 || states[102] != store.CredentialRowActive || states[101] != store.CredentialRowSuperseded {
		t.Errorf("registry after two swaps = %v, want 102 active and 101 superseded", states)
	}

	// The partial unique index is what makes "one active" a fact: a second
	// active row cannot be inserted by any path.
	_, err = s.Pool().Exec(ctx, `
		INSERT INTO account_credentials (account_id, mailcow_app_password_id, mailbox, source, state)
		VALUES ($1, 999, $2, 'moov', 'active')`, acct.ID, strings.ToLower(acct.Email))
	if err == nil {
		t.Fatal("a second active credential row was accepted for one account")
	}
}

// TestSwapCredentialRollsBackWhole: a swap that fails after superseding the
// active row leaves BOTH the secret and the registry exactly as they were.
// The failure is forced at the last statement by violating the registry's own
// scope check.
func TestSwapCredentialRollsBackWhole(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	acct := newAccount(t, s)

	if _, err := s.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed-1"),
		Record: mintedRecord(201, acct.Email, fullScopes()...),
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	_, err := s.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed-2"),
		Record: mintedRecord(202, acct.Email, "imap", "telnet"), // not a scope: the INSERT fails
	})
	if err == nil {
		t.Fatal("a credential with an unknown scope was accepted")
	}

	got, _ := s.GetAccount(ctx, acct.ID)
	if string(got.IMAPAppPassword) != "sealed-1" {
		t.Errorf("the secret changed to %q although the swap failed", got.IMAPAppPassword)
	}
	active, err := s.ActiveCredential(ctx, acct.ID)
	if err != nil || *active.MailcowAppPasswordID != 201 {
		t.Errorf("after a failed swap the active credential is %+v (err %v), want 201 still active", active, err)
	}
}

// TestSwapCredentialEnforcesAccountState is decision A-2 at the last possible
// moment: under the row lock, whatever the caller derived earlier.
func TestSwapCredentialEnforcesAccountState(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	swap := func(a store.Account, scopes ...string) error {
		_, err := s.SwapCredential(ctx, store.SwapCredentialParams{
			AccountID: a.ID, Username: a.Email, Sealed: []byte("sealed"),
			Record: mintedRecord(300+a.ID, a.Email, scopes...),
		})
		return err
	}

	t.Run("read-only refuses SMTP and accepts IMAP+Sieve", func(t *testing.T) {
		a := newAccount(t, s)
		if err := s.SetAccountReadOnly(ctx, a.ID, now); err != nil {
			t.Fatal(err)
		}
		if err := swap(a, fullScopes()...); !errors.Is(err, store.ErrCredentialRefused) {
			t.Fatalf("a credential with SMTP on a read-only account: got %v, want ErrCredentialRefused", err)
		}
		if _, err := s.ActiveCredential(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the refused credential was recorded anyway (err %v)", err)
		}
		if err := swap(a, store.ScopeIMAP, store.ScopeSieve); err != nil {
			t.Fatalf("a credential without SMTP on a read-only account: %v", err)
		}
	})
	t.Run("suspended", func(t *testing.T) {
		a := newAccount(t, s)
		if err := s.SetAccountSuspended(ctx, a.ID, true, now); err != nil {
			t.Fatal(err)
		}
		if err := swap(a, store.ScopeIMAP, store.ScopeSieve); !errors.Is(err, store.ErrCredentialRefused) {
			t.Fatalf("got %v, want ErrCredentialRefused", err)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		a := newAccount(t, s)
		if err := s.SetAccountState(ctx, a.ID, store.AccountDisabled); err != nil {
			t.Fatal(err)
		}
		if err := swap(a, fullScopes()...); !errors.Is(err, store.ErrCredentialRefused) {
			t.Fatalf("got %v, want ErrCredentialRefused", err)
		}
	})
	t.Run("deleting", func(t *testing.T) {
		a := newAccount(t, s)
		if err := s.MarkAccountDeleting(ctx, a.ID, now); err != nil {
			t.Fatal(err)
		}
		if err := swap(a, fullScopes()...); !errors.Is(err, store.ErrCredentialRefused) {
			t.Fatalf("got %v, want ErrCredentialRefused", err)
		}
	})
	t.Run("a credential Moov minted must carry its id", func(t *testing.T) {
		a := newAccount(t, s)
		rec := mintedRecord(1, a.Email, fullScopes()...)
		rec.MailcowAppPasswordID = nil
		if _, err := s.SwapCredential(ctx, store.SwapCredentialParams{
			AccountID: a.ID, Username: a.Email, Sealed: []byte("x"), Record: rec,
		}); err == nil {
			t.Fatal("a moov credential without a Mailcow id was accepted")
		}
	})
}

// TestOperatorCredentialKeepsTheMintedColumnNull: accounts.mailcow_app_password_id
// means "the id Moov minted". An operator's credential must not populate it,
// even once its id is resolved, or older code reading that column would treat
// it as Moov's to delete.
func TestOperatorCredentialKeepsTheMintedColumnNull(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	acct := newAccount(t, s)

	if _, err := s.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed"),
		Record: store.CredentialRecord{
			Mailbox: acct.Email, Scopes: fullScopes(), Source: store.CredentialSourceOperator,
		},
	}); err != nil {
		t.Fatalf("SwapCredential: %v", err)
	}
	if err := s.ResolveActiveCredential(ctx, acct.ID, 77, "thunderbird", []string{store.ScopeIMAP}); err != nil {
		t.Fatalf("ResolveActiveCredential: %v", err)
	}
	// It only completes an unknown id; it cannot re-point a known one.
	if err := s.ResolveActiveCredential(ctx, acct.ID, 78, "other", nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("resolving an already-resolved credential: got %v, want ErrNotFound", err)
	}

	active, err := s.ActiveCredential(ctx, acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active.Source != store.CredentialSourceOperator || *active.MailcowAppPasswordID != 77 || active.Name != "thunderbird" {
		t.Errorf("resolved row = %+v", active)
	}
	got, _ := s.GetAccount(ctx, acct.ID)
	if got.MailcowAppPasswordID != nil {
		t.Errorf("accounts.mailcow_app_password_id = %d for an operator credential, want NULL", *got.MailcowAppPasswordID)
	}
	all, err := s.ActiveCredentials(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := all[acct.ID]; !ok || *c.MailcowAppPasswordID != 77 {
		t.Errorf("ActiveCredentials does not list the account's row: %+v", c)
	}
}

// TestRetirementSteps: superseded -> deactivated -> retired, the clock that
// -min-age reads, and the refusal to describe the active credential.
func TestRetirementSteps(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	acct := newAccount(t, s)

	for _, id := range []int64{401, 402} {
		if _, err := s.SwapCredential(ctx, store.SwapCredentialParams{
			AccountID: acct.ID, Username: acct.Email, Sealed: []byte("sealed"),
			Record: mintedRecord(id, acct.Email, fullScopes()...),
		}); err != nil {
			t.Fatalf("SwapCredential(%d): %v", id, err)
		}
	}

	// The active one can be neither moved nor described as retiring.
	if err := s.SetCredentialState(ctx, acct.ID, 402, store.CredentialRowRetired); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("retiring the active credential: got %v, want ErrNotFound", err)
	}
	active := int64(402)
	err := s.RecordRetirementStep(ctx, store.CredentialRecord{
		AccountID: acct.ID, MailcowAppPasswordID: &active, Mailbox: acct.Email,
		Source: store.CredentialSourceOperator, State: store.CredentialRowDeactivated,
	})
	if !errors.Is(err, store.ErrCredentialRefused) {
		t.Fatalf("deactivating the active credential: got %v, want ErrCredentialRefused", err)
	}

	old := int64(401)
	step := func(state string) {
		t.Helper()
		if err := s.RecordRetirementStep(ctx, store.CredentialRecord{
			AccountID: acct.ID, MailcowAppPasswordID: &old, Mailbox: acct.Email,
			Source: store.CredentialSourceOperator, State: state,
		}); err != nil {
			t.Fatalf("RecordRetirementStep(%s): %v", state, err)
		}
	}
	step(store.CredentialRowDeactivated)
	state, since, err := s.CredentialStateSince(ctx, acct.ID, 401)
	if err != nil || state != store.CredentialRowDeactivated {
		t.Fatalf("CredentialStateSince = %q, %v", state, err)
	}
	// Deactivating again must not restart the observation window.
	step(store.CredentialRowDeactivated)
	_, again, _ := s.CredentialStateSince(ctx, acct.ID, 401)
	if !again.Equal(since) {
		t.Errorf("a repeated -deactivate moved the clock from %v to %v", since, again)
	}
	// The existing row keeps its own source: it was Moov's.
	all, _ := s.ListCredentials(ctx, acct.ID)
	for _, c := range all {
		if *c.MailcowAppPasswordID == 401 && c.Source != store.CredentialSourceMoov {
			t.Errorf("recording a step rewrote the source to %q", c.Source)
		}
	}

	step(store.CredentialRowRetired)
	if _, _, err := s.CredentialStateSince(ctx, acct.ID, 401); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a retired credential still has a live row: %v", err)
	}

	// An id the registry never held (an operator's spare) gets a row.
	spare := int64(499)
	if err := s.RecordRetirementStep(ctx, store.CredentialRecord{
		AccountID: acct.ID, MailcowAppPasswordID: &spare, Mailbox: acct.Email,
		Name:   "phone",
		Scopes: []string{store.ScopeIMAP}, Source: store.CredentialSourceOperator,
		State: store.CredentialRowDeactivated,
	}); err != nil {
		t.Fatalf("recording an operator spare: %v", err)
	}
	if state, _, err := s.CredentialStateSince(ctx, acct.ID, 499); err != nil || state != store.CredentialRowDeactivated {
		t.Errorf("spare state = %q, %v", state, err)
	}
}

// TestCredentialMintLockIsExclusiveAcrossConnections is the store half of
// acceptance criterion 2: the lock is held in PostgreSQL, so a second SESSION
// - another moovctl, or the daemon - is refused while one mint is in flight,
// and admitted the moment it ends.
func TestCredentialMintLockIsExclusiveAcrossConnections(t *testing.T) {
	first := testStore(t)
	second := testStore(t) // its own pool: as separate as another process
	ctx := context.Background()
	acct := newAccount(t, first)
	other := newAccount(t, first)

	release, err := first.TryLockCredentialMint(ctx, acct.ID)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}

	if _, err := second.TryLockCredentialMint(ctx, acct.ID); !errors.Is(err, store.ErrCredentialMintBusy) {
		t.Fatalf("second session: got %v, want ErrCredentialMintBusy", err)
	}
	// Even the same process on another connection is refused: single flight,
	// not re-entrancy.
	if _, err := first.TryLockCredentialMint(ctx, acct.ID); !errors.Is(err, store.ErrCredentialMintBusy) {
		t.Fatalf("same store, other connection: got %v, want ErrCredentialMintBusy", err)
	}
	// The lock is per account.
	releaseOther, err := second.TryLockCredentialMint(ctx, other.ID)
	if err != nil {
		t.Fatalf("locking a different account while one is locked: %v", err)
	}
	releaseOther()

	release()
	release() // idempotent

	again, err := second.TryLockCredentialMint(ctx, acct.ID)
	if err != nil {
		t.Fatalf("the lock was not released: %v", err)
	}
	again()
}

// TestCredentialMintLockAdmitsExactlyOne: N sessions race for one account and
// exactly one gets through.
func TestCredentialMintLockAdmitsExactlyOne(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	acct := newAccount(t, s)

	const racers = 6
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		winners  int
		busy     int
		releases []func()
		start    = make(chan struct{})
	)
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			release, err := s.TryLockCredentialMint(ctx, acct.ID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				winners++
				releases = append(releases, release)
			case errors.Is(err, store.ErrCredentialMintBusy):
				busy++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	for _, r := range releases {
		r()
	}
	if winners != 1 || busy != racers-1 {
		t.Fatalf("%d sessions took the lock and %d were refused; want exactly 1 and %d", winners, busy, racers-1)
	}
}

// TestAddressesAreUniqueIgnoringCase is the database half of acceptance
// criterion 9: `User@x` after `user@x` is refused, and the fold lookup finds
// the existing row whichever case is asked for.
func TestAddressesAreUniqueIgnoringCase(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	lower := fmt.Sprintf("case-%d@example.test", time.Now().UnixNano())
	a, err := s.CreateAccount(ctx, store.Account{Email: lower, IMAPHost: "dovecot"})
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	t.Cleanup(func() { _ = s.DeleteAccount(context.Background(), a.ID) })

	mixed := "Case-" + strings.TrimPrefix(lower, "case-")
	dup, err := s.CreateAccount(ctx, store.Account{Email: mixed, IMAPHost: "dovecot"})
	if err == nil {
		_ = s.DeleteAccount(ctx, dup.ID)
		t.Fatalf("%q was accepted as a second account next to %q", mixed, lower)
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("the refusal does not say the account exists: %v", err)
	}

	found, err := s.GetAccountByEmailFold(ctx, strings.ToUpper(lower))
	if err != nil || found.ID != a.ID {
		t.Fatalf("GetAccountByEmailFold(upper) = %d, %v; want account %d", found.ID, err, a.ID)
	}
	if _, err := s.GetAccountByEmailFold(ctx, "nobody-"+lower); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an absent address: got %v, want ErrNotFound", err)
	}
}
