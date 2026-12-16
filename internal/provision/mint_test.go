package provision

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/crypto"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/store"
	"github.com/GrupoNU/moov/internal/submit"
)

// The acceptance criteria of docs/specs/L2-credential-lifecycle.md §6 that
// belong to the minting path, one group of tests per criterion and named so
// the mapping survives a refactor:
//
//	CA 1  TestCA1_*   scopes derive from the account's state
//	CA 2  TestCA2_*   two concurrent mints: one credential, no orphan
//	CA 3  TestCA3_*   a failure at every step leaves the old credential working
//	CA 4  TestCA4_*   the superseded credential is retired after the swap, and
//	                  only if Moov minted it
//	CA 9  TestCA9_*   addresses are normalized (the provisioning half)

const testMailbox = "user@example.com"

// fakeSMTPValidator records the submission configs it was asked to prove.
type fakeSMTPValidator struct {
	mu    sync.Mutex
	calls []submit.Config
	err   error
}

func (f *fakeSMTPValidator) ValidateSMTP(_ context.Context, cfg submit.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cfg)
	return f.err
}

func (f *fakeSMTPValidator) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeNudger struct {
	mu sync.Mutex
	n  int
}

func (f *fakeNudger) Nudge() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
}

// mintHarness is a harness with every validator installed and one account
// already provisioned on a Moov-minted credential (Mailcow id 100).
type mintHarness struct {
	*harness
	sieve  *fakeSieveValidator
	smtp   *fakeSMTPValidator
	nudger *fakeNudger
}

func newMintHarness(t *testing.T) *mintHarness {
	t.Helper()
	h := &mintHarness{
		harness: newHarness(t),
		sieve:   &fakeSieveValidator{},
		smtp:    &fakeSMTPValidator{},
		nudger:  &fakeNudger{},
	}
	h.p.cfg.SMTPHost = "postfix"
	h.p.WithSieveValidator(h.sieve).WithSMTPValidator(h.smtp).WithNudger(h.nudger)
	return h
}

// provisioned returns a mint harness whose account already runs on app
// password 100.
func provisioned(t *testing.T) *mintHarness {
	t.Helper()
	h := newMintHarness(t)
	res, err := h.p.Provision(context.Background(), Request{Email: testMailbox, Password: userPassword})
	if err != nil {
		t.Fatalf("seeding Provision: %v", err)
	}
	if res.AppPasswordID != 100 {
		t.Fatalf("seed app password id = %d, want 100", res.AppPasswordID)
	}
	return h
}

// snapshot is what "the account still works on its old credential" means: the
// sealed secret, the active registry row and Mailcow's live app passwords.
type snapshot struct {
	sealed []byte
	active []store.CredentialRecord
	live   []int64
}

func (h *mintHarness) snapshot(t *testing.T) snapshot {
	t.Helper()
	a, ok := h.store.account(testMailbox)
	if !ok {
		t.Fatal("the account is gone")
	}
	return snapshot{sealed: bytes.Clone(a.IMAPAppPassword), active: h.store.active(a.ID), live: h.api.liveIDs()}
}

func (h *mintHarness) assertUnchanged(t *testing.T, before snapshot) {
	t.Helper()
	after := h.snapshot(t)
	if !bytes.Equal(before.sealed, after.sealed) {
		t.Error("the stored secret changed although the mint failed")
	}
	if len(after.active) != 1 || len(before.active) != 1 ||
		*after.active[0].MailcowAppPasswordID != *before.active[0].MailcowAppPasswordID {
		t.Errorf("the active registry row changed: before %+v, after %+v", before.active, after.active)
	}
	if !slices.Equal(before.live, after.live) {
		t.Errorf("Mailcow's app passwords changed: before %v, after %v (an orphan, or the working one deleted)",
			before.live, after.live)
	}
	// And the secret that is still stored is still the one Mailcow holds.
	a, _ := h.store.account(testMailbox)
	if _, err := h.keyring.Open(a.IMAPAppPassword, crypto.AccountAAD(a.ID)); err != nil {
		t.Errorf("the stored secret no longer opens: %v", err)
	}
}

func hasSMTP(scopes []mailcow.Protocol) bool { return slices.Contains(scopes, mailcow.ProtocolSMTP) }

// --- CA 1 ---------------------------------------------------------------------

func TestCA1_DeriveScopes(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name        string
		account     store.Account
		withoutSMTP bool
		want        []mailcow.Protocol
		refused     bool
	}{
		{"normal", store.Account{State: store.AccountActive}, false, mailcow.MoovScopes(), false},
		{"paused is still a normal account", store.Account{State: store.AccountPaused}, false, mailcow.MoovScopes(), false},
		{"read-only", store.Account{State: store.AccountActive, ReadOnly: true}, false,
			[]mailcow.Protocol{mailcow.ProtocolIMAP, mailcow.ProtocolSieve}, false},
		{"normal, entering read-only", store.Account{State: store.AccountActive}, true,
			[]mailcow.Protocol{mailcow.ProtocolIMAP, mailcow.ProtocolSieve}, false},
		{"suspended", store.Account{State: store.AccountDisabled, Suspended: true}, false, nil, true},
		{"disabled", store.Account{State: store.AccountDisabled}, false, nil, true},
		{"deleting", store.Account{State: store.AccountDisabled, DeletingSince: &now}, false, nil, true},
		{"read-only and suspended", store.Account{State: store.AccountDisabled, ReadOnly: true, Suspended: true}, false, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DeriveScopes(tc.account, tc.withoutSMTP)
			if tc.refused {
				if !errors.Is(err, ErrAccountNotMintable) {
					t.Fatalf("got %v, %v; want ErrAccountNotMintable", got, err)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

// TestCA1_AReadOnlyAccountNeverReceivesSMTP is the regression the v1 spec
// would have shipped: every path that re-mints - a rotation, a migration, a
// human re-provisioning - asked for "the full scope set" and would have handed
// SMTP back to a mailbox whose lock IS the absence of SMTP.
func TestCA1_AReadOnlyAccountNeverReceivesSMTP(t *testing.T) {
	paths := map[string]func(h *mintHarness) (Result, error){
		"Reissue (rotate-credential, migrate-credentials)": func(h *mintHarness) (Result, error) {
			return h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
		},
		"Reissue asked for the read-only set again": func(h *mintHarness) (Result, error) {
			return h.p.Reissue(context.Background(), testMailbox, ReissueOptions{WithoutSMTP: true})
		},
		"Provision with the mailbox password": func(h *mintHarness) (Result, error) {
			return h.p.Provision(context.Background(), Request{Email: testMailbox, Password: userPassword})
		},
	}
	for name, run := range paths {
		t.Run(name, func(t *testing.T) {
			h := provisioned(t)
			h.store.mutate(testMailbox, func(a *store.Account) { a.ReadOnly = true })
			smtpProbesBefore := h.smtp.count()

			res, err := run(h)
			if err != nil {
				t.Fatalf("minting for a read-only account: %v", err)
			}
			if req := h.api.lastCreated(t); hasSMTP(req.Scopes) {
				t.Fatalf("Mailcow was asked for SMTP on a read-only account: %v", req.Scopes)
			}
			if hasSMTP(res.Scopes) {
				t.Errorf("the result claims SMTP: %v", res.Scopes)
			}
			active := h.store.active(res.Account.ID)
			if len(active) != 1 || slices.Contains(active[0].Scopes, store.ScopeSMTP) {
				t.Errorf("the registry records SMTP on a read-only account: %+v", active)
			}
			if h.smtp.count() != smtpProbesBefore {
				t.Error("submission was probed for a credential that does not carry SMTP")
			}
		})
	}
}

func TestCA1_ANormalAccountReceivesAllThree(t *testing.T) {
	h := provisioned(t)
	res, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if err != nil {
		t.Fatalf("Reissue: %v", err)
	}
	if !slices.Equal(ScopeNames(res.Scopes), []string{"imap", "smtp", "sieve"}) {
		t.Errorf("scopes = %v, want imap+smtp+sieve", ScopeNames(res.Scopes))
	}
}

// TestCA1_SuspendedDeletingAndDisabledAreRefused: nothing is minted, and
// Mailcow is not even asked.
func TestCA1_SuspendedDeletingAndDisabledAreRefused(t *testing.T) {
	now := time.Now()
	states := map[string]func(*store.Account){
		"suspended": func(a *store.Account) { a.Suspended = true; a.State = store.AccountDisabled },
		"disabled":  func(a *store.Account) { a.State = store.AccountDisabled },
		"deleting":  func(a *store.Account) { a.DeletingSince = &now; a.State = store.AccountDisabled },
	}
	for name, enter := range states {
		t.Run(name, func(t *testing.T) {
			h := provisioned(t)
			h.store.mutate(testMailbox, enter)
			before := h.snapshot(t)
			h.api.mu.Lock()
			h.api.calls = nil
			h.api.mu.Unlock()

			_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
			if !errors.Is(err, ErrAccountNotMintable) {
				t.Fatalf("got %v, want ErrAccountNotMintable", err)
			}
			if len(h.api.calls) != 0 {
				t.Errorf("Mailcow was called for a %s account: %v", name, h.api.calls)
			}
			h.assertUnchanged(t, before)
		})
	}
}

// TestCA1_TheStoreRefusesWhatTheStateForbids covers the race the derivation
// cannot: the account turns read-only AFTER its scopes were derived and BEFORE
// the swap. The store's own check refuses, and the minted credential is
// removed again.
func TestCA1_TheStoreRefusesWhatTheStateForbids(t *testing.T) {
	h := provisioned(t)
	before := h.snapshot(t)
	// The transition lands while the app password is being created.
	h.api.onCreate = func() {
		h.store.mutate(testMailbox, func(a *store.Account) { a.ReadOnly = true })
	}

	_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if !errors.Is(err, ErrAccountNotMintable) {
		t.Fatalf("got %v, want ErrAccountNotMintable", err)
	}
	h.assertUnchanged(t, before)
}

// --- CA 2 ---------------------------------------------------------------------

// TestCA2_TwoConcurrentMintsProduceOneCredential uses a barrier inside
// Mailcow's create: the first mint is held there, holding the per-account
// lock, while the second runs to completion. The second must be refused
// without minting; when the first is released there is exactly one active
// credential and nothing in Mailcow that the registry does not know.
func TestCA2_TwoConcurrentMintsProduceOneCredential(t *testing.T) {
	h := provisioned(t)

	inCreate := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h.api.onCreate = func() {
		once.Do(func() {
			close(inCreate)
			<-release
		})
	}

	type outcome struct {
		res Result
		err error
	}
	first := make(chan outcome, 1)
	go func() {
		res, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
		first <- outcome{res, err}
	}()

	select {
	case <-inCreate:
	case <-time.After(10 * time.Second):
		t.Fatal("the first mint never reached Mailcow")
	}

	// The second mint, while the first holds the lock.
	_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if !errors.Is(err, ErrMintInProgress) {
		t.Fatalf("the concurrent mint returned %v, want ErrMintInProgress", err)
	}

	close(release)
	var got outcome
	select {
	case got = <-first:
	case <-time.After(10 * time.Second):
		t.Fatal("the first mint never finished")
	}
	if got.err != nil {
		t.Fatalf("the first mint failed: %v", got.err)
	}

	// Exactly one mint reached Mailcow (plus the seed).
	if n := len(h.api.created); n != 2 {
		t.Errorf("Mailcow received %d creates in total, want 2 (the seed and ONE rotation)", n)
	}
	active := h.store.active(got.res.Account.ID)
	if len(active) != 1 {
		t.Fatalf("%d active credentials, want exactly 1: %+v", len(active), active)
	}
	// No orphan: the only app password left in Mailcow is the active one.
	if live := h.api.liveIDs(); len(live) != 1 || live[0] != *active[0].MailcowAppPasswordID {
		t.Errorf("Mailcow holds %v, the registry's active id is %d", live, *active[0].MailcowAppPasswordID)
	}

	// And the lock was released: a later rotation works.
	if _, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{}); err != nil {
		t.Fatalf("a rotation after the concurrent ones: %v", err)
	}
}

// TestCA2_ManyConcurrentMints is the same property without choreography, for
// the race detector: whatever interleaving happens, one active credential and
// no app password the registry does not account for.
func TestCA2_ManyConcurrentMints(t *testing.T) {
	h := provisioned(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
			if err != nil && !errors.Is(err, ErrMintInProgress) {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	a, _ := h.store.account(testMailbox)
	active := h.store.active(a.ID)
	if len(active) != 1 {
		t.Fatalf("%d active credentials, want 1", len(active))
	}
	if live := h.api.liveIDs(); len(live) != 1 || live[0] != *active[0].MailcowAppPasswordID {
		t.Errorf("Mailcow holds %v; the registry's active id is %d", live, *active[0].MailcowAppPasswordID)
	}
}

// --- CA 3 ---------------------------------------------------------------------

// TestCA3_AFailureAtEveryStepLeavesTheOldCredentialWorking injects a failure
// at each step of §4.2 before the swap commits. After every one of them the
// account holds the same sealed secret, the registry names the same active
// credential, and Mailcow holds exactly the app passwords it held before: the
// just-minted one was removed, the working one was not.
func TestCA3_AFailureAtEveryStepLeavesTheOldCredentialWorking(t *testing.T) {
	boom := errors.New("injected failure")
	steps := []struct {
		name   string
		inject func(h *mintHarness)
	}{
		{"1 reading the account", func(h *mintHarness) { h.store.getErr = boom }},
		{"2 reading the mailbox", func(h *mintHarness) { h.api.mailboxErr = boom }},
		{"2 the mailbox is inactive", func(h *mintHarness) {
			mustDecode(t, &h.api.mailbox, `{"username":"user@example.com","domain":"example.com","active":0}`)
		}},
		{"2 reading the domain", func(h *mintHarness) { h.api.domainErr = boom }},
		{"3 taking the lock", func(h *mintHarness) { h.store.lockErr = boom }},
		{"3 the lock is held", func(h *mintHarness) { h.store.lockErr = store.ErrCredentialMintBusy }},
		{"4 creating the app password", func(h *mintHarness) { h.api.createErr = boom }},
		{"5 the IMAP proof", func(h *mintHarness) { h.validator.err = ErrInvalidCredentials }},
		{"5 the IMAP proof, server unreachable", func(h *mintHarness) { h.validator.err = boom }},
		{"5 the ManageSieve proof", func(h *mintHarness) { h.sieve.err = ErrSieveAccessMissing }},
		{"5 the SMTP proof", func(h *mintHarness) { h.smtp.err = ErrSMTPAccessMissing }},
		{"6 the swap transaction", func(h *mintHarness) { h.store.setErr = boom }},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			h := provisioned(t)
			before := h.snapshot(t)
			nudges := h.nudger.n
			step.inject(h)

			_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
			if err == nil {
				t.Fatal("the mint succeeded despite the injected failure")
			}
			if errors.Is(err, ErrOrphanedAppPassword) {
				t.Errorf("an orphan was reported although the clean-up could run: %v", err)
			}
			h.assertUnchanged(t, before)
			if h.nudger.n != nudges {
				t.Error("the daemon was nudged for a mint that did not happen")
			}

			// And it is recoverable: with the failure gone, the next mint works.
			h.store.getErr, h.store.lockErr, h.store.setErr = nil, nil, nil
			h.api.mailboxErr, h.api.domainErr, h.api.createErr = nil, nil, nil
			mustDecode(t, &h.api.mailbox, `{"username":"user@example.com","domain":"example.com","active":1}`)
			h.validator.err, h.sieve.err, h.smtp.err = nil, nil, nil
			if _, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{}); err != nil {
				t.Fatalf("the mint after the failure was cleared: %v", err)
			}
		})
	}
}

// TestCA3_AnOrphanThatCannotBeCleanedIsNamed: the one outcome that must never
// be silent. The account is still on its old credential; the error names the
// app password an operator has to remove.
func TestCA3_AnOrphanThatCannotBeCleanedIsNamed(t *testing.T) {
	h := provisioned(t)
	a, _ := h.store.account(testMailbox)
	sealedBefore := bytes.Clone(a.IMAPAppPassword)
	h.store.setErr = errors.New("the database went away")
	h.api.deleteErr = errors.New("mailcow is down too")

	_, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if !errors.Is(err, ErrOrphanedAppPassword) {
		t.Fatalf("got %v, want ErrOrphanedAppPassword", err)
	}
	for _, want := range []string{"101", "moov-webmail-test", testMailbox} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %q: %v", want, err)
		}
	}
	a, _ = h.store.account(testMailbox)
	if !bytes.Equal(sealedBefore, a.IMAPAppPassword) {
		t.Error("the stored secret changed")
	}
}

// TestCA3_AFailedRetirementDoesNotUndoTheMint is step 7's failure, which is
// AFTER the commit: the account is on the new, proven credential, and the old
// one is still in Mailcow - known to the registry as superseded, so it is not
// an orphan and `retire-app-password` can finish the job.
func TestCA3_AFailedRetirementDoesNotUndoTheMint(t *testing.T) {
	h := provisioned(t)
	h.api.onCreate = func() {
		// Only the retirement fails: the create already happened.
		h.api.mu.Lock()
		h.api.deleteErr = errors.New("mailcow stopped answering")
		h.api.mu.Unlock()
	}

	res, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if err != nil {
		t.Fatalf("a failed retirement failed the mint: %v", err)
	}
	if res.SupersededRetired || res.RetireErr == nil {
		t.Errorf("the result hides the failed retirement: retired=%t err=%v", res.SupersededRetired, res.RetireErr)
	}
	rows := h.store.rows(res.Account.ID)
	states := map[int64]string{}
	for _, r := range rows {
		states[*r.MailcowAppPasswordID] = r.State
	}
	if states[100] != store.CredentialRowSuperseded || states[101] != store.CredentialRowActive {
		t.Errorf("registry states = %v, want 100 superseded and 101 active", states)
	}
	if h.nudger.n == 0 {
		t.Error("the daemon was not nudged although the credential changed")
	}
}

// --- CA 4 ---------------------------------------------------------------------

// TestCA4_TheSupersededCredentialIsRetiredAfterTheSwap pins the ORDER. The
// previous read-only flow deleted the old app password before it recorded the
// new id; a failure of that write left the live credential with no recorded
// owner.
func TestCA4_TheSupersededCredentialIsRetiredAfterTheSwap(t *testing.T) {
	h := provisioned(t)
	h.api.mu.Lock()
	h.api.calls = nil
	h.api.mu.Unlock()
	h.store.mu.Lock()
	h.store.calls = nil
	h.store.mu.Unlock()

	origDeleteCalls := h.api.deleteCall

	res, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if err != nil {
		t.Fatalf("Reissue: %v", err)
	}
	if !res.SupersededRetired || res.Superseded == nil || *res.Superseded.MailcowAppPasswordID != 100 {
		t.Fatalf("the old credential was not reported retired: %+v", res)
	}
	if h.api.deleteCall != origDeleteCalls+1 {
		t.Errorf("Mailcow received %d deletes, want exactly 1", h.api.deleteCall-origDeleteCalls)
	}
	if live := h.api.liveIDs(); len(live) != 1 || live[0] != 101 {
		t.Errorf("Mailcow holds %v, want only the new credential 101", live)
	}
	states := map[int64]string{}
	for _, r := range h.store.rows(res.Account.ID) {
		states[*r.MailcowAppPasswordID] = r.State
	}
	if states[100] != store.CredentialRowRetired || states[101] != store.CredentialRowActive {
		t.Errorf("registry states = %v, want 100 retired and 101 active", states)
	}

	// The shape of a successful mint: exactly one delete, of the OLD id, and
	// it is the last Mailcow call. That it comes after the swap COMMITTED is
	// proven causally by TestCA4_RetirementWaitsForTheCommit below.
	wantStore := []string{"TryLockCredentialMint", "SwapCredential", "SetCredentialState"}
	if !slices.Equal(h.store.calls, wantStore) {
		t.Errorf("store calls = %v, want %v", h.store.calls, wantStore)
	}
	wantAPI := []string{"GetMailbox", "GetDomain", "GetPasswordPolicy", "CreateAppPassword", "DeleteAppPassword(100)"}
	if !slices.Equal(h.api.calls, wantAPI) {
		t.Errorf("Mailcow calls = %v, want %v", h.api.calls, wantAPI)
	}
}

// TestCA4_RetirementWaitsForTheCommit proves the order causally rather than
// by transcript: when the swap fails, the old credential is NOT deleted.
func TestCA4_RetirementWaitsForTheCommit(t *testing.T) {
	h := provisioned(t)
	h.store.setErr = errors.New("commit failed")

	if _, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{}); err == nil {
		t.Fatal("the mint succeeded despite a failed swap")
	}
	if !slices.Contains(h.api.liveIDs(), int64(100)) {
		t.Fatal("the working credential was deleted although the swap never committed")
	}
}

// TestCA4_AnOperatorCredentialIsNeverRetiredByMoov is decision A-5: Moov
// deletes only what Moov minted. An operator's app password may be what a
// person types to sign in, or what their phone uses.
func TestCA4_AnOperatorCredentialIsNeverRetiredByMoov(t *testing.T) {
	h := newMintHarness(t)
	const operatorSecret = "TEST-OPERATOR-APP-PASSWORD-0001" // secret-guard:allow — test fixture
	// The operator's app password exists in Mailcow as id 7.
	h.api.live[7] = testMailbox
	if _, err := h.p.Provision(context.Background(), Request{Email: testMailbox, AppPassword: operatorSecret}); err != nil {
		t.Fatalf("registering the operator's credential: %v", err)
	}
	a, _ := h.store.account(testMailbox)
	if active := h.store.active(a.ID); len(active) != 1 || active[0].Source != store.CredentialSourceOperator ||
		active[0].MailcowAppPasswordID != nil {
		t.Fatalf("the operator's credential was not recorded as such: %+v", active)
	}

	res, err := h.p.Reissue(context.Background(), testMailbox, ReissueOptions{})
	if err != nil {
		t.Fatalf("Reissue: %v", err)
	}
	if res.SupersededRetired {
		t.Error("the result claims the operator's credential was retired")
	}
	if h.api.deleteCall != 0 {
		t.Errorf("Mailcow received %d deletes; Moov must not delete a credential it did not mint", h.api.deleteCall)
	}
	if !slices.Contains(h.api.liveIDs(), int64(7)) {
		t.Error("the operator's app password was deleted")
	}
	if res.Superseded == nil || res.Superseded.Source != store.CredentialSourceOperator {
		t.Errorf("the superseded credential is not reported: %+v", res.Superseded)
	}
}

// --- the proof, and the registry row ------------------------------------------

func TestMintProvesEveryProtocolWithTheMintedSecret(t *testing.T) {
	h := newMintHarness(t)
	res, err := h.p.Provision(context.Background(), Request{Email: testMailbox, Password: userPassword})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	minted := h.api.lastCreated(t).Password

	// IMAP twice: the human proof with the user's password, then the minted
	// secret. The second is what proves the credential Moov will actually use.
	if n := len(h.validator.calls); n != 2 {
		t.Fatalf("IMAP validations = %d, want 2 (the user's password, then the minted secret)", n)
	}
	if h.validator.calls[0].Password != userPassword || h.validator.calls[1].Password != minted {
		t.Error("the IMAP proofs did not use, in order, the user's password and the minted secret")
	}
	if len(h.sieve.calls) != 1 || h.sieve.calls[0].Password != minted {
		t.Error("ManageSieve was not proven with the minted secret")
	}
	if len(h.smtp.calls) != 1 || h.smtp.calls[0].Password != minted {
		t.Fatal("submission was not proven with the minted secret")
	}
	if got := h.smtp.calls[0]; got.Host != "postfix" || got.Port != 587 || got.TLSServerName != "mail.example.com" ||
		got.Username != testMailbox {
		t.Errorf("submission endpoint = %s:%d as %s (cert %s)", got.Host, got.Port, got.Username, got.TLSServerName)
	}

	// The registry row, written with the secret.
	active := h.store.active(res.Account.ID)
	if len(active) != 1 {
		t.Fatalf("%d active rows, want 1", len(active))
	}
	row := active[0]
	if row.Source != store.CredentialSourceMoov || row.MailcowAppPasswordID == nil || *row.MailcowAppPasswordID != res.AppPasswordID ||
		row.Mailbox != testMailbox || row.Name != "moov-webmail-test" || row.VerifiedAt == nil ||
		!slices.Equal(row.Scopes, []string{"imap", "smtp", "sieve"}) {
		t.Errorf("registry row = %+v", row)
	}
	a, _ := h.store.account(testMailbox)
	if a.MailcowAppPasswordID == nil || *a.MailcowAppPasswordID != res.AppPasswordID {
		t.Error("accounts.mailcow_app_password_id was not written with the secret")
	}
	if h.nudger.n != 1 {
		t.Errorf("nudges = %d, want 1", h.nudger.n)
	}
	// The minted secret is in neither the logs nor the store's plaintext.
	assertAbsent(t, "log output", h.logs.Bytes(), minted)
	assertAbsent(t, "store writes", h.store.allWrittenBytes(), minted)
}

func TestMintUsesThePasswordPolicyWhenMailcowExposesIt(t *testing.T) {
	h := newMintHarness(t)
	h.api.policy = mailcow.PasswordPolicy{Length: 40, Chars: true, LowerUpper: true, Numbers: true, SpecialChars: true}
	if _, err := h.p.Provision(context.Background(), Request{Email: testMailbox, Password: userPassword}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if pw := h.api.lastCreated(t).Password; !h.api.policy.Satisfies(pw) {
		t.Errorf("the generated password (%d chars) does not satisfy the installation's policy", len(pw))
	}

	// A Mailcow that does not expose the policy is not a reason to fail.
	h2 := newMintHarness(t)
	h2.api.policyErr = errors.New("not found")
	if _, err := h2.p.Provision(context.Background(), Request{Email: testMailbox, Password: userPassword}); err != nil {
		t.Fatalf("Provision without a readable policy: %v", err)
	}
}

func TestReissueRefusesAnUnknownAddress(t *testing.T) {
	h := newMintHarness(t)
	_, err := h.p.Reissue(context.Background(), "nobody@example.com", ReissueOptions{})
	if !errors.Is(err, ErrNotProvisioned) {
		t.Fatalf("got %v, want ErrNotProvisioned", err)
	}
	if len(h.store.accounts) != 0 || len(h.api.created) != 0 {
		t.Error("Reissue created something for an address that has no account")
	}
}

// --- manual mode (A-7) ----------------------------------------------------------

func TestOperatorCredentialIsProvenOnAllThreeAndLabelled(t *testing.T) {
	h := newMintHarness(t)
	const secret = "TEST-OPERATOR-APP-PASSWORD-0002" // secret-guard:allow — test fixture

	res, err := h.p.Provision(context.Background(), Request{Email: testMailbox, AppPassword: secret})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(h.sieve.calls) != 1 || len(h.smtp.calls) != 1 || h.smtp.calls[0].Password != secret {
		t.Errorf("proofs: sieve=%d smtp=%d; want one each, with the operator's secret", len(h.sieve.calls), len(h.smtp.calls))
	}
	if len(h.api.calls) != 0 {
		t.Errorf("manual mode called the Mailcow API: %v", h.api.calls)
	}
	if res.Source != store.CredentialSourceOperator || !slices.Equal(ScopeNames(res.Scopes), []string{"imap", "smtp", "sieve"}) {
		t.Errorf("result = source %q scopes %v", res.Source, ScopeNames(res.Scopes))
	}
	active := h.store.active(res.Account.ID)
	if len(active) != 1 || active[0].Source != store.CredentialSourceOperator || active[0].MailcowAppPasswordID != nil {
		t.Errorf("registry row = %+v, want one operator row with no Mailcow id", active)
	}
}

func TestOperatorCredentialWithoutSMTPIsRefusedOnANormalAccount(t *testing.T) {
	h := newMintHarness(t)
	h.smtp.err = ErrSMTPAccessMissing
	_, err := h.p.Provision(context.Background(), Request{Email: testMailbox, AppPassword: "TEST-NO-SMTP-APP-PASSWORD"}) // secret-guard:allow — test fixture
	if !errors.Is(err, ErrSMTPAccessMissing) {
		t.Fatalf("got %v, want ErrSMTPAccessMissing", err)
	}
	if len(h.store.accounts) != 0 {
		t.Error("an account was left behind for a refused credential")
	}
}

// TestOperatorCredentialThatCanSendIsRefusedOnAReadOnlyAccount: manual mode
// must not be the way around A-2. A read-only account's lock is the absence
// of SMTP, so an app password that CAN send is refused for it.
func TestOperatorCredentialThatCanSendIsRefusedOnAReadOnlyAccount(t *testing.T) {
	h := provisioned(t)
	h.store.mutate(testMailbox, func(a *store.Account) { a.ReadOnly = true })
	before := h.snapshot(t)

	_, err := h.p.Provision(context.Background(), Request{Email: testMailbox, AppPassword: "TEST-FULL-SCOPE-APP-PASSWORD"}) // secret-guard:allow — test fixture
	if !errors.Is(err, ErrCredentialTooBroad) {
		t.Fatalf("got %v, want ErrCredentialTooBroad", err)
	}
	h.assertUnchanged(t, before)

	// One that submission refuses is exactly what a read-only account needs.
	h.smtp.err = ErrSMTPAccessMissing
	res, err := h.p.Provision(context.Background(), Request{Email: testMailbox, AppPassword: "TEST-IMAP-SIEVE-APP-PASSWORD"}) // secret-guard:allow — test fixture
	if err != nil {
		t.Fatalf("a credential without SMTP was refused for a read-only account: %v", err)
	}
	if hasSMTP(res.Scopes) {
		t.Errorf("scopes = %v", res.Scopes)
	}
}

// --- CA 9 ---------------------------------------------------------------------

// TestCA9_AddressesAreNormalized: `User@Example.COM` and `user@example.com`
// are one account. The second provisioning finds the first one's row, whatever
// case either was typed in, and Mailcow is addressed in lower case.
func TestCA9_AddressesAreNormalized(t *testing.T) {
	h := newMintHarness(t)

	first, err := h.p.Provision(context.Background(), Request{Email: "  User@Example.COM ", Password: userPassword})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if first.Account.Email != testMailbox {
		t.Errorf("stored address = %q, want lower case", first.Account.Email)
	}
	if got := h.api.lastCreated(t).Mailbox; got != testMailbox {
		t.Errorf("Mailcow was addressed as %q", got)
	}
	if got := h.validator.calls[0].Username; got != testMailbox {
		t.Errorf("IMAP login as %q", got)
	}

	second, err := h.p.Provision(context.Background(), Request{Email: "USER@example.com", Password: userPassword})
	if err != nil {
		t.Fatalf("second Provision: %v", err)
	}
	if second.Account.ID != first.Account.ID || len(h.store.accounts) != 1 {
		t.Errorf("a second account was created for the same mailbox in another case (%d accounts)", len(h.store.accounts))
	}

	// A row that predates normalization is found too, not duplicated.
	legacy := newMintHarness(t)
	legacy.store.accounts["Legacy@Example.com"] = store.Account{ID: 9, Email: "Legacy@Example.com", State: store.AccountActive}
	res, err := legacy.p.Provision(context.Background(), Request{Email: "legacy@example.com", Password: userPassword})
	if err != nil {
		t.Fatalf("Provision over a legacy row: %v", err)
	}
	if res.Account.ID != 9 || len(legacy.store.accounts) != 1 {
		t.Errorf("the legacy row was duplicated: %+v", legacy.store.accounts)
	}
}
