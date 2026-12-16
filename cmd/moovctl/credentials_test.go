package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/provision"
	"github.com/GrupoNU/moov/internal/store"
)

// The operator-tooling acceptance criteria of
// docs/specs/L2-credential-lifecycle.md §6:
//
//	CA 5  TestCA5_*  retire-app-password refuses another mailbox's id, the
//	                 active id, and -delete before -min-age
//	CA 7  TestCA7_*  migrate-credentials without -apply writes nothing, to
//	                 the store or to Mailcow
//	CA 8  TestCA8_*  list shows source, id, scopes and verified time
//	CA 9  TestCA9_*  adding User@x after user@x is refused as a duplicate

// --- doubles ------------------------------------------------------------------

// fakeCredStore counts every write, so "performs no write" is an assertion on
// a number rather than a reading of the code.
type fakeCredStore struct {
	accounts []store.Account
	active   map[int64]store.CredentialRecord

	// steps holds the retirement state of each (account, id).
	steps map[[2]int64]credStep

	writes []string
}

type credStep struct {
	state string
	since time.Time
}

func (s *fakeCredStore) ListAccounts(context.Context) ([]store.Account, error) {
	return s.accounts, nil
}

func (s *fakeCredStore) GetAccountByEmailFold(_ context.Context, email string) (store.Account, error) {
	for _, a := range s.accounts {
		if strings.EqualFold(a.Email, email) {
			return a, nil
		}
	}
	return store.Account{}, store.ErrNotFound
}

func (s *fakeCredStore) ActiveCredential(_ context.Context, id int64) (store.CredentialRecord, error) {
	c, ok := s.active[id]
	if !ok {
		return store.CredentialRecord{}, store.ErrNotFound
	}
	return c, nil
}

func (s *fakeCredStore) ActiveCredentials(context.Context) (map[int64]store.CredentialRecord, error) {
	return s.active, nil
}

func (s *fakeCredStore) ResolveActiveCredential(_ context.Context, accountID, appPasswordID int64, name string, scopes []string) error {
	s.writes = append(s.writes, fmt.Sprintf("ResolveActiveCredential(%d,%d)", accountID, appPasswordID))
	c := s.active[accountID]
	c.MailcowAppPasswordID, c.Name, c.Scopes = &appPasswordID, name, scopes
	s.active[accountID] = c
	return nil
}

func (s *fakeCredStore) RecordRetirementStep(_ context.Context, rec store.CredentialRecord) error {
	s.writes = append(s.writes, fmt.Sprintf("RecordRetirementStep(%d,%s)", *rec.MailcowAppPasswordID, rec.State))
	key := [2]int64{rec.AccountID, *rec.MailcowAppPasswordID}
	if cur, ok := s.steps[key]; ok && cur.state == rec.State {
		return nil
	}
	s.steps[key] = credStep{state: rec.State, since: testNow}
	return nil
}

func (s *fakeCredStore) CredentialStateSince(_ context.Context, accountID, appPasswordID int64) (string, time.Time, error) {
	st, ok := s.steps[[2]int64{accountID, appPasswordID}]
	if !ok {
		return "", time.Time{}, store.ErrNotFound
	}
	return st.state, st.since, nil
}

// fakeCredMailcow holds each mailbox's app passwords and counts every write.
type fakeCredMailcow struct {
	lists map[string][]mailcow.AppPassword
	// secrets remembers each row's plaintext so an edit can rebuild the row
	// with the same hash.
	secrets map[int64]string
	writes  []string
	reads   int
}

func (m *fakeCredMailcow) ListAppPasswords(_ context.Context, mailbox string) ([]mailcow.AppPassword, error) {
	m.reads++
	return append([]mailcow.AppPassword(nil), m.lists[mailbox]...), nil
}

func (m *fakeCredMailcow) find(mailbox string, id int64) int {
	for i, ap := range m.lists[mailbox] {
		if ap.ID == id {
			return i
		}
	}
	return -1
}

func (m *fakeCredMailcow) SetAppPasswordActive(_ context.Context, mailbox string, id int64, active bool) error {
	i := m.find(mailbox, id)
	if i < 0 {
		return mailcow.ErrAppPasswordNotOfMailbox
	}
	m.writes = append(m.writes, fmt.Sprintf("SetAppPasswordActive(%s,%d,%t)", mailbox, id, active))
	// Mailcow keeps the hash across an edit; so does the double.
	m.lists[mailbox][i] = appPassword(nil, id, m.lists[mailbox][i].Name, mailbox, m.secrets[id], active)
	return nil
}

func (m *fakeCredMailcow) DeleteAppPassword(_ context.Context, mailbox string, id int64) error {
	i := m.find(mailbox, id)
	if i < 0 {
		return mailcow.ErrAppPasswordNotOfMailbox
	}
	m.writes = append(m.writes, fmt.Sprintf("DeleteAppPassword(%s,%d)", mailbox, id))
	m.lists[mailbox] = append(m.lists[mailbox][:i], m.lists[mailbox][i+1:]...)
	return nil
}

// fakeMinter stands in for the minting path and counts its calls.
type fakeMinter struct {
	calls  []string
	nextID int64
	err    error
}

func (f *fakeMinter) Reissue(_ context.Context, email string, _ provision.ReissueOptions) (provision.Result, error) {
	f.calls = append(f.calls, email)
	if f.err != nil {
		return provision.Result{}, f.err
	}
	f.nextID++
	return provision.Result{
		Account: store.Account{Email: email}, AppPasswordID: f.nextID, AppPasswordName: "moov-webmail-new",
		Scopes: mailcow.MoovScopes(), Source: store.CredentialSourceMoov,
	}, nil
}

// plainOpener "decrypts" an envelope that is simply the secret, prefixed.
type plainOpener struct{}

func (plainOpener) Open(envelope, _ []byte) ([]byte, error) {
	secret, ok := bytes.CutPrefix(envelope, []byte("sealed:"))
	if !ok {
		return nil, errors.New("not an envelope")
	}
	return secret, nil
}

var testNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// appPassword builds a Mailcow row the only way one can carry a hash: by
// decoding Mailcow's JSON. An empty secret means "no comparable hash".
func appPassword(_ *testing.T, id int64, name, mailbox, secret string, active bool) mailcow.AppPassword {
	hash := ""
	if secret != "" {
		h, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
		if err != nil {
			panic(err)
		}
		hash = "{BLF-CRYPT}" + string(h)
	}
	act := 0
	if active {
		act = 1
	}
	raw, err := json.Marshal(map[string]any{
		"id": id, "name": name, "mailbox": mailbox, "password": hash, "created": "2026-10-01 09:00:00",
		"active": act, "imap_access": 1, "smtp_access": 1, "sieve_access": 0,
	})
	if err != nil {
		panic(err)
	}
	var ap mailcow.AppPassword
	if err := json.Unmarshal(raw, &ap); err != nil {
		panic(err)
	}
	return ap
}

const (
	diego      = "diego@example.com"
	inUse      = "TEST-IN-USE-APP-PASSWORD-0001"  // secret-guard:allow — test fixture
	otherPhone = "TEST-PHONE-APP-PASSWORD-0002"   // secret-guard:allow — test fixture
	foreignPw  = "TEST-FOREIGN-APP-PASSWORD-0003" // secret-guard:allow — test fixture
)

// pilotFixture is the situation that motivated the spec: one mailbox with two
// operator-made app passwords, Moov running on one of them without knowing
// which, and a second mailbox on a credential Moov minted.
func pilotFixture(t *testing.T) (*credentialOps, *fakeCredStore, *fakeCredMailcow, *fakeMinter, *bytes.Buffer) {
	t.Helper()
	id50 := int64(50)
	verified := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	st := &fakeCredStore{
		accounts: []store.Account{
			{ID: 2, Email: diego, State: store.AccountActive, CredentialState: store.CredentialActive,
				IMAPHost: "dovecot", IMAPPort: 143, IMAPAppPassword: []byte("sealed:" + inUse)},
			{ID: 3, Email: "minted@example.com", State: store.AccountActive, CredentialState: store.CredentialActive,
				IMAPHost: "dovecot", IMAPPort: 143, IMAPAppPassword: []byte("sealed:whatever"), MailcowAppPasswordID: &id50},
		},
		active: map[int64]store.CredentialRecord{
			2: {AccountID: 2, Mailbox: diego, Source: store.CredentialSourceOperator, State: store.CredentialRowActive},
			3: {AccountID: 3, MailcowAppPasswordID: &id50, Mailbox: "minted@example.com", Name: "moov-webmail-ab12",
				Scopes: []string{"imap", "smtp", "sieve"}, Source: store.CredentialSourceMoov,
				State: store.CredentialRowActive, VerifiedAt: &verified},
		},
		steps: map[[2]int64]credStep{},
	}
	mc := &fakeCredMailcow{lists: map[string][]mailcow.AppPassword{
		diego: {
			appPassword(t, 11, "moov", diego, inUse, true),
			appPassword(t, 12, "phone", diego, otherPhone, true),
		},
		"minted@example.com": {appPassword(t, 50, "moov-webmail-ab12", "minted@example.com", "", true)},
		"someone@example.com": {
			appPassword(t, 99, "laptop", "someone@example.com", foreignPw, true),
		},
	}, secrets: map[int64]string{11: inUse, 12: otherPhone, 99: foreignPw}}
	minter := &fakeMinter{nextID: 100}
	out := &bytes.Buffer{}
	ops := &credentialOps{st: st, mc: mc, minter: minter, opener: plainOpener{}, now: func() time.Time { return testNow }, out: out}
	return ops, st, mc, minter, out
}

// --- CA 5 ---------------------------------------------------------------------

func TestCA5_RetireRefusesAnIDOfAnotherMailbox(t *testing.T) {
	for _, action := range []retireAction{retireDeactivate, retireReactivate, retireDelete} {
		ops, st, mc, _, _ := pilotFixture(t)
		// 99 exists - on someone else's mailbox.
		err := ops.retire(context.Background(), diego, 99, action, defaultMinAge, true)
		if err == nil || !strings.Contains(err.Error(), "not one of") {
			t.Fatalf("action %d: got %v, want a refusal naming the ownership", action, err)
		}
		if len(mc.writes) != 0 || len(st.writes) != 0 {
			t.Errorf("action %d wrote despite refusing: mailcow %v, store %v", action, mc.writes, st.writes)
		}
		if len(mc.lists["someone@example.com"]) != 1 {
			t.Fatal("another mailbox's app password was touched")
		}
	}
}

func TestCA5_RetireRefusesTheActiveID(t *testing.T) {
	t.Run("the registry names it", func(t *testing.T) {
		ops, st, mc, _, _ := pilotFixture(t)
		for _, action := range []retireAction{retireDeactivate, retireDelete} {
			// -force must not lift this refusal.
			err := ops.retire(context.Background(), "minted@example.com", 50, action, 0, true)
			if err == nil || !strings.Contains(err.Error(), "runs on") {
				t.Fatalf("got %v, want a refusal: 50 is the credential the account runs on", err)
			}
		}
		if len(mc.writes) != 0 || len(st.writes) != 0 {
			t.Errorf("wrote despite refusing: %v %v", mc.writes, st.writes)
		}
	})

	// The near-incident of the pilot: two operator-made app passwords, the
	// registry does not know which one Moov uses. The hash decides.
	t.Run("the registry does not know it, the hash does", func(t *testing.T) {
		ops, st, mc, _, _ := pilotFixture(t)
		err := ops.retire(context.Background(), diego, 11, retireDeactivate, defaultMinAge, true)
		if err == nil || !strings.Contains(err.Error(), "runs on") {
			t.Fatalf("got %v, want a refusal: 11 is the app password the stored secret belongs to", err)
		}
		if len(mc.writes) != 0 || len(st.writes) != 0 {
			t.Errorf("wrote despite refusing: %v %v", mc.writes, st.writes)
		}

		// The OTHER one is provably not in use and may be retired.
		if err := ops.retire(context.Background(), diego, 12, retireDeactivate, defaultMinAge, false); err != nil {
			t.Fatalf("retiring the app password that is not in use: %v", err)
		}
	})

	t.Run("nothing can tell: refused unless forced", func(t *testing.T) {
		ops, _, mc, _, _ := pilotFixture(t)
		// Mailcow returns no comparable hash for 12.
		mc.lists[diego][1] = appPassword(t, 12, "phone", diego, "", true)
		delete(mc.secrets, 12)
		err := ops.retire(context.Background(), diego, 12, retireDeactivate, defaultMinAge, false)
		if err == nil || !strings.Contains(err.Error(), "cannot tell") {
			t.Fatalf("got %v, want a refusal when the in-use credential cannot be identified", err)
		}
		if len(mc.writes) != 0 {
			t.Errorf("wrote despite refusing: %v", mc.writes)
		}
		if err := ops.retire(context.Background(), diego, 12, retireDeactivate, defaultMinAge, true); err != nil {
			t.Fatalf("with -force: %v", err)
		}
	})
}

func TestCA5_DeleteRefusesBeforeMinAge(t *testing.T) {
	ops, st, mc, _, out := pilotFixture(t)
	ctx := context.Background()

	// Still active in Mailcow: -delete is not the first step.
	if err := ops.retire(ctx, diego, 12, retireDelete, defaultMinAge, false); err == nil ||
		!strings.Contains(err.Error(), "deactivate it first") {
		t.Fatalf("deleting an active app password: got %v", err)
	}

	if err := ops.retire(ctx, diego, 12, retireDeactivate, defaultMinAge, false); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if !strings.Contains(out.String(), "Login denied") || !strings.Contains(out.String(), "-reactivate") {
		t.Errorf("the deactivation does not tell the operator what to watch and how to undo:\n%s", out)
	}
	if got := mc.writes; len(got) != 1 || got[0] != "SetAppPasswordActive(diego@example.com,12,false)" {
		t.Fatalf("mailcow writes = %v", got)
	}

	// Six days later: too early.
	ops.now = func() time.Time { return testNow.Add(6 * 24 * time.Hour) }
	err := ops.retire(ctx, diego, 12, retireDelete, defaultMinAge, false)
	if err == nil || !strings.Contains(err.Error(), "min-age") {
		t.Fatalf("deleting after 6 days: got %v, want a -min-age refusal", err)
	}
	if len(mc.lists[diego]) != 2 {
		t.Fatal("the app password was deleted before -min-age")
	}

	// Deactivating again must not restart the clock.
	if err := ops.retire(ctx, diego, 12, retireDeactivate, defaultMinAge, false); err != nil {
		t.Fatal(err)
	}
	if st.steps[[2]int64{2, 12}].since != testNow {
		t.Error("a repeated -deactivate restarted the observation window")
	}

	// Seven days: allowed.
	ops.now = func() time.Time { return testNow.Add(7 * 24 * time.Hour) }
	if err := ops.retire(ctx, diego, 12, retireDelete, defaultMinAge, false); err != nil {
		t.Fatalf("deleting after 7 days: %v", err)
	}
	if len(mc.lists[diego]) != 1 || mc.lists[diego][0].ID != 11 {
		t.Errorf("mailbox now holds %v, want only 11", mc.lists[diego])
	}
	if st.steps[[2]int64{2, 12}].state != store.CredentialRowRetired {
		t.Errorf("registry state = %q, want retired", st.steps[[2]int64{2, 12}].state)
	}
}

func TestCA5_ForceSkipsOnlyTheWait(t *testing.T) {
	ops, _, mc, _, _ := pilotFixture(t)
	ctx := context.Background()
	if err := ops.retire(ctx, diego, 12, retireDeactivate, defaultMinAge, false); err != nil {
		t.Fatal(err)
	}
	if err := ops.retire(ctx, diego, 12, retireDelete, defaultMinAge, true); err != nil {
		t.Fatalf("-force did not skip -min-age: %v", err)
	}
	if len(mc.lists[diego]) != 1 {
		t.Error("the app password was not deleted")
	}
}

// An app password someone switched off in the Mailcow UI has no observation
// window Moov can vouch for.
func TestCA5_DeleteRefusesAnInactiveOneMoovDidNotDeactivate(t *testing.T) {
	ops, _, mc, _, _ := pilotFixture(t)
	mc.lists[diego][1] = appPassword(t, 12, "phone", diego, otherPhone, false)
	err := ops.retire(context.Background(), diego, 12, retireDelete, defaultMinAge, false)
	if err == nil || !strings.Contains(err.Error(), "did not deactivate it") {
		t.Fatalf("got %v", err)
	}
	if len(mc.writes) != 0 {
		t.Errorf("wrote despite refusing: %v", mc.writes)
	}
}

func TestRetireReactivateUndoesTheStep(t *testing.T) {
	ops, st, mc, _, _ := pilotFixture(t)
	ctx := context.Background()
	if err := ops.retire(ctx, diego, 12, retireDeactivate, defaultMinAge, false); err != nil {
		t.Fatal(err)
	}
	if err := ops.retire(ctx, diego, 12, retireReactivate, defaultMinAge, false); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if !mc.lists[diego][1].IsActive() {
		t.Error("the app password is still inactive in Mailcow")
	}
	if st.steps[[2]int64{2, 12}].state == store.CredentialRowDeactivated {
		t.Error("the registry still says deactivated, so a later -delete would count the old window")
	}
}

// --- CA 7 ---------------------------------------------------------------------

func TestCA7_MigrateDryRunWritesNothing(t *testing.T) {
	ops, st, mc, minter, out := pilotFixture(t)

	if err := ops.migrate(context.Background(), false); err != nil {
		t.Fatalf("migrate (dry run): %v", err)
	}

	if len(st.writes) != 0 {
		t.Errorf("the dry run wrote to the store: %v", st.writes)
	}
	if len(mc.writes) != 0 {
		t.Errorf("the dry run wrote to Mailcow: %v", mc.writes)
	}
	if len(minter.calls) != 0 {
		t.Errorf("the dry run minted: %v", minter.calls)
	}

	// And it is still useful: it says what it would do and what it found.
	report := out.String()
	for _, want := range []string{
		"DRY RUN", diego, "app password 11", "would mint", "imap+smtp+sieve",
		"id 12", "retire-app-password diego@example.com 12 -deactivate",
		"1 account(s) would be migrated",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the dry-run report does not contain %q:\n%s", want, report)
		}
	}
	// The account already on a Moov-minted credential is not a candidate.
	if strings.Contains(report, "minted@example.com") {
		t.Errorf("an account already on a Moov credential was listed:\n%s", report)
	}
	// No secret and no hash in the report.
	for _, secret := range []string{inUse, otherPhone, "$2a$", "BLF-CRYPT"} {
		if strings.Contains(report, secret) {
			t.Errorf("the report leaks %q", secret)
		}
	}
}

func TestMigrateApplyMintsAndDeletesNothing(t *testing.T) {
	ops, st, mc, minter, out := pilotFixture(t)

	if err := ops.migrate(context.Background(), true); err != nil {
		t.Fatalf("migrate -apply: %v", err)
	}
	if len(minter.calls) != 1 || minter.calls[0] != diego {
		t.Fatalf("minted for %v, want exactly diego", minter.calls)
	}
	// The id the account ran on is recorded BEFORE it is replaced, so the
	// superseded row can be recognized by retire-app-password later.
	if len(st.writes) != 1 || st.writes[0] != "ResolveActiveCredential(2,11)" {
		t.Errorf("store writes = %v, want the in-use id resolved to 11", st.writes)
	}
	// It deletes nothing: retiring is a person's decision.
	if len(mc.writes) != 0 {
		t.Errorf("migrate wrote to Mailcow: %v", mc.writes)
	}
	report := out.String()
	for _, want := range []string{"migrated", "retire-app-password diego@example.com 11 -deactivate",
		"retire-app-password diego@example.com 12 -deactivate", "how they sign in"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not contain %q:\n%s", want, report)
		}
	}
}

// A read-only or suspended account is never handed a wider credential by the
// migration: the scopes come from the minting path, and a state that forbids
// minting is skipped, not failed.
func TestMigrateSkipsAccountsThatMustNotBeMinted(t *testing.T) {
	ops, st, _, minter, out := pilotFixture(t)
	st.accounts[0].Suspended = true
	st.accounts[0].State = store.AccountDisabled

	if err := ops.migrate(context.Background(), true); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if len(minter.calls) != 0 {
		t.Errorf("a suspended account was minted for: %v", minter.calls)
	}
	if !strings.Contains(out.String(), "SKIPPED: suspended") {
		t.Errorf("the report does not say why:\n%s", out)
	}
}

func TestMigrateReportsFailuresAndGoesOn(t *testing.T) {
	ops, _, _, minter, out := pilotFixture(t)
	minter.err = provision.ErrMintInProgress
	err := ops.migrate(context.Background(), true)
	if err == nil {
		t.Fatal("migrate reported success although an account could not be migrated")
	}
	if !strings.Contains(out.String(), "still runs on its previous credential") {
		t.Errorf("the report does not reassure about the failed account:\n%s", out)
	}
}

// --- rotate ---------------------------------------------------------------------

func TestRotatePrintsOldAndNew(t *testing.T) {
	ops, _, _, minter, out := pilotFixture(t)
	if err := ops.rotate(context.Background(), "  MINTED@example.com "); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(minter.calls) != 1 || minter.calls[0] != "minted@example.com" {
		t.Errorf("minted for %v", minter.calls)
	}
	for _, want := range []string{"Mailcow app password 50, minted by Moov", "-> Mailcow app password 101", "imap+smtp+sieve"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output does not contain %q:\n%s", want, out)
		}
	}
	if err := ops.rotate(context.Background(), "nobody@example.com"); err == nil {
		t.Error("rotating an unknown address succeeded")
	}
}

// Rotating an account that runs on an operator-made app password Moov has not
// identified yet names it, the way migrate-credentials does: the id is matched
// against Mailcow's hashes and recorded BEFORE the swap, so the output says
// which app password was replaced and the superseded registry row carries the
// id. On the pilot (2026-12-16) the output said "an app password of unknown
// id" for a credential the dry run had identified as id 10.
func TestRotateNamesTheOperatorCredentialItReplaces(t *testing.T) {
	ops, st, mc, minter, out := pilotFixture(t)
	if err := ops.rotate(context.Background(), diego); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(minter.calls) != 1 || minter.calls[0] != diego {
		t.Fatalf("minted for %v, want exactly diego", minter.calls)
	}
	if len(st.writes) != 1 || st.writes[0] != "ResolveActiveCredential(2,11)" {
		t.Errorf("store writes = %v, want the in-use id resolved to 11 before the swap", st.writes)
	}
	if len(mc.writes) != 0 {
		t.Errorf("rotate wrote to Mailcow beyond minting: %v", mc.writes)
	}
	report := out.String()
	if !strings.Contains(report, "Mailcow app password 11, made by an operator -> Mailcow app password 101") {
		t.Errorf("the output does not name the replaced app password:\n%s", report)
	}
	if strings.Contains(report, "unknown id") {
		t.Errorf("the output still calls an identified credential unknown:\n%s", report)
	}
	for _, secret := range []string{inUse, "$2a$", "BLF-CRYPT"} {
		if strings.Contains(report, secret) {
			t.Errorf("the output leaks %q", secret)
		}
	}
}

// When the id cannot be identified, rotation still happens: naming the old
// credential is a report, not a precondition.
func TestRotateGoesOnWhenTheOldIDCannotBeIdentified(t *testing.T) {
	ops, st, mc, minter, out := pilotFixture(t)
	mc.lists[diego] = []mailcow.AppPassword{appPassword(t, 12, "phone", diego, otherPhone, true)}
	if err := ops.rotate(context.Background(), diego); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(minter.calls) != 1 {
		t.Fatalf("minted for %v, want one rotation", minter.calls)
	}
	if len(st.writes) != 0 {
		t.Errorf("recorded an id that was not identified: %v", st.writes)
	}
	if !strings.Contains(out.String(), "unknown id") {
		t.Errorf("the output does not say the old id is unknown:\n%s", out)
	}
}

func TestReportSupersededGivesTheRetireCommandForAnOperatorCredential(t *testing.T) {
	ops, _, _, _, out := pilotFixture(t)
	id := int64(11)
	ops.reportSuperseded(diego, provision.Result{Superseded: &store.CredentialRecord{
		MailcowAppPasswordID: &id, Source: store.CredentialSourceOperator,
	}})
	for _, want := range []string{"id 11", "left in Mailcow", "retire-app-password diego@example.com 11 -deactivate"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output does not contain %q:\n%s", want, out)
		}
	}
}

// --- CA 8 ---------------------------------------------------------------------

func TestCA8_ListShowsSourceIDScopesAndVerified(t *testing.T) {
	_, st, _, _, _ := pilotFixture(t)
	readOnly := store.Account{ID: 4, Email: "retained@example.com", State: store.AccountActive, ReadOnly: true,
		CredentialState: store.CredentialActive, IMAPHost: "dovecot", IMAPPort: 143}
	never := store.Account{ID: 5, Email: "pending@example.com", State: store.AccountActive,
		CredentialState: store.CredentialPending, IMAPHost: "dovecot", IMAPPort: 143}
	accounts := append(st.accounts, readOnly, never)

	var out bytes.Buffer
	if err := writeAccountList(&out, accounts, st.active); err != nil {
		t.Fatalf("writeAccountList: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	header := strings.Fields(lines[0])
	for _, col := range []string{"EMAIL", "STATE", "SOURCE", "MAILCOW-ID", "SCOPES", "VERIFIED"} {
		if !contains(header, col) {
			t.Errorf("the header has no %s column: %v", col, header)
		}
	}
	row := func(email string) []string {
		t.Helper()
		for _, l := range lines[1:] {
			if strings.Contains(l, email) {
				return strings.Fields(l)
			}
		}
		t.Fatalf("no row for %s:\n%s", email, out.String())
		return nil
	}

	// A Moov-minted credential: everything is known.
	minted := strings.Join(row("minted@example.com"), " ")
	for _, want := range []string{"moov", "50", "imap+smtp+sieve", "2026-12-15 09:30"} {
		if !strings.Contains(minted, want) {
			t.Errorf("the Moov-minted row lacks %q: %s", want, minted)
		}
	}
	// An operator's, not migrated yet: labeled, and honest about what is unknown.
	operator := strings.Join(row(diego), " ")
	for _, want := range []string{"operator", "unknown", "never"} {
		if !strings.Contains(operator, want) {
			t.Errorf("the operator row lacks %q: %s", want, operator)
		}
	}
	// Every account has a value in every column, including those with no
	// credential at all.
	for _, email := range []string{diego, "minted@example.com", "retained@example.com", "pending@example.com"} {
		if got := len(row(email)); got < len(header) {
			t.Errorf("row of %s has %d fields, the header %d", email, got, len(header))
		}
	}
	if !strings.Contains(strings.Join(row("retained@example.com"), " "), "read-only") {
		t.Error("the read-only account is not shown as such")
	}
}

func TestListWarnsAboutAddressesThatDifferOnlyInCase(t *testing.T) {
	accounts := []store.Account{
		{ID: 1, Email: "user@example.com", IMAPHost: "dovecot", IMAPPort: 143},
		{ID: 2, Email: "User@example.com", IMAPHost: "dovecot", IMAPPort: 143},
	}
	var out bytes.Buffer
	if err := writeAccountList(&out, accounts, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "differ only in case") {
		t.Errorf("no warning:\n%s", out.String())
	}
}

func contains(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}

// --- CA 9 ---------------------------------------------------------------------

func TestCA9_AddingTheSameAddressInAnotherCaseIsRefused(t *testing.T) {
	st := &fakeCredStore{accounts: []store.Account{
		{ID: 1, Email: "user@x.example", IMAPAppPassword: []byte("sealed:something")},
	}}
	ctx := context.Background()

	// `account add User@x` normalizes first, exactly as accountAdd does.
	for _, typed := range []string{"User@x.example", "USER@X.EXAMPLE", " user@x.example "} {
		err := refuseDuplicate(ctx, st, provision.NormalizeAddress(typed), false)
		if !errors.Is(err, errDuplicateAccount) {
			t.Fatalf("adding %q after user@x.example: got %v, want a duplicate refusal", typed, err)
		}
		if !strings.Contains(err.Error(), "rotate-credential") {
			t.Errorf("the refusal does not say what to do instead: %v", err)
		}
	}

	// A different mailbox is not a duplicate, and -replace is an explicit yes.
	if err := refuseDuplicate(ctx, st, "other@x.example", false); err != nil {
		t.Errorf("a new address was refused: %v", err)
	}
	if err := refuseDuplicate(ctx, st, "user@x.example", true); err != nil {
		t.Errorf("-replace was refused: %v", err)
	}

	// A legacy row stored in mixed case is found by the lower-case spelling.
	legacy := &fakeCredStore{accounts: []store.Account{
		{ID: 1, Email: "User@x.example", IMAPAppPassword: []byte("sealed:something")},
	}}
	if err := refuseDuplicate(ctx, legacy, "user@x.example", false); !errors.Is(err, errDuplicateAccount) {
		t.Errorf("a mixed-case legacy row was not recognized: %v", err)
	}

	// A row that never received a credential is an interrupted add, not a
	// duplicate: finishing it is allowed.
	pending := &fakeCredStore{accounts: []store.Account{{ID: 1, Email: "user@x.example"}}}
	if err := refuseDuplicate(ctx, pending, "user@x.example", false); err != nil {
		t.Errorf("an interrupted provisioning could not be finished: %v", err)
	}
}

// --- flags ----------------------------------------------------------------------

func TestParseAge(t *testing.T) {
	if d, err := parseAge("7d"); err != nil || d != defaultMinAge {
		t.Errorf("7d = %v, %v", d, err)
	}
	if d, err := parseAge("36h"); err != nil || d != 36*time.Hour {
		t.Errorf("36h = %v, %v", d, err)
	}
	for _, bad := range []string{"", "soon", "-1d", "-3h", "d"} {
		if _, err := parseAge(bad); err == nil {
			t.Errorf("parseAge(%q) succeeded", bad)
		}
	}
}

func TestSplitFlagsAcceptsEitherOrder(t *testing.T) {
	for _, args := range [][]string{
		{"user@x", "12", "-delete", "-min-age", "3d"},
		{"-delete", "-min-age", "3d", "user@x", "12"},
		{"user@x", "-min-age", "3d", "12", "-delete"},
	} {
		flags, positional := splitFlags(args)
		if strings.Join(positional, " ") != "user@x 12" {
			t.Errorf("%v: positional = %v", args, positional)
		}
		if !contains(flags, "-delete") || !contains(flags, "3d") {
			t.Errorf("%v: flags = %v", args, flags)
		}
	}
}

func TestCredentialCommandUsageErrors(t *testing.T) {
	cases := [][]string{
		{"account", "rotate-credential"},
		{"account", "rotate-credential", "a@b.c", "d@e.f"},
		{"account", "migrate-credentials", "extra"},
		{"account", "retire-app-password", "a@b.c"},
		{"account", "retire-app-password", "a@b.c", "12"},
		{"account", "retire-app-password", "a@b.c", "12", "-deactivate", "-delete"},
		{"account", "retire-app-password", "a@b.c", "twelve", "-delete"},
		{"account", "retire-app-password", "a@b.c", "12", "-delete", "-min-age", "soon"},
	}
	for _, args := range cases {
		code, _, stderr := runCLI(t, "", args...)
		if code != exitUsage {
			t.Errorf("%v: exit code %d, want %d (usage)\n%s", args, code, exitUsage, stderr)
		}
	}
}
