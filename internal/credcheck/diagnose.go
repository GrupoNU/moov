package credcheck

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/store"
)

// The credential states the diagnosis writes beyond the 0002 vocabulary
// (migration 0016). They are store.CredentialState values so they travel
// through the store's existing reader and writer unchanged.
const (
	// StateNeedsScope: the registered app password is present and active
	// but lacks a protocol the account needs.
	StateNeedsScope store.CredentialState = "needs-scope"

	// StateMailboxInactive: the mailbox is disabled (or gone) in Mailcow.
	StateMailboxInactive store.CredentialState = "mailbox-inactive"
)

// DefaultInterval is the minimum time between two diagnoses of one account.
//
// Fifteen minutes: a diagnosis is three Mailcow API calls, and the rejection
// that triggers it can arrive once per reconnect from three components. The
// interval bounds that to four rounds an hour per account; the state it
// records stops the account's logins in the meantime, so nothing is lost by
// not asking sooner.
const DefaultInterval = 15 * time.Minute

// defaultTimeout bounds one diagnosis started by Report.
const defaultTimeout = 30 * time.Second

// Registered is what the credential registry knows about the credential an
// account runs on (§4.1).
type Registered struct {
	// MailcowAppPasswordID is the Mailcow id of the active credential; nil
	// when it is not known (an operator-made credential not yet resolved).
	MailcowAppPasswordID *int64
	// Scopes are the protocols the credential must carry: "imap", "smtp",
	// "sieve" (derived from the account's state, decision A-2).
	Scopes []string
	// Source is "moov" or "operator".
	Source string
}

// Registry reads the credential registry. bool=false means the account has
// no registry row.
type Registry interface {
	Registered(ctx context.Context, accountID int64) (Registered, bool, error)
}

// Mailcow is the read-only slice of the Mailcow API the diagnosis uses.
// *mailcow.Client satisfies it.
type Mailcow interface {
	ValidateKey(ctx context.Context) error
	GetMailbox(ctx context.Context, mailbox string) (mailcow.Mailbox, error)
	ListAppPasswords(ctx context.Context, mailbox string) ([]mailcow.AppPassword, error)
}

// Accounts is the slice of the store the diagnosis reads and writes.
// *store.Store satisfies it.
type Accounts interface {
	GetAccount(ctx context.Context, id int64) (store.Account, error)
	ListAccounts(ctx context.Context) ([]store.Account, error)
	SetAccountCredentialState(ctx context.Context, accountID int64, state store.CredentialState) error
}

// SessionRevoker ends every live session of one account. It is the same
// seam as accounts.SessionRevoker, declared here so this package does not
// import the accounts API.
type SessionRevoker interface {
	RevokeAccount(ctx context.Context, accountID int64) error
}

// Observer receives the result of every diagnosis that ran (not the
// throttled ones), for moov_credential_check_total. It must not block.
type Observer func(Result)

// Result is the outcome of one diagnosis.
type Result string

// The results. The first four are the spec's (§4.3); the last two are the
// honest answers when the API cannot explain the refusal.
const (
	ResultRevoked         Result = "revoked"
	ResultNeedsScope      Result = "needs-scope"
	ResultMailboxInactive Result = "mailbox-inactive"
	// ResultUnknown: the Mailcow API could not be asked. Nothing changes;
	// the next rejection after the interval asks again.
	ResultUnknown Result = "unknown"
	// ResultHealthy: the API says the credential is present, active and
	// scoped, and the mailbox is active. The refusal is unexplained — the
	// passdb turning a backend failure into a mismatch is the usual cause —
	// and nothing changes, except that a previously diagnosed account is
	// restored (an administrator fixed it upstream).
	ResultHealthy Result = "healthy"
	// ResultUnregistered: the account has no registered Mailcow id, so the
	// API cannot say whether its credential was revoked. Only the mailbox
	// is checked.
	ResultUnregistered Result = "unregistered"
	// ResultThrottled: not diagnosed, the account was diagnosed less than
	// Config.Interval ago. Not counted in the metric.
	ResultThrottled Result = "throttled"
)

// Outcome is one diagnosis, as the caller and the tests see it.
type Outcome struct {
	Result Result
	// Missing lists the scopes the app password lacks (needs-scope).
	Missing []string
	// Previous and State are the credential state before and after.
	Previous, State store.CredentialState
	// Message is the operator's line: what happened and what fixes it.
	Message string
}

// Config configures a Diagnoser.
type Config struct {
	// Interval is the minimum time between two diagnoses of one account,
	// and the period of Run's sweep. Zero means DefaultInterval.
	Interval time.Duration
	// Timeout bounds one diagnosis started by Report. Zero means 30 s.
	Timeout time.Duration
	// Logger receives the operator's lines. Nil means slog.Default().
	Logger *slog.Logger
	// Now is the clock, for tests. Nil means time.Now.
	Now func() time.Time
}

// Diagnoser runs credential diagnoses. It is safe for concurrent use.
type Diagnoser struct {
	cfg      Config
	registry Registry
	mailcow  Mailcow
	accounts Accounts
	revoker  SessionRevoker
	observe  Observer

	mu sync.Mutex
	// last is when each account was last diagnosed (throttling). In memory
	// on purpose: one daemon diagnoses, and the state it records — not this
	// map — is what keeps a refused account from logging in after a
	// restart.
	last map[int64]time.Time
	// missing remembers, per account, the scopes the last needs-scope
	// diagnosis found missing, so the Gate refuses only those protocols.
	missing map[int64][]string

	wg sync.WaitGroup
}

// New builds a Diagnoser. revoker and observe may be nil.
func New(cfg Config, registry Registry, mc Mailcow, accts Accounts, revoker SessionRevoker, observe Observer) (*Diagnoser, error) {
	if registry == nil || mc == nil || accts == nil {
		return nil, errors.New("credcheck: a registry, a Mailcow client and an account store are required")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Diagnoser{
		cfg:      cfg,
		registry: registry,
		mailcow:  mc,
		accounts: accts,
		revoker:  revoker,
		observe:  observe,
		last:     map[int64]time.Time{},
		missing:  map[int64][]string{},
	}, nil
}

// Interval is the effective throttling interval.
func (d *Diagnoser) Interval() time.Duration { return d.cfg.Interval }

// Report is what a dialer calls with the error a protocol returned. Only a
// rejection (ClassRejected) starts a diagnosis, in the background and
// subject to throttling; it reports whether one was started.
//
// ctx bounds the background diagnosis, together with Config.Timeout. Pass
// the daemon's lifetime context, not a request's: a request that hung up
// must not abort the diagnosis its failure started, while shutdown must.
func (d *Diagnoser) Report(ctx context.Context, accountID int64, proto Protocol, err error) bool {
	if Classify(err) != ClassRejected {
		return false
	}
	if !d.claim(accountID) {
		return false
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		dctx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
		defer cancel()
		if _, derr := d.diagnose(dctx, accountID, proto); derr != nil {
			d.cfg.Logger.Warn("credential diagnosis failed", "account_id", accountID,
				"protocol", proto, "error", derr)
		}
	}()
	return true
}

// Wait blocks until every diagnosis started by Report has finished.
func (d *Diagnoser) Wait() { d.wg.Wait() }

// Diagnose runs one diagnosis now, unless the account was diagnosed less
// than Interval ago (ResultThrottled). proto names the protocol that was
// refused, for the log; it may be empty (a sweep).
func (d *Diagnoser) Diagnose(ctx context.Context, accountID int64, proto Protocol) (Outcome, error) {
	if !d.claim(accountID) {
		return Outcome{Result: ResultThrottled}, nil
	}
	return d.diagnose(ctx, accountID, proto)
}

// claim takes the account's diagnosis slot if the interval has passed. The
// slot is taken BEFORE the diagnosis runs, so concurrent rejections from the
// sync engine, the outbox and Sieve produce one diagnosis, not three.
func (d *Diagnoser) claim(accountID int64) bool {
	now := d.cfg.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if last, ok := d.last[accountID]; ok && now.Sub(last) < d.cfg.Interval {
		return false
	}
	d.last[accountID] = now
	return true
}

func (d *Diagnoser) diagnose(ctx context.Context, accountID int64, proto Protocol) (Outcome, error) {
	acct, err := d.accounts.GetAccount(ctx, accountID)
	if err != nil {
		return Outcome{Result: ResultUnknown}, fmt.Errorf("credcheck: loading account %d: %w", accountID, err)
	}
	out := d.ask(ctx, acct)
	out.Previous = acct.CredentialState
	out.State = acct.CredentialState
	if d.observe != nil {
		d.observe(out.Result)
	}
	log := d.cfg.Logger.With("account_id", acct.ID, "mailbox", acct.Email, "protocol", proto,
		"result", out.Result)
	if err := d.apply(ctx, acct, &out, log); err != nil {
		return out, err
	}
	return out, nil
}

// ask questions the Mailcow API. It never writes anything.
func (d *Diagnoser) ask(ctx context.Context, acct store.Account) Outcome {
	email := acct.Email

	// The key is re-validated on every diagnosis. A GET that answers `{}` is
	// what an absent object AND a silently refused key both look like (F0
	// rule 6), and reading "absent" where the truth is "the key stopped
	// working" would revoke every account at once. A diagnosis is rare
	// enough that one extra call is the cheap side of that trade.
	if err := d.mailcow.ValidateKey(ctx); err != nil {
		return unknown(fmt.Errorf("validating the Mailcow API key: %w", err))
	}

	mb, err := d.mailcow.GetMailbox(ctx, email)
	switch {
	case errors.Is(err, mailcow.ErrNotFound):
		return Outcome{Result: ResultMailboxInactive, Message: fmt.Sprintf(
			"the mailbox %s no longer exists in Mailcow; Moov stopped using it. "+
				"Re-create it in Mailcow, or remove the account with moovctl", email)}
	case err != nil:
		return unknown(fmt.Errorf("reading the mailbox: %w", err))
	case !mb.IsActive():
		return Outcome{Result: ResultMailboxInactive, Message: fmt.Sprintf(
			"the mailbox %s is disabled in Mailcow (an administrator set it inactive); "+
				"Moov stopped using it and resumes on its own once the mailbox is active again", email)}
	}

	reg, found, err := d.registry.Registered(ctx, acct.ID)
	if err != nil {
		return unknown(fmt.Errorf("reading the credential registry: %w", err))
	}
	if !found || reg.MailcowAppPasswordID == nil {
		return Outcome{Result: ResultUnregistered, Message: fmt.Sprintf(
			"Mailcow refused the credential of %s, and Moov does not know which app password it is "+
				"(an operator-made credential); move it to a Moov-minted one with: "+
				"moovctl account rotate-credential %s", email, email)}
	}
	id := *reg.MailcowAppPasswordID

	list, err := d.mailcow.ListAppPasswords(ctx, email)
	if err != nil {
		return unknown(fmt.Errorf("listing the app passwords: %w", err))
	}
	idx := slices.IndexFunc(list, func(ap mailcow.AppPassword) bool { return ap.ID == id })
	if idx < 0 || !strings.EqualFold(list[idx].Mailbox, email) {
		return Outcome{Result: ResultRevoked, Message: fmt.Sprintf(
			"the Mailcow app password Moov uses for %s (id %d) was deleted in Mailcow: an administrator "+
				"revoked it. Moov will not recreate it; it stopped syncing the account and ended its sessions. "+
				"To restore access: moovctl account rotate-credential %s", email, id, email)}
	}
	ap := list[idx]
	if ap.Active == 0 {
		return Outcome{Result: ResultRevoked, Message: fmt.Sprintf(
			"the Mailcow app password Moov uses for %s (id %d) was deactivated in Mailcow: an administrator "+
				"revoked it. Moov stopped syncing the account and ended its sessions. Reactivating it in "+
				"Mailcow restores the account on its own; or run: moovctl account rotate-credential %s",
			email, id, email)}
	}

	var missing []string
	for _, scope := range reg.Scopes {
		if !hasScope(ap, scope) {
			missing = append(missing, scope)
		}
	}
	if len(missing) > 0 {
		return Outcome{Result: ResultNeedsScope, Missing: missing, Message: fmt.Sprintf(
			"the Mailcow app password Moov uses for %s (id %d) lacks %s access; Moov will not widen it on "+
				"its own. Run: moovctl account rotate-credential %s",
			email, id, strings.Join(missing, ", "), email)}
	}
	return Outcome{Result: ResultHealthy, Message: fmt.Sprintf(
		"Mailcow refused the credential of %s, but its API says the app password (id %d) and the mailbox "+
			"are fine; treating the refusal as transient (Mailcow's passdb reports backend failures as a "+
			"password mismatch)", email, id)}
}

func unknown(err error) Outcome {
	return Outcome{Result: ResultUnknown, Message: "the Mailcow API could not be asked why the credential " +
		"was refused; nothing changed, Moov asks again later: " + err.Error()}
}

func hasScope(ap mailcow.AppPassword, scope string) bool {
	switch Protocol(scope) {
	case ProtocolIMAP:
		return ap.IMAPAccess != 0
	case ProtocolSMTP:
		return ap.SMTPAccess != 0
	case ProtocolSieve:
		return ap.SieveAccess != 0
	default:
		// A scope this package does not know cannot be verified; it is not
		// reported missing, because "needs-scope" tells an operator to act.
		return true
	}
}

// diagnosed reports whether s is a state only the diagnosis writes, and
// therefore one a healthy diagnosis may lift.
func diagnosed(s store.CredentialState) bool {
	return s == store.CredentialRevoked || s == StateNeedsScope || s == StateMailboxInactive
}

// apply records the outcome. It is the only writer, and it writes only on a
// change of state.
func (d *Diagnoser) apply(ctx context.Context, acct store.Account, out *Outcome, log *slog.Logger) error {
	var target store.CredentialState
	switch out.Result {
	case ResultRevoked:
		target = store.CredentialRevoked
	case ResultNeedsScope:
		target = StateNeedsScope
	case ResultMailboxInactive:
		target = StateMailboxInactive
	case ResultHealthy:
		if !diagnosed(acct.CredentialState) {
			d.forgetMissing(acct.ID)
			log.Info(out.Message)
			return nil
		}
		target = store.CredentialActive
	case ResultUnknown:
		log.Warn(out.Message)
		return nil
	default:
		log.Warn(out.Message)
		return nil
	}

	d.rememberMissing(acct.ID, out.Missing)
	if target == acct.CredentialState {
		log.Debug("credential state unchanged", "state", target)
		return nil
	}
	if err := d.accounts.SetAccountCredentialState(ctx, acct.ID, target); err != nil {
		return fmt.Errorf("credcheck: recording %s for account %d: %w", target, acct.ID, err)
	}
	out.State = target

	if target == store.CredentialActive {
		log.Info("credential restored: Mailcow reports the credential and the mailbox healthy again",
			"previous", acct.CredentialState)
		return nil
	}
	log.Warn(out.Message, "previous", acct.CredentialState, "state", target, "missing", out.Missing)

	if target == store.CredentialRevoked && d.revoker != nil {
		if err := d.revoker.RevokeAccount(ctx, acct.ID); err != nil {
			return fmt.Errorf("credcheck: ending the sessions of account %d: %w", acct.ID, err)
		}
	}
	return nil
}

func (d *Diagnoser) rememberMissing(accountID int64, missing []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(missing) == 0 {
		delete(d.missing, accountID)
		return
	}
	d.missing[accountID] = slices.Clone(missing)
}

func (d *Diagnoser) forgetMissing(accountID int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.missing, accountID)
}

// missingScopes returns what the last needs-scope diagnosis found missing,
// and whether one is remembered.
func (d *Diagnoser) missingScopes(accountID int64) ([]string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, ok := d.missing[accountID]
	return m, ok
}

// Sweep re-diagnoses every account the diagnosis has set aside (revoked,
// needs-scope, mailbox-inactive) whose lifecycle is still active, subject to
// the same throttle. It is how an administrator's fix in Mailcow — a mailbox
// re-enabled, a scope restored, an app password reactivated — brings the
// account back with no operator command: nothing else would ever log in with
// that credential again to notice.
func (d *Diagnoser) Sweep(ctx context.Context) error {
	all, err := d.accounts.ListAccounts(ctx)
	if err != nil {
		return fmt.Errorf("credcheck: listing accounts: %w", err)
	}
	var errs []error
	for _, a := range all {
		if a.State != store.AccountActive || a.IsDeleting() || !diagnosed(a.CredentialState) {
			continue
		}
		if _, err := d.Diagnose(ctx, a.ID, ""); err != nil {
			errs = append(errs, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

// Run sweeps every Interval until ctx ends.
func (d *Diagnoser) Run(ctx context.Context) {
	t := time.NewTicker(d.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := d.Sweep(ctx); err != nil && ctx.Err() == nil {
				d.cfg.Logger.Warn("credential sweep failed", "error", err)
			}
		}
	}
}
