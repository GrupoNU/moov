package credcheck_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/sieve"
	"github.com/GrupoNU/moov/internal/store"
)

// ---- doubles -----------------------------------------------------------

const testEmail = "moov-test@example.test"

type fakeRegistry struct {
	reg   credcheck.Registered
	found bool
	err   error
}

func (f *fakeRegistry) Registered(context.Context, int64) (credcheck.Registered, bool, error) {
	return f.reg, f.found, f.err
}

// fakeMailcow is the read-only API double. Every call is counted, and any
// write would not even compile: the interface has none.
type fakeMailcow struct {
	mu       sync.Mutex
	down     error // returned by every call when set
	mailbox  mailcow.Mailbox
	noBox    bool
	appPws   []mailcow.AppPassword
	calls    int
	keyCalls int
}

func (f *fakeMailcow) ValidateKey(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.keyCalls++
	return f.down
}

func (f *fakeMailcow) GetMailbox(_ context.Context, mb string) (mailcow.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down != nil {
		return mailcow.Mailbox{}, f.down
	}
	if f.noBox {
		return mailcow.Mailbox{}, fmt.Errorf("%w: mailbox %q", mailcow.ErrNotFound, mb)
	}
	return f.mailbox, nil
}

func (f *fakeMailcow) ListAppPasswords(context.Context, string) ([]mailcow.AppPassword, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down != nil {
		return nil, f.down
	}
	return f.appPws, nil
}

func (f *fakeMailcow) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeAccounts struct {
	mu     sync.Mutex
	acct   store.Account
	writes []store.CredentialState
}

func (f *fakeAccounts) GetAccount(_ context.Context, id int64) (store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != f.acct.ID {
		return store.Account{}, store.ErrNotFound
	}
	return f.acct, nil
}

func (f *fakeAccounts) ListAccounts(context.Context) ([]store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []store.Account{f.acct}, nil
}

func (f *fakeAccounts) SetAccountCredentialState(_ context.Context, _ int64, s store.CredentialState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, s)
	f.acct.CredentialState = s
	return nil
}

func (f *fakeAccounts) state() (store.CredentialState, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acct.CredentialState, len(f.writes)
}

type fakeRevoker struct {
	mu    sync.Mutex
	calls []int64
}

func (f *fakeRevoker) RevokeAccount(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	return nil
}

func (f *fakeRevoker) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ---- fixture -----------------------------------------------------------

type env struct {
	reg     *fakeRegistry
	mc      *fakeMailcow
	accts   *fakeAccounts
	rev     *fakeRevoker
	clock   *clock
	results []credcheck.Result
	resMu   sync.Mutex
	d       *credcheck.Diagnoser
}

func ptr(v int64) *int64 { return &v }

// newEnv is a healthy world: an active mailbox, the registered app password
// 41 active with the three scopes, and the account's credential active.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		reg: &fakeRegistry{found: true, reg: credcheck.Registered{
			MailcowAppPasswordID: ptr(41), Scopes: []string{"imap", "smtp", "sieve"}, Source: "moov",
		}},
		mc: &fakeMailcow{
			mailbox: mailcow.Mailbox{Username: testEmail, Active: 1},
			appPws: []mailcow.AppPassword{
				{ID: 7, Mailbox: testEmail, Active: 1, IMAPAccess: 1},
				{ID: 41, Mailbox: testEmail, Active: 1, IMAPAccess: 1, SMTPAccess: 1, SieveAccess: 1},
			},
		},
		accts: &fakeAccounts{acct: store.Account{
			ID: 12, Email: testEmail, State: store.AccountActive, CredentialState: store.CredentialActive,
		}},
		rev:   &fakeRevoker{},
		clock: &clock{t: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)},
	}
	d, err := credcheck.New(credcheck.Config{
		Interval: 10 * time.Minute,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:      e.clock.now,
	}, e.reg, e.mc, e.accts, e.rev, func(r credcheck.Result) {
		e.resMu.Lock()
		defer e.resMu.Unlock()
		e.results = append(e.results, r)
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e.d = d
	return e
}

func (e *env) diagnose(t *testing.T) credcheck.Outcome {
	t.Helper()
	out, err := e.d.Diagnose(context.Background(), 12, credcheck.ProtocolIMAP)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	return out
}

// ---- CA 6 --------------------------------------------------------------

// Mailcow API down → unknown, and NOTHING changes: no state write, no
// session revoked. A Mailcow maintenance must not look like a revocation.
func TestAPIDownIsUnknownAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.mc.down = errors.New("dial tcp 172.22.1.1:443: connect: connection refused")

	out := e.diagnose(t)
	if out.Result != credcheck.ResultUnknown {
		t.Fatalf("result = %q, want unknown", out.Result)
	}
	if st, writes := e.accts.state(); st != store.CredentialActive || writes != 0 {
		t.Fatalf("state = %q after %d writes; an unreachable API must change nothing", st, writes)
	}
	if e.rev.count() != 0 {
		t.Fatal("sessions were revoked on an unreachable API")
	}
}

// The `{}`-trap (F0 rule 6): a key that stopped working makes the list of
// app passwords come back empty. The key is validated first, so that reads
// as unknown, not as "every id was deleted".
func TestKeyRefusedIsUnknownNotRevoked(t *testing.T) {
	e := newEnv(t)
	e.mc.down = fmt.Errorf("%w: authentication failed", mailcow.ErrAPI)
	if out := e.diagnose(t); out.Result != credcheck.ResultUnknown {
		t.Fatalf("result = %q, want unknown", out.Result)
	}
	if e.mc.keyCalls != 1 {
		t.Fatalf("ValidateKey called %d times, want 1 (before any read)", e.mc.keyCalls)
	}
	if _, writes := e.accts.state(); writes != 0 {
		t.Fatal("a refused key changed the account's state")
	}
}

// Registered id deleted in Mailcow → revoked, and the account's sessions end.
func TestDeletedIDIsRevokedAndSessionsEnd(t *testing.T) {
	e := newEnv(t)
	e.mc.appPws = e.mc.appPws[:1] // only the operator's id 7 is left

	out := e.diagnose(t)
	if out.Result != credcheck.ResultRevoked {
		t.Fatalf("result = %q, want revoked", out.Result)
	}
	if st, _ := e.accts.state(); st != store.CredentialRevoked {
		t.Fatalf("state = %q, want revoked", st)
	}
	if e.rev.count() != 1 {
		t.Fatalf("RevokeAccount called %d times, want 1", e.rev.count())
	}
	if !strings.Contains(out.Message, "administrator") || !strings.Contains(out.Message, "id 41") {
		t.Errorf("the operator message must name the admin action and the id: %q", out.Message)
	}
}

// Deactivated (A-4's reversible retirement) is an admin revocation too.
func TestDeactivatedIDIsRevoked(t *testing.T) {
	e := newEnv(t)
	e.mc.appPws[1].Active = 0
	if out := e.diagnose(t); out.Result != credcheck.ResultRevoked {
		t.Fatalf("result = %q, want revoked", out.Result)
	}
	if e.rev.count() != 1 {
		t.Fatal("sessions not revoked for a deactivated credential")
	}
}

// A scope missing → needs-scope with the exact command; never revoked,
// never re-minted, sessions untouched.
func TestMissingScopeIsNeedsScope(t *testing.T) {
	e := newEnv(t)
	e.mc.appPws[1].SieveAccess = 0

	out := e.diagnose(t)
	if out.Result != credcheck.ResultNeedsScope {
		t.Fatalf("result = %q, want needs-scope", out.Result)
	}
	if len(out.Missing) != 1 || out.Missing[0] != "sieve" {
		t.Fatalf("missing = %v, want [sieve]", out.Missing)
	}
	if want := "moovctl account rotate-credential " + testEmail; !strings.Contains(out.Message, want) {
		t.Errorf("message %q does not carry %q", out.Message, want)
	}
	if st, _ := e.accts.state(); st != credcheck.StateNeedsScope {
		t.Fatalf("state = %q, want needs-scope", st)
	}
	if e.rev.count() != 0 {
		t.Fatal("a missing scope ended the account's sessions")
	}
}

// A read-only account's credential has no SMTP by design (A-2): the
// registry's scopes are what is checked, so it is NOT needs-scope.
func TestReadOnlyScopesAreNotMissing(t *testing.T) {
	e := newEnv(t)
	e.reg.reg.Scopes = []string{"imap", "sieve"}
	e.mc.appPws[1].SMTPAccess = 0
	if out := e.diagnose(t); out.Result != credcheck.ResultHealthy {
		t.Fatalf("result = %q, want healthy", out.Result)
	}
}

func TestInactiveMailbox(t *testing.T) {
	e := newEnv(t)
	e.mc.mailbox.Active = 0
	if out := e.diagnose(t); out.Result != credcheck.ResultMailboxInactive {
		t.Fatalf("result = %q, want mailbox-inactive", out.Result)
	}
	if st, _ := e.accts.state(); st != credcheck.StateMailboxInactive {
		t.Fatalf("state = %q, want mailbox-inactive", st)
	}
}

func TestMissingMailboxIsInactive(t *testing.T) {
	e := newEnv(t)
	e.mc.noBox = true
	if out := e.diagnose(t); out.Result != credcheck.ResultMailboxInactive {
		t.Fatalf("result = %q, want mailbox-inactive", out.Result)
	}
}

// The API says all is well: the refusal is unexplained, so nothing changes.
func TestHealthyChangesNothing(t *testing.T) {
	e := newEnv(t)
	if out := e.diagnose(t); out.Result != credcheck.ResultHealthy {
		t.Fatalf("result = %q, want healthy", out.Result)
	}
	if _, writes := e.accts.state(); writes != 0 {
		t.Fatal("a healthy diagnosis wrote the state")
	}
}

// An operator-made credential with no registered id: the API cannot say it
// was revoked, so nothing changes.
func TestUnregisteredChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.reg.reg.MailcowAppPasswordID = nil
	e.reg.reg.Source = "operator"
	if out := e.diagnose(t); out.Result != credcheck.ResultUnregistered {
		t.Fatalf("result = %q, want unregistered", out.Result)
	}
	if _, writes := e.accts.state(); writes != 0 {
		t.Fatal("an unregistered credential's state was written")
	}
}

// Throttling: one diagnosis per account per interval, however many
// rejections arrive; the next interval asks again.
func TestThrottlingIsRespected(t *testing.T) {
	e := newEnv(t)
	e.mc.down = errors.New("connection refused")

	e.diagnose(t)
	calls := e.mc.callCount()
	if calls == 0 {
		t.Fatal("the first diagnosis did not ask the API")
	}
	e.clock.advance(9 * time.Minute)
	if out := e.diagnose(t); out.Result != credcheck.ResultThrottled {
		t.Fatalf("second diagnosis within the interval: result = %q, want throttled", out.Result)
	}
	rejected := fmt.Errorf("connecting: %w", imap.ErrAuthRejected)
	if e.d.Report(context.Background(), 12, credcheck.ProtocolIMAP, rejected) {
		t.Fatal("Report started a diagnosis within the interval")
	}
	e.d.Wait()
	if e.mc.callCount() != calls {
		t.Fatalf("the API was called %d more times within the interval", e.mc.callCount()-calls)
	}

	e.clock.advance(2 * time.Minute)
	if out := e.diagnose(t); out.Result != credcheck.ResultUnknown {
		t.Fatalf("after the interval: result = %q, want a real diagnosis", out.Result)
	}
	if got := e.results; len(got) != 2 {
		t.Fatalf("observer saw %v; throttled calls must not be counted", got)
	}
}

// Report only diagnoses a rejection. A ManageSieve transient NO (TRYLATER),
// an IMAP tempfail and a network error never reach the API.
func TestReportIgnoresWhatIsNotARejection(t *testing.T) {
	e := newEnv(t)
	for _, err := range []error{
		fmt.Errorf("sieve: %w for x: %w", sieve.ErrAuthUnavailable, &sieve.ServerError{Code: "TRYLATER"}),
		fmt.Errorf("imap: %w", imap.ErrAuthUnavailable),
		io.ErrUnexpectedEOF,
	} {
		if e.d.Report(context.Background(), 12, credcheck.ProtocolSieve, err) {
			t.Errorf("Report started a diagnosis for %v", err)
		}
	}
	e.d.Wait()
	if e.mc.callCount() != 0 {
		t.Fatalf("the API was asked %d times for failures that are not rejections", e.mc.callCount())
	}

	// And a real rejection does diagnose, in the background.
	if !e.d.Report(context.Background(), 12, credcheck.ProtocolSieve, fmt.Errorf("sieve: %w", sieve.ErrAuthFailed)) {
		t.Fatal("Report did not start a diagnosis for a rejection")
	}
	e.d.Wait()
	if e.mc.callCount() == 0 {
		t.Fatal("the rejection was not diagnosed")
	}
}

// The Gate: a revoked account stops logging in on every protocol; a
// needs-scope account is refused only the missing protocol, so an app
// password without sieve_access keeps syncing mail.
func TestGate(t *testing.T) {
	e := newEnv(t)
	gate := credcheck.Gate{Accounts: e.accts, Diagnoser: e.d}
	ctx := context.Background()

	if err := gate.Check(ctx, 12, credcheck.ProtocolIMAP); err != nil {
		t.Fatalf("active account refused: %v", err)
	}

	e.mc.appPws[1].SieveAccess = 0
	e.diagnose(t)
	if err := gate.Check(ctx, 12, credcheck.ProtocolIMAP); err != nil {
		t.Fatalf("needs-scope (sieve) refused IMAP: %v", err)
	}
	err := gate.Check(ctx, 12, credcheck.ProtocolSieve)
	var se *credcheck.StateError
	if !errors.As(err, &se) || se.State != credcheck.StateNeedsScope || !errors.Is(err, credcheck.ErrCredentialUnusable) {
		t.Fatalf("needs-scope (sieve): Check(sieve) = %v, want a StateError", err)
	}

	e.clock.advance(time.Hour)
	e.mc.appPws = e.mc.appPws[:1]
	e.diagnose(t)
	for _, p := range []credcheck.Protocol{credcheck.ProtocolIMAP, credcheck.ProtocolSMTP, credcheck.ProtocolSieve} {
		if err := gate.Check(ctx, 12, p); !errors.Is(err, credcheck.ErrCredentialUnusable) {
			t.Errorf("revoked: Check(%s) = %v, want unusable", p, err)
		}
	}

	// Without a Diagnoser the row still rules.
	if err := (credcheck.Gate{Accounts: e.accts}).Check(ctx, 12, credcheck.ProtocolIMAP); err == nil {
		t.Fatal("a Gate without a Diagnoser let a revoked account log in")
	}
}

// Sweep: an administrator's fix upstream brings a diagnosed account back,
// without minting and without an operator command.
func TestSweepRestoresWhatWasFixedUpstream(t *testing.T) {
	e := newEnv(t)
	e.mc.mailbox.Active = 0
	e.diagnose(t)
	if st, _ := e.accts.state(); st != credcheck.StateMailboxInactive {
		t.Fatalf("state = %q, want mailbox-inactive", st)
	}

	e.mc.mailbox.Active = 1
	if err := e.d.Sweep(context.Background()); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	// Still throttled: the sweep must respect the interval too.
	if st, _ := e.accts.state(); st != credcheck.StateMailboxInactive {
		t.Fatalf("the sweep ignored the throttle: state = %q", st)
	}

	e.clock.advance(11 * time.Minute)
	if err := e.d.Sweep(context.Background()); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if st, _ := e.accts.state(); st != store.CredentialActive {
		t.Fatalf("state after the mailbox was re-enabled = %q, want active", st)
	}
	if e.rev.count() != 0 {
		t.Fatal("restoring revoked sessions")
	}
}

// Sweep leaves a suspended or deleting account alone, even when its
// credential state is one the diagnosis wrote.
func TestSweepSkipsDisabledAccounts(t *testing.T) {
	e := newEnv(t)
	e.accts.acct.State = store.AccountDisabled
	e.accts.acct.CredentialState = store.CredentialRevoked
	if err := e.d.Sweep(context.Background()); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if e.mc.callCount() != 0 {
		t.Fatal("the sweep diagnosed a disabled account")
	}
}
