package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/provision"
	"github.com/GrupoNU/moov/internal/store"
)

// The regression test of acceptance criterion 1 of
// docs/specs/L2-credential-lifecycle.md against M1's read-only flow.
//
// The other tests of this package drive the Service against a fake
// Provisioner, which is right for the state machine and proves nothing about
// the credential. Here the Service is wired to the REAL provision.Provisioner
// - the one minting path - over doubles of Mailcow and the store, so what is
// asserted is what Mailcow is actually asked for and in which order:
//
//   - the read-only transition mints a credential WITHOUT SMTP;
//   - the old, SMTP-capable app password is deleted, and only AFTER the new
//     secret and its registry row were stored (the previous order deleted
//     first and recorded second);
//   - once read-only, NOTHING that re-mints gives SMTP back - which is the
//     regression every reviewer of the v1 spec found;
//   - a suspended account is never minted for;
//   - a failure leaves the account on its old credential, not half-locked.

// transcript is the shared, ordered record of what both doubles were asked.
type transcript struct {
	mu    sync.Mutex
	steps []string
}

func (tr *transcript) add(step string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.steps = append(tr.steps, step)
}

func (tr *transcript) index(step string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Index(tr.steps, step)
}

func (tr *transcript) all() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.steps)
}

// mintMailcow is fakeMailcow plus the app-password half of the API, keeping
// the app passwords LIVE on each mailbox.
type mintMailcow struct {
	*fakeMailcow
	tr *transcript

	mu        sync.Mutex
	live      map[int64]string
	created   []mailcow.CreateAppPasswordRequest
	nextID    int64
	createErr error
}

func (m *mintMailcow) GetDomain(_ context.Context, domain string) (mailcow.Domain, error) {
	if err := m.record("GetDomain"); err != nil {
		return mailcow.Domain{}, err
	}
	return mailcow.Domain{Name: domain, Active: 1}, nil
}

func (m *mintMailcow) GetPasswordPolicy(context.Context) (mailcow.PasswordPolicy, error) {
	return mailcow.PasswordPolicy{}, m.record("GetPasswordPolicy")
}

func (m *mintMailcow) CreateAppPassword(_ context.Context, req mailcow.CreateAppPasswordRequest) (mailcow.AppPassword, error) {
	if err := m.record("CreateAppPassword"); err != nil {
		return mailcow.AppPassword{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.created = append(m.created, req)
	if m.createErr != nil {
		return mailcow.AppPassword{}, m.createErr
	}
	id := m.nextID
	m.nextID++
	m.live[id] = req.Mailbox
	m.tr.add(fmt.Sprintf("mailcow:create(%d)", id))
	return mailcow.AppPassword{ID: id, Name: fmt.Sprintf("moov-webmail-%d", id), Mailbox: req.Mailbox}, nil
}

func (m *mintMailcow) DeleteAppPassword(_ context.Context, mailbox string, id int64) error {
	if err := m.record("DeleteAppPassword"); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner, ok := m.live[id]; !ok || owner != mailbox {
		return fmt.Errorf("%w: id %d", mailcow.ErrAppPasswordNotOfMailbox, id)
	}
	delete(m.live, id)
	m.tr.add(fmt.Sprintf("mailcow:delete(%d)", id))
	return nil
}

func (m *mintMailcow) liveIDs() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0, len(m.live))
	for id := range m.live {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (m *mintMailcow) lastScopes(t *testing.T) []mailcow.Protocol {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.created) == 0 {
		t.Fatal("no app password was created")
	}
	return m.created[len(m.created)-1].Scopes
}

// mintStore is fakeStore plus the credential registry and the minting lock.
type mintStore struct {
	*fakeStore
	tr *transcript

	regMu    sync.Mutex
	registry []store.CredentialRecord
	locked   map[int64]bool
	swapErr  error
}

func (s *mintStore) GetAccountByEmailFold(ctx context.Context, email string) (store.Account, error) {
	return s.GetAccountByEmail(ctx, strings.ToLower(email))
}

func (s *mintStore) CreateAccount(_ context.Context, a store.Account) (store.Account, error) {
	return s.put(a), nil
}

func (s *mintStore) TryLockCredentialMint(_ context.Context, id int64) (func(), error) {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	if s.locked[id] {
		return nil, store.ErrCredentialMintBusy
	}
	s.locked[id] = true
	return func() {
		s.regMu.Lock()
		defer s.regMu.Unlock()
		delete(s.locked, id)
	}, nil
}

func (s *mintStore) SwapCredential(_ context.Context, p store.SwapCredentialParams) (*store.CredentialRecord, error) {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	if s.swapErr != nil {
		return nil, s.swapErr
	}
	var refused bool
	err := s.mutate(p.AccountID, func(a *store.Account) {
		if a.DeletingSince != nil || a.Suspended || a.State == store.AccountDisabled ||
			(a.ReadOnly && slices.Contains(p.Record.Scopes, store.ScopeSMTP)) {
			refused = true
			return
		}
		a.IMAPUsername, a.IMAPAppPassword = p.Username, p.Sealed
		a.MailcowAppPasswordID = p.Record.MailcowAppPasswordID
	})
	if err != nil {
		return nil, err
	}
	if refused {
		return nil, store.ErrCredentialRefused
	}
	var previous *store.CredentialRecord
	for i := range s.registry {
		if s.registry[i].AccountID == p.AccountID && s.registry[i].State == store.CredentialRowActive {
			s.registry[i].State = store.CredentialRowSuperseded
			prev := s.registry[i]
			previous = &prev
		}
	}
	row := p.Record
	row.AccountID, row.State = p.AccountID, store.CredentialRowActive
	s.registry = append(s.registry, row)
	s.tr.add(fmt.Sprintf("store:swap(%d)", *row.MailcowAppPasswordID))
	return previous, nil
}

func (s *mintStore) SetCredentialState(_ context.Context, accountID, appPasswordID int64, state string) error {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	for i := range s.registry {
		r := &s.registry[i]
		if r.AccountID == accountID && *r.MailcowAppPasswordID == appPasswordID && r.State != store.CredentialRowActive {
			r.State = state
			return nil
		}
	}
	return store.ErrNotFound
}

func (s *mintStore) states(accountID int64) map[int64]string {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	out := map[int64]string{}
	for _, r := range s.registry {
		if r.AccountID == accountID {
			out[*r.MailcowAppPasswordID] = r.State
		}
	}
	return out
}

type okIMAP struct{}

func (okIMAP) Validate(context.Context, imap.Config) error { return nil }

type plainSealer struct{}

func (plainSealer) Seal(plaintext, _ []byte) ([]byte, error) {
	return append([]byte("sealed:"), plaintext...), nil
}

// realMintHarness is the Service over the real minting path.
type realMintHarness struct {
	svc     *Service
	prov    *provision.Provisioner
	mailcow *mintMailcow
	store   *mintStore
	tr      *transcript
	account store.Account
	address string
}

// newRealMintHarness seeds one API-managed account running on Moov-minted app
// password 100, with imap+smtp+sieve.
func newRealMintHarness(t *testing.T) *realMintHarness {
	t.Helper()
	tr := &transcript{}
	mc := &mintMailcow{fakeMailcow: newFakeMailcow(), tr: tr, live: map[int64]string{}, nextID: 200}
	st := &mintStore{fakeStore: newFakeStore(), tr: tr, locked: map[int64]bool{}}

	prov, err := provision.New(provision.Config{IMAPHost: "dovecot"}, okIMAP{}, mc, plainSealer{}, st, discardLogger())
	if err != nil {
		t.Fatalf("provision.New: %v", err)
	}
	svc, err := New(Config{
		Now:    func() time.Time { return time.Unix(1700000500, 0).UTC() },
		Logger: discardLogger(),
	}, mc, st, prov, &fakeRevoker{}, nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	address := "retained@" + testDomain
	oldID := int64(100)
	account := st.put(store.Account{
		Email: address, State: store.AccountActive, CredentialState: store.CredentialActive,
		IMAPAppPassword: []byte("sealed:old"), MailcowAppPasswordID: &oldID, APIManaged: true,
	})
	st.registry = append(st.registry, store.CredentialRecord{
		AccountID: account.ID, MailcowAppPasswordID: &oldID, Mailbox: address,
		Scopes: []string{"imap", "smtp", "sieve"}, Source: store.CredentialSourceMoov, State: store.CredentialRowActive,
	})
	mc.live[oldID] = address
	mc.mailboxes[address] = mailcow.Mailbox{Username: address, Active: 1}

	return &realMintHarness{svc: svc, prov: prov, mailcow: mc, store: st, tr: tr, account: account, address: address}
}

func TestM1e_ReadOnlyThroughTheRealMintingPath(t *testing.T) {
	t.Parallel()
	h := newRealMintHarness(t)
	ctx := context.Background()

	acct, err := h.svc.ReadOnly(ctx, testCall(), h.address)
	if err != nil {
		t.Fatalf("ReadOnly: %v", err)
	}
	if !acct.ReadOnly {
		t.Fatal("the account is not read-only")
	}

	// The credential Mailcow was asked for carries no SMTP.
	if scopes := h.mailcow.lastScopes(t); slices.Contains(scopes, mailcow.ProtocolSMTP) ||
		!slices.Contains(scopes, mailcow.ProtocolIMAP) || !slices.Contains(scopes, mailcow.ProtocolSieve) {
		t.Fatalf("the read-only credential was minted with %v, want imap+sieve", scopes)
	}

	// The old, SMTP-capable app password is gone; only the new one is left.
	if live := h.mailcow.liveIDs(); !slices.Equal(live, []int64{200}) {
		t.Errorf("Mailcow holds %v, want only the new credential 200", live)
	}
	if states := h.store.states(h.account.ID); states[100] != store.CredentialRowRetired || states[200] != store.CredentialRowActive {
		t.Errorf("registry = %v, want 100 retired and 200 active", states)
	}

	// THE ORDER: stored first, deleted second.
	swap, del := h.tr.index("store:swap(200)"), h.tr.index("mailcow:delete(100)")
	if swap < 0 || del < 0 || del < swap {
		t.Errorf("the old app password was deleted before the new one was stored: %v", h.tr.all())
	}
}

// TestM1e_NothingGivesSMTPBackToAReadOnlyAccount: after the lock, every
// re-mint - a rotation, a migration, whatever asks - is derived from the
// account's state and comes out without SMTP.
func TestM1e_NothingGivesSMTPBackToAReadOnlyAccount(t *testing.T) {
	t.Parallel()
	h := newRealMintHarness(t)
	ctx := context.Background()
	if _, err := h.svc.ReadOnly(ctx, testCall(), h.address); err != nil {
		t.Fatalf("ReadOnly: %v", err)
	}

	// What `moovctl account rotate-credential` and `migrate-credentials` call.
	res, err := h.prov.Reissue(ctx, h.address, provision.ReissueOptions{})
	if err != nil {
		t.Fatalf("rotating a read-only account: %v", err)
	}
	if slices.Contains(h.mailcow.lastScopes(t), mailcow.ProtocolSMTP) || slices.Contains(res.Scopes, mailcow.ProtocolSMTP) {
		t.Fatalf("a rotation gave SMTP back to a read-only account: %v", h.mailcow.lastScopes(t))
	}
	// And no app password with SMTP survives anywhere on the mailbox.
	if live := h.mailcow.liveIDs(); !slices.Equal(live, []int64{201}) {
		t.Errorf("Mailcow holds %v, want only 201", live)
	}
}

func TestM1e_ASuspendedAccountIsNeverMintedFor(t *testing.T) {
	t.Parallel()
	h := newRealMintHarness(t)
	ctx := context.Background()
	if _, err := h.svc.Suspend(ctx, testCall(), h.address); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	// Directly, and through the read-only transition (same wire as before:
	// a 502, which is what a suspended mailbox answered when the re-issue's
	// IMAP proof failed against it).
	if _, err := h.prov.Reissue(ctx, h.address, provision.ReissueOptions{}); !errors.Is(err, provision.ErrAccountNotMintable) {
		t.Fatalf("Reissue on a suspended account = %v, want ErrAccountNotMintable", err)
	}
	if _, err := h.svc.ReadOnly(ctx, testCall(), h.address); !errors.Is(err, ErrUpstreamRefused) {
		t.Fatalf("ReadOnly on a suspended account = %v, want ErrUpstreamRefused", err)
	}
	if len(h.mailcow.created) != 0 {
		t.Errorf("%d app passwords were minted for a suspended account", len(h.mailcow.created))
	}
	if live := h.mailcow.liveIDs(); !slices.Equal(live, []int64{100}) {
		t.Errorf("Mailcow holds %v, want the untouched 100", live)
	}
}

// TestM1e_AFailedReadOnlyLeavesTheAccountAsItWas: the swap fails after the
// new app password was minted. The account must not be marked read-only (the
// flag never claims a lock the credential does not enforce), the old
// credential must still be there, and the new one must not.
func TestM1e_AFailedReadOnlyLeavesTheAccountAsItWas(t *testing.T) {
	t.Parallel()
	h := newRealMintHarness(t)
	ctx := context.Background()
	h.store.swapErr = errors.New("the database went away")

	if _, err := h.svc.ReadOnly(ctx, testCall(), h.address); err == nil {
		t.Fatal("ReadOnly succeeded although the credential could not be stored")
	}
	a, err := h.store.GetAccountByEmail(ctx, h.address)
	if err != nil {
		t.Fatal(err)
	}
	if a.ReadOnly {
		t.Error("the account is marked read-only although its credential still carries SMTP")
	}
	if string(a.IMAPAppPassword) != "sealed:old" {
		t.Error("the stored secret changed")
	}
	if live := h.mailcow.liveIDs(); !slices.Equal(live, []int64{100}) {
		t.Errorf("Mailcow holds %v, want only the old credential 100 (no orphan, nothing deleted)", live)
	}

	// With the store back, the transition completes.
	h.store.swapErr = nil
	if _, err := h.svc.ReadOnly(ctx, testCall(), h.address); err != nil {
		t.Fatalf("ReadOnly after the failure cleared: %v", err)
	}
}

// TestM1e_ConcurrentReadOnlyIsRetryable: the loser of the minting lock gets a
// 503 (nothing changed, retry), never a second credential.
func TestM1e_ConcurrentReadOnlyIsRetryable(t *testing.T) {
	t.Parallel()
	h := newRealMintHarness(t)
	release, err := h.store.TryLockCredentialMint(context.Background(), h.account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ReadOnly(context.Background(), testCall(), h.address); !errors.Is(err, ErrUpstreamUnavailable) {
		t.Fatalf("ReadOnly while another mint holds the lock = %v, want ErrUpstreamUnavailable", err)
	}
	if len(h.mailcow.created) != 0 {
		t.Error("a credential was minted while the lock was held")
	}
	release()
	if _, err := h.svc.ReadOnly(context.Background(), testCall(), h.address); err != nil {
		t.Fatalf("ReadOnly after the lock was released: %v", err)
	}
}
