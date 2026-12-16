package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/GrupoNU/moov/internal/credcheck"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/metrics"
	"github.com/GrupoNU/moov/internal/store"
)

// The daemon's credential diagnosis wiring (docs/specs/L2-credential-lifecycle.md
// §4.3, decision A-3).
//
// Every place moovd logs in with an account's stored app password goes
// through accountDialer: IMAP for the sync engine and for the JMAP write
// executor, SMTP for the outbox (smtpTransport), ManageSieve for filters
// (sieveDialer). The credentialHub is what those three ask before they log
// in (the Gate: a revoked account stops logging in) and what they tell when
// Mailcow refuses (Report: a throttled diagnosis through the Mailcow API that
// never mints).
//
// # Why a hub and not a field set at construction
//
// The two halves are born in different components. The sync engine starts
// first and only has a store; the Diagnoser needs the session revoker, which
// exists only once the JMAP server does (cmd/moovd/accounts.go explains that
// cycle). So the hub is created above both, handed to both, and completed by
// startJMAP. Until then — and forever, on an installation without a Mailcow
// key — it still gates on the stored state, it just cannot diagnose.

// credentialHub is safe for concurrent use, and every method is safe on a
// nil receiver (tests build dialers without one).
type credentialHub struct {
	logger *slog.Logger
	m      *metrics.Metrics

	// lifetime bounds background diagnoses: canceled at shutdown, never by
	// the request whose failure started one.
	lifetime context.Context

	mu   sync.Mutex
	gate credcheck.Gate
	diag *credcheck.Diagnoser
}

func newCredentialHub(lifetime context.Context, logger *slog.Logger, m *metrics.Metrics) *credentialHub {
	return &credentialHub{lifetime: lifetime, logger: logger, m: m}
}

// useStore gives the Gate a store to read the current state from, and
// installs the state gauge's collector. The first store wins: every
// component's store is the same database.
func (h *credentialHub) useStore(st *store.Store) {
	if h == nil || st == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gate.Accounts != nil {
		return
	}
	h.gate.Accounts = st
	if h.m != nil {
		installCredentialStateCollector(h.m, st, h.logger)
	}
}

// bind completes the hub with the Diagnoser, when the installation has a
// Mailcow key. registry is the credential registry (§4.1).
//
// The key is the daemon's write key (MOOV_MAILCOW_WRITE_KEY), the only one
// moovd holds; the diagnosis uses it strictly for reads (credcheck.Mailcow
// has no write method). Without it the diagnosis is off and says so once.
func (h *credentialHub) bind(st *store.Store, registry credcheck.Registry, revoker credcheck.SessionRevoker, interval time.Duration) error {
	if h == nil {
		return nil
	}
	h.useStore(st)
	mcCfg, ok, err := mailcow.LoadWriteConfig()
	if err != nil {
		return fmt.Errorf("loading the Mailcow key for credential diagnosis: %w", err)
	}
	if !ok {
		h.logger.Info("credential diagnosis disabled: without a Mailcow API key Moov cannot ask why "+
			"Mailcow refused a stored credential; revoked and inactive states are still honored",
			"hint", mailcow.EnvWriteKey+" enables it")
		return nil
	}
	mc, err := mailcow.New(mcCfg)
	if err != nil {
		return fmt.Errorf("building the Mailcow client for credential diagnosis: %w", err)
	}
	return h.bindWith(st, registry, mc, revoker, interval)
}

// bindWith is bind with the Mailcow client supplied, for tests.
func (h *credentialHub) bindWith(st credcheck.Accounts, registry credcheck.Registry, mc credcheck.Mailcow, revoker credcheck.SessionRevoker, interval time.Duration) error {
	var observe credcheck.Observer
	if h.m != nil {
		m := h.m
		observe = func(r credcheck.Result) { m.IncCredentialCheck(string(r)) }
	}
	d, err := credcheck.New(credcheck.Config{Interval: interval, Logger: h.logger}, registry, mc, st, revoker, observe)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gate.Accounts == nil {
		h.gate.Accounts = st
	}
	h.diag = d
	h.gate.Diagnoser = d
	h.logger.Info("credential diagnosis enabled", "interval", d.Interval())
	return nil
}

func (h *credentialHub) snapshot() (credcheck.Gate, *credcheck.Diagnoser) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gate, h.diag
}

// check is the Gate: nil when accountID's stored credential may be used over
// proto. A refusal is a *credcheck.StateError, which the JMAP layer explains.
func (h *credentialHub) check(ctx context.Context, accountID int64, proto credcheck.Protocol) error {
	if h == nil {
		return nil
	}
	gate, _ := h.snapshot()
	return gate.Check(ctx, accountID, proto)
}

// report hands a protocol failure to the diagnosis. Anything that is not a
// rejection is ignored by the Diagnoser itself (credcheck.Classify).
func (h *credentialHub) report(accountID int64, proto credcheck.Protocol, err error) {
	if h == nil || err == nil {
		return
	}
	_, d := h.snapshot()
	if d == nil {
		if credcheck.Classify(err) == credcheck.ClassRejected {
			h.logger.Warn("Mailcow refused an account's stored credential and credential diagnosis is "+
				"disabled; check the account's app password in Mailcow",
				"account_id", accountID, "protocol", proto)
		}
		return
	}
	d.Report(h.lifetime, accountID, proto, err)
}

// run sweeps the diagnosed accounts until ctx ends, if the hub was bound.
func (h *credentialHub) run(ctx context.Context) {
	if h == nil {
		return
	}
	_, d := h.snapshot()
	if d == nil {
		return
	}
	d.Run(ctx)
}

// wait blocks until in-flight diagnoses have finished (they observe the
// lifetime context, so after shutdown starts this is quick).
func (h *credentialHub) wait() {
	if h == nil {
		return
	}
	_, d := h.snapshot()
	if d != nil {
		d.Wait()
	}
}

// accountRegistry is a credcheck.Registry read from the accounts row alone:
// the id is accounts.mailcow_app_password_id, the scopes are derived from the
// account's state (decision A-2: read-only ⇒ IMAP+Sieve), and an account
// without an id is an operator-made credential. It predates the credential
// registry (account_credentials, §4.1) and is kept for tests that have no
// registry; production wires credentialRegistry.
type accountRegistry struct {
	accounts interface {
		GetAccount(ctx context.Context, id int64) (store.Account, error)
	}
}

// Registered implements credcheck.Registry.
func (r accountRegistry) Registered(ctx context.Context, accountID int64) (credcheck.Registered, bool, error) {
	a, err := r.accounts.GetAccount(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return credcheck.Registered{}, false, nil
	}
	if err != nil {
		return credcheck.Registered{}, false, err
	}
	scopes := []string{string(credcheck.ProtocolIMAP), string(credcheck.ProtocolSMTP), string(credcheck.ProtocolSieve)}
	if a.ReadOnly {
		scopes = []string{string(credcheck.ProtocolIMAP), string(credcheck.ProtocolSieve)}
	}
	source := "operator"
	if a.MailcowAppPasswordID != nil {
		source = "moov"
	}
	return credcheck.Registered{MailcowAppPasswordID: a.MailcowAppPasswordID, Scopes: scopes, Source: source}, true, nil
}

// credentialRegistry is the production credcheck.Registry: it reads the
// account_credentials registry (migration 0015) that every minting path
// writes, so diagnosis asks Mailcow about the exact app password Moov holds,
// with the scopes it was minted with. No active row means an operator-made
// credential Moov has not resolved yet: diagnosis reports "unregistered" and
// changes nothing (credcheck.ResultUnregistered).
type credentialRegistry struct {
	credentials interface {
		ActiveCredential(ctx context.Context, accountID int64) (store.CredentialRecord, error)
	}
}

// Registered implements credcheck.Registry.
func (r credentialRegistry) Registered(ctx context.Context, accountID int64) (credcheck.Registered, bool, error) {
	rec, err := r.credentials.ActiveCredential(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return credcheck.Registered{}, false, nil
	}
	if err != nil {
		return credcheck.Registered{}, false, err
	}
	return credcheck.Registered{
		MailcowAppPasswordID: rec.MailcowAppPasswordID,
		Scopes:               rec.Scopes,
		Source:               rec.Source,
	}, true, nil
}

// credentialStates is the set of states the gauge always reports, so a
// dashboard sees a zero rather than an absent series.
var credentialStates = []store.CredentialState{
	store.CredentialActive, store.CredentialPending, store.CredentialInvalid, store.CredentialRevoked,
	credcheck.StateNeedsScope, credcheck.StateMailboxInactive,
}

// installCredentialStateCollector computes moov_account_credential_state at
// scrape time: one store read, accounts counted by credential_state, the
// disabled ones (suspended, being deleted) left out because their credential
// is not in use.
func installCredentialStateCollector(m *metrics.Metrics, st interface {
	ListAccounts(ctx context.Context) ([]store.Account, error)
}, logger *slog.Logger,
) {
	m.CredentialStates.SetCollector(func() []metrics.Sample {
		ctx, cancel := context.WithTimeout(context.Background(), scrapeCollectTimeout)
		defer cancel()
		accounts, err := st.ListAccounts(ctx)
		if err != nil {
			logger.Warn("metrics: listing accounts for the credential states failed", "error", err)
			return nil
		}
		return credentialStateSamples(accounts)
	})
}

func credentialStateSamples(accounts []store.Account) []metrics.Sample {
	counts := map[store.CredentialState]int{}
	for _, s := range credentialStates {
		counts[s] = 0
	}
	for _, a := range accounts {
		if a.State == store.AccountDisabled {
			continue
		}
		counts[a.CredentialState]++
	}
	out := make([]metrics.Sample, 0, len(counts))
	for s, n := range counts {
		out = append(out, metrics.Sample{Labels: metrics.Labels{"state": string(s)}, Value: float64(n)})
	}
	return out
}
