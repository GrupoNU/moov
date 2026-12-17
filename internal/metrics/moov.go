package metrics

import (
	"strconv"
	"sync/atomic"
	"time"
)

// The metric families moovd exports (E8-lite, L2-jmap-server §3/J4).
//
// Naming follows the Prometheus conventions: a `moov_` namespace, a unit suffix
// on every family that has one (`_seconds`, `_total`), and no unit on gauges
// whose unit is in the name already.
//
// Cardinality is the design constraint. Every label below is bounded by
// something structural — the number of accounts, the number of JMAP methods, the
// handful of HTTP status classes — and NOTHING is labeled by mailbox, message,
// blob id or remote address. A metrics endpoint that grows a series per message
// is how a monitoring system falls over, and it is the mistake that is easy to
// make here because the interesting questions ("which mailbox is slow?") point
// straight at it. Those questions belong to the structured logs, which already
// carry the detail.

// Metrics is moovd's metric set: one struct so every recording site names a
// field rather than re-deriving a metric name from a string.
type Metrics struct {
	reg *Registry

	// --- JMAP HTTP (J1-J3)

	// HTTPRequests counts JMAP HTTP requests by route and status class.
	HTTPRequests *Counter
	// HTTPDuration is the JMAP HTTP request latency histogram, by route.
	HTTPDuration *Histogram

	// MethodCalls counts individual JMAP METHOD invocations by name and
	// outcome. This is the one that answers "is Email/query erroring?", which
	// the HTTP status cannot: RFC 8620 returns a 200 whose body carries an
	// error invocation, so an HTTP-only view reports a healthy server while
	// every method call fails.
	MethodCalls *Counter
	// MethodDuration is per-method latency.
	MethodDuration *Histogram

	// AuthAttempts counts authentication outcomes (J-A1): a cache hit, a real
	// IMAP LOGIN, a rejection, a lockout. The rejection rate against Dovecot is
	// what the fail2ban breaker exists to bound, so it needs to be visible.
	AuthAttempts *Counter

	// --- Push (W4a)

	// SSEConnections is the number of EventSource streams currently open.
	// It is the one number that says whether push is actually being used, and
	// the one that would reveal a connection leak: streams are long-lived, so
	// a handler that failed to return would show up here and nowhere else.
	SSEConnections *Gauge
	// SSEEvents counts emitted server-sent events by kind ("state", "ping").
	SSEEvents *Counter

	// --- Outbox (W3/W4b)

	// Submissions counts EmailSubmission outcomes by result: "sent" when the
	// SMTP server's 250 was read and persisted, "failed" when the submission
	// reached its permanent end (a 5xx, or the transient attempt cap), and
	// "canceled" when the user undid it inside the window.
	//
	// One family with a result label rather than three counters: the three are
	// mutually exclusive terminal outcomes of the SAME state machine, so the
	// question worth alerting on — "what fraction of submissions failed?" — is
	// one rate() over one family. Split families would force a join.
	//
	// Deliberately unlabeled by account: submission volume per account is a
	// question for the logs (which carry account_id on every transition), and
	// an account label here would grow the series set with the user base for a
	// number nobody alerts on per-account.
	Submissions *Counter

	// --- Accounts API (epic M1)

	// AdminActions counts finished administrative writes by action and
	// result: one line per transition of contract §2.4, labeled with the
	// contract's own verb ("create", "suspend", "readonly", "delete", …) and
	// "ok" or "error".
	//
	// One family with two labels rather than a counter per verb, for the same
	// reason Submissions is one family: the question an operator asks is
	// "which admin action is failing, and how often" — one rate() over one
	// family, grouped by action. The labels are bounded by the contract (seven
	// verbs, two results), so the series set cannot grow with usage.
	//
	// It carries NO actor label. A per-service-account series would grow with
	// the number of consumers, and the audit ROW already names the actor for
	// every line — which is where the question "who did this" belongs, because
	// it wants a record, not a rate.
	AdminActions *Counter

	// PendingExports is the number of export jobs waiting or running right
	// now (contract §2.6).
	//
	// A gauge, not a counter, because the alertable condition is a QUEUE that
	// stops draining: exports are minutes of work, so a number that stays high
	// means the runner is stuck, and that is invisible to a counter of started
	// jobs. It is observed by the runner at each tick rather than collected at
	// scrape time — the runner already counts them to decide what to do next.
	PendingExports *Gauge
	// --- Delegated sign-in (M2)

	// DelegatedExchanges counts token-for-session exchanges by result: "ok"
	// when a session was issued, "invalid" when the TOKEN was refused (the
	// single 401 the contract's §3.4 mandates), "account" when the token
	// verified but the account could not be signed in (the 403s).
	//
	// One family with a result label, for the reason Submissions gives: the
	// three are mutually exclusive outcomes of one decision, and the question
	// worth alerting on — "what fraction of portal links are failing?" — is one
	// rate() over one family.
	//
	// The "invalid" bucket is deliberately NOT split by WHY (bad signature,
	// wrong audience, replayed jti, expired). That split is exactly the oracle
	// the contract refuses to give a caller over HTTP, and a metrics endpoint
	// is a poor place to re-open it; the reason already goes to a debug log
	// line that never carries the token.
	//
	// Unlabeled by issuer or host for the same cardinality reason Submissions
	// is unlabeled by account: an installation may configure many, and nobody
	// alerts per issuer.
	DelegatedExchanges *Counter

	// DelegatedSessionsActive is how many delegated sessions are live right
	// now — neither revoked nor past either of their two expiries.
	//
	// A gauge collected at scrape time from the store, not a counter
	// incremented on issue and decremented on logout. Sessions die three ways
	// that no code path observes: the sliding expiry lapses, the absolute
	// lifetime is reached, and a suspend or delete cascades them away. A
	// counter pair would drift from the truth on the first of those and never
	// recover; the store already answers the question exactly.
	DelegatedSessionsActive *Gauge

	// WrongHostRefusals counts authentications refused because the mailbox's
	// domain signs in through another host (the host binding, jmaphttp
	// hostbinding.go). Counted only AFTER the credentials were proven, so it
	// measures real users at the wrong door, not probes.
	//
	// Labeled by reason alone — "other_host" (the domain is bound elsewhere),
	// "unbound" (a bound host was reached by a domain nobody claims),
	// "conflict" (two hosts claim the domain: an operator error that refuses
	// everyone, and the one worth alerting on). Never by host or mailbox:
	// those are unbounded, and the log line carries them.
	WrongHostRefusals *Counter

	// --- Triage (L3 epic E4)

	// SnoozesWoken counts snoozed messages returned to their origin folder by
	// the waker. It is the one number that says the feature is ALIVE: a
	// snooze that is never woken is indistinguishable, from the outside, from
	// a message the user filed away — so a flat line here while
	// moov_snoozes_pending is non-zero is the signature of a broken waker.
	SnoozesWoken *Counter

	// MutesApplied counts replies the engine archived because their
	// conversation is muted. Deliberately NOT split by escape hatch: the
	// hatches are per-message decisions whose detail belongs to the structured
	// logs (which name the hatch on every let-through), and a label per hatch
	// would invite alerting on a ratio that is a property of the user's mail
	// rather than of the system.
	MutesApplied *Counter

	// ScheduledSends is the number of submissions currently waiting for a
	// FUTURE release, per account — a gauge rather than a counter because the
	// question worth asking is "how many are queued right now", which is also
	// what the canon's cap of 100 bounds.
	ScheduledSends *Gauge

	// --- Sync engine (E5/E6)

	// SyncLagSeconds is how long ago each account last completed a sync pass.
	// Collected at scrape time from the store's checkpoints.
	SyncLagSeconds *Gauge
	// SyncPasses counts completed sync passes by kind and outcome.
	SyncPasses *Counter
	// WatcherState is the per-account push watcher state (see WatcherStateValue).
	WatcherState *Gauge
	// BreakerOpen is 1 when an account's circuit breaker is open, 0 otherwise.
	// The breaker is the anti-fail2ban control (ADR §4), so "how many accounts
	// are locked out of Dovecot right now" must be a first-class question.
	BreakerOpen *Gauge

	// WatcherIdleSeconds is how long ago each account's push watcher last did
	// anything observable — an event, a pass, a sweep, a heartbeat.
	//
	// It exists because of the 2026-09-16 incident, in which push stopped for
	// every account and NOTHING said so: no error, no warning, no log line, no
	// metric. The process was healthy, the connections were open, the breaker
	// was closed, and moov_sync_lag_seconds reported the same stale number it
	// had reported for days for unrelated reasons. An operator had no series
	// that would have moved.
	//
	// This is that series. It rises monotonically while a watcher is quiet and
	// drops to zero every time one does something, so the alertable condition
	// is simply "this account's watcher has seen nothing for N minutes" — with
	// N chosen above the heartbeat period, since a healthy idle watcher resets
	// this on every heartbeat and can therefore never exceed it by much.
	//
	// It is a PUSHED gauge, not a scrape-time store read, because the fact it
	// reports exists only in the running process: the watcher's liveness is not
	// written to any table, and the incident was precisely a process whose
	// in-memory loop had stopped while every persisted row stayed plausible.
	WatcherIdleSeconds *Gauge

	// StuckDivergences counts divergences the reconciler found, attempted to
	// repair, VERIFIED afterwards, and could not fix.
	//
	// It exists because of the 2026-09-17 defect, in which the only signal an
	// operator had was a WARN reading `repaired=1` — a number that was false
	// 906 times in one night while a message stayed missing for five weeks.
	// The old code could not have exported this series even in principle,
	// because it never checked whether the repair worked.
	//
	// A COUNTER rather than a gauge, and labeled by account rather than by
	// mailbox. Counter, because the alertable condition is a RATE that does
	// not fall to zero — `rate(moov_sync_stuck_divergences_total[1h]) > 0`
	// sustained means a mailbox the engine cannot fix on its own, which is the
	// exact shape of the incident and something no snapshot gauge distinguishes
	// from a single transient blip. Account, not mailbox, for the cardinality
	// rule this file opens with: mailbox counts are unbounded per account, and
	// WHICH mailbox is a question the WARN line already answers by name.
	StuckDivergences *Counter

	// UnsyncedSeconds is how long each account has been supervised without
	// ever completing an initial sync.
	//
	// It exists because of the 2026-09-17 defect, in which an account created
	// through the accounts API was never picked up by the supervisor at all,
	// and NOTHING said so. Every existing series was silent by construction:
	// moov_sync_lag_seconds emits no sample for an account that has never
	// synced (an absent series being more honest than a zero);
	// moov_sync_watcher_idle_seconds needs a watcher, and the account had
	// none; moov_sync_stuck_divergences_total needs a reconciler, and the
	// reconciler runs inside the watcher that did not exist. An operator had
	// no series that would have moved, and no series whose ABSENCE was
	// detectable either — the account had never appeared in any of them, so
	// there was nothing for an `absent()` rule to miss.
	//
	// This is that series, and its shape is chosen so the stranded case is a
	// number that RISES rather than a sample that fails to appear. It is
	// emitted from the moment the supervisor takes charge of an account, and
	// it stops being emitted the moment that account's initial sync completes
	// — including the cheap "already complete" case a restarted daemon takes,
	// which is why a healthy deployment exports this for a few seconds after
	// start and then not at all.
	//
	// The alertable condition is therefore simply
	// `moov_sync_unsynced_seconds > 300`: an account that has been the
	// supervisor's responsibility for five minutes and has still not finished
	// one initial sync is either failing to connect (which the logs say) or
	// stranded (which nothing else says).
	//
	// # What it deliberately does NOT cover
	//
	// An account the supervisor never adopted at all exports nothing here
	// either, because this gauge only knows what the supervisor told it. That
	// gap is closed by the fix rather than by the metric: discovery is now
	// periodic, so an eligible account IS adopted, and adoption is what starts
	// this clock. The metric is the proof that the adoption happened and got
	// somewhere, not a substitute for it.
	UnsyncedSeconds *Gauge

	// --- Sieve (E6)

	// SievePushes counts pushes of the managed Sieve script (vacation,
	// filter and forwarding writes all end in one), labeled by result
	// (ok/error). Vacation REPLIES are deliberately not counted anywhere:
	// Dovecot sends them and this server never sees one — a counter would
	// be a guess wearing a unit.
	SievePushes *Counter

	// VerificationMails counts forwarding-verification mails, labeled by
	// result (sent/failed) — the half of the GC-4 flow this server CAN
	// honestly observe.
	VerificationMails *Counter

	// VacationUpdates counts VacationResponse/set applications, labeled by
	// the resulting enabled state — the observable proxy for "vacation
	// state" that does not require a per-account gauge.
	VacationUpdates *Counter

	// --- Credentials (L2 credential lifecycle §4.3)

	// CredentialStates is the number of accounts in each credential state
	// (active, pending, revoked, needs-scope, mailbox-inactive, invalid),
	// computed from the store at scrape time. Disabled accounts (suspended,
	// being deleted) are not counted: their credential is not in use. The
	// alertable condition is any non-zero revoked, needs-scope or
	// mailbox-inactive: each names an operator action.
	CredentialStates *Gauge

	// CredentialChecks counts credential diagnoses by result (revoked,
	// needs-scope, mailbox-inactive, unknown, healthy, unregistered). A
	// throttled report is not a check and is not counted. A rising
	// `unknown` means Mailcow's API is unreachable from moovd; a burst of
	// `healthy` means Mailcow's passdb is refusing logins it should accept
	// (its backend is failing), which is exactly the case the diagnosis
	// exists to keep from becoming a mass revocation.
	CredentialChecks *Counter

	// --- Parser (E4)

	// ParseResults counts MIME parses by which stage of the S4 cascade
	// succeeded (go-message, enmime, salvage) or that it failed outright. The
	// parse-failure RATE is a release-quality signal: a jump means a new class
	// of message in the wild that the corpus does not cover.
	ParseResults *Counter

	// --- Process

	// BuildInfo is the standard always-1 gauge carrying version labels, so a
	// dashboard can annotate a graph with the deploy that changed it.
	BuildInfo *Gauge

	// sseOpen is the running total behind SSEConnections; see
	// AddSSEConnections.
	sseOpen atomic.Int64
}

// New builds the metric set on a fresh registry.
func New() *Metrics {
	r := NewRegistry()
	return NewWithRegistry(r)
}

// NewWithRegistry builds the metric set on an existing registry.
func NewWithRegistry(r *Registry) *Metrics {
	return &Metrics{
		reg: r,

		HTTPRequests: r.Counter("moov_jmap_http_requests_total",
			"JMAP HTTP requests by route and status class."),
		HTTPDuration: r.Histogram("moov_jmap_http_request_duration_seconds",
			"JMAP HTTP request latency by route.", nil),

		MethodCalls: r.Counter("moov_jmap_method_calls_total",
			"JMAP method invocations by method name and outcome."),
		MethodDuration: r.Histogram("moov_jmap_method_duration_seconds",
			"JMAP method latency by method name.", nil),

		AuthAttempts: r.Counter("moov_jmap_auth_attempts_total",
			"JMAP authentication attempts by outcome."),

		SSEConnections: r.Gauge("moov_jmap_sse_connections",
			"Currently open JMAP EventSource connections."),
		SSEEvents: r.Counter("moov_jmap_sse_events_total",
			"Server-sent events emitted by the JMAP EventSource endpoint, by kind."),

		Submissions: r.Counter("moov_submissions_total",
			"EmailSubmission terminal outcomes by result (sent, failed, canceled)."),

		AdminActions: r.Counter("moov_admin_actions_total",
			"Accounts-API administrative writes by action and result (ok, error)."),
		PendingExports: r.Gauge("moov_pending_exports",
			"Export jobs currently pending or running."),
		DelegatedExchanges: r.Counter("moov_delegated_exchanges_total",
			"Delegated sign-in exchanges by result (ok, invalid, account)."),
		DelegatedSessionsActive: r.Gauge("moov_delegated_sessions_active",
			"Delegated sessions that are currently live."),
		WrongHostRefusals: r.Counter("moov_auth_wrong_host_total",
			"Authenticated requests refused because the mailbox signs in through another host, by reason (other_host, unbound, conflict)."),

		SnoozesWoken: r.Counter("moov_snoozes_woken_total",
			"Snoozed messages returned to their origin folder by the waker."),
		MutesApplied: r.Counter("moov_mutes_applied_total",
			"Replies archived because their conversation is muted."),
		ScheduledSends: r.Gauge("moov_scheduled_sends",
			"Submissions currently waiting for a future release, per account."),

		SyncLagSeconds: r.Gauge("moov_sync_lag_seconds",
			"Seconds since each account's most recent sync checkpoint."),
		SyncPasses: r.Counter("moov_sync_passes_total",
			"Completed sync passes by kind and outcome."),
		WatcherState: r.Gauge("moov_sync_watcher_state",
			"Push watcher state per account: 1 watching, 0 idle, -1 failed."),
		BreakerOpen: r.Gauge("moov_sync_breaker_open",
			"1 when an account's circuit breaker is open, 0 otherwise."),
		WatcherIdleSeconds: r.Gauge("moov_sync_watcher_idle_seconds",
			"Seconds since each account's push watcher last did anything observable."),
		StuckDivergences: r.Counter("moov_sync_stuck_divergences_total",
			"Divergences that persisted after the reconciler attempted a repair."),
		UnsyncedSeconds: r.Gauge("moov_sync_unsynced_seconds",
			"Seconds each account has been supervised without completing an initial sync."),

		SievePushes: r.Counter("moov_sieve_script_pushes_total",
			"Managed Sieve script pushes by result (ok, error)."),
		VerificationMails: r.Counter("moov_sieve_verification_mails_total",
			"Forwarding verification mails by result (sent, failed)."),
		VacationUpdates: r.Counter("moov_vacation_updates_total",
			"VacationResponse/set applications by resulting enabled state (true, false)."),
		CredentialStates: r.Gauge("moov_account_credential_state",
			"Accounts per stored-credential state (disabled accounts excluded)."),
		CredentialChecks: r.Counter("moov_credential_check_total",
			"Credential diagnoses after a Mailcow refusal, by result."),

		ParseResults: r.Counter("moov_parse_results_total",
			"MIME parse outcomes by which stage of the cascade produced the result."),

		BuildInfo: r.Gauge("moov_build_info",
			"Always 1; the labels carry the build identity."),
	}
}

// Registry exposes the underlying registry, for the /metrics handler.
func (m *Metrics) Registry() *Registry { return m.reg }

// SetBuildInfo records the running build. Called once at startup.
func (m *Metrics) SetBuildInfo(version, commit, goVersion string) {
	m.BuildInfo.Set(Labels{
		"version": version,
		"commit":  commit,
		"go":      goVersion,
	}, 1)
}

// WatcherStateValue maps a watcher state onto the gauge's encoding.
const (
	WatcherIdle     = 0.0
	WatcherWatching = 1.0
	WatcherFailed   = -1.0
)

// ObserveHTTP records one JMAP HTTP request.
//
// route is the ROUTE PATTERN, never the concrete path: /jmap/download/{accountId}
// is one series, while the paths it matches are unbounded. Getting this backwards
// is the classic way to blow up a metrics store.
func (m *Metrics) ObserveHTTP(route string, status int, d time.Duration) {
	l := Labels{"route": route, "status": statusClass(status)}
	m.HTTPRequests.Inc(l)
	m.HTTPDuration.ObserveDuration(Labels{"route": route}, d)
}

// ObserveMethod records one JMAP method invocation.
func (m *Metrics) ObserveMethod(method, outcome string, d time.Duration) {
	m.MethodCalls.Inc(Labels{"method": method, "outcome": outcome})
	m.MethodDuration.ObserveDuration(Labels{"method": method}, d)
}

// AddSSEConnections adjusts the live EventSource connection count (W4a).
//
// The running total is kept here as an atomic rather than by giving Gauge an
// Add method: a gauge series is a value, and two handlers incrementing it
// concurrently through read-modify-write on the registry would need the
// registry's lock held across both halves. One atomic counter, one Set, and
// the gauge stays a plain value — no change to the registry's shape.
func (m *Metrics) AddSSEConnections(delta float64) {
	n := m.sseOpen.Add(int64(delta))
	m.SSEConnections.Set(nil, float64(n))
}

// IncSSEEvents counts one emitted server-sent event.
func (m *Metrics) IncSSEEvents(kind string) {
	m.SSEEvents.Inc(Labels{"kind": kind})
}

// The submission results Submissions counts. They are constants rather than
// bare strings because the three are a closed set — the outbox's terminal
// states — and a typo'd label would silently create a fourth series that no
// dashboard queries.
const (
	// SubmissionSent is a message the SMTP server accepted (the 250 was read
	// and persisted). It says nothing about DELIVERY, which happens after the
	// relay takes ownership and is not observable from here.
	SubmissionSent = "sent"
	// SubmissionFailed is a submission that reached a permanent end: a 5xx, or
	// the transient retry cap.
	SubmissionFailed = "failed"
	// SubmissionCanceled is an undo inside the window.
	SubmissionCanceled = "canceled"
)

// IncSubmission counts one terminal submission outcome.
//
// Called once per submission at the point the outcome becomes final and
// persisted, never on the intermediate transitions: a transient re-queue is
// not a failure (the message may still go out), and counting it as one would
// make the failure rate report retries rather than lost mail.
func (m *Metrics) IncSubmission(result string) {
	m.Submissions.Inc(Labels{"result": result})
}

// The results of an administrative write, as constants for the same reason
// the submission results are: the exporter, the service and the tests must
// agree on three strings the compiler does not check.
const (
	// AdminOK is a write that completed.
	AdminOK = "ok"
	// AdminError is a write that did not, for any reason — a refusal, an
	// upstream failure, a validation error. The DETAIL is in the audit row
	// and the log; this label exists to be rated, not to be diagnosed.
	AdminError = "error"
)

// IncAdminAction counts one finished administrative write (M1).
//
// It satisfies accounts.Observer by construction, which is what lets the
// accounts service count without importing this package: the seam is declared
// where it is used, as every other observer seam in this repository is.
func (m *Metrics) IncAdminAction(action, result string) {
	m.AdminActions.Inc(Labels{"action": action, "result": result})
}

// SetPendingExports records the current export queue depth (M1).
//
// It satisfies accounts.PendingGauge by construction, the same way.
func (m *Metrics) SetPendingExports(n int) {
	m.PendingExports.Set(nil, float64(n))
}

// The delegated-exchange result labels (M2).
//
// These three strings are the SAME vocabulary internal/jmaphttp declares as
// DelegatedExchangeOK / …Invalid / …Account, which that package cannot import
// from here (it must not depend on the exporter — see DelegatedObserver). The
// agreement between the two is pinned by a test in cmd/moovd, exactly as the
// submission constants are, because nothing else checks it.
const (
	// DelegatedOK is an exchange that issued a session.
	DelegatedOK = "ok"
	// DelegatedInvalid is a refused token — the contract's single 401.
	DelegatedInvalid = "invalid"
	// DelegatedAccount is a verified token whose account cannot sign in.
	DelegatedAccount = "account"
)

// IncDelegatedExchange counts one delegated sign-in exchange outcome (M2).
func (m *Metrics) IncDelegatedExchange(result string) {
	m.DelegatedExchanges.Inc(Labels{"result": result})
}

// SetDelegatedSessionsActive records how many delegated sessions are live.
//
// Set from a scrape-time collector rather than at issue/logout; see the field
// for why a counter pair would drift.
func (m *Metrics) SetDelegatedSessionsActive(n int64) {
	m.DelegatedSessionsActive.Set(nil, float64(n))
}

// IncWrongHost counts one authentication refused by the host binding. It
// satisfies jmaphttp.WrongHostRecorder, discovered there by type assertion on
// the request recorder; cmd/moovd pins the assertion at compile time.
func (m *Metrics) IncWrongHost(reason string) {
	m.WrongHostRefusals.Inc(Labels{"reason": reason})
}

// IncSievePush counts one managed-script push (E6). result: "ok"/"error".
func (m *Metrics) IncSievePush(result string) {
	m.SievePushes.Inc(Labels{"result": result})
}

// IncVerificationMail counts one forwarding verification mail (E6).
// result: "sent"/"failed".
func (m *Metrics) IncVerificationMail(result string) {
	m.VerificationMails.Inc(Labels{"result": result})
}

// IncVacationUpdate counts one vacation configuration change (E6).
func (m *Metrics) IncVacationUpdate(enabled bool) {
	label := "false"
	if enabled {
		label = "true"
	}
	m.VacationUpdates.Inc(Labels{"enabled": label})
}

// IncCredentialCheck counts one credential diagnosis by its result. The
// result strings are internal/credcheck's Result values; the daemon adapts
// one to the other (cmd/moovd), so this package stays free of the diagnosis.
func (m *Metrics) IncCredentialCheck(result string) {
	m.CredentialChecks.Inc(Labels{"result": result})
}

// IncStuckDivergence counts one divergence that survived a verified repair
// attempt (the 2026-09-17 defect).
func (m *Metrics) IncStuckDivergence(accountID int64) {
	m.StuckDivergences.Inc(Labels{"account": strconv.FormatInt(accountID, 10)})
}

// IncSnoozeWoken counts one snoozed message returned to its folder (L3 E4).
func (m *Metrics) IncSnoozeWoken() { m.SnoozesWoken.Inc(nil) }

// IncMuteApplied counts one reply archived by the mute rule (L3 E4).
func (m *Metrics) IncMuteApplied() { m.MutesApplied.Inc(nil) }

// SetScheduledSends records how many submissions an account has waiting for a
// future release (L3 E4).
//
// A gauge SET at collection time rather than incremented on every schedule,
// for the same reason SyncLagSeconds is: the number is a property of the queue
// at this instant, and a counter pair (scheduled/unscheduled) would drift the
// first time a process restarted mid-window.
func (m *Metrics) SetScheduledSends(accountID int64, n int) {
	m.ScheduledSends.Set(Labels{"account_id": strconv.FormatInt(accountID, 10)}, float64(n))
}

// statusClass buckets an HTTP status into its class ("2xx", "4xx", ...).
//
// The class rather than the code, on purpose: the codes this server returns are
// few, but a label of raw codes invites an unbounded set the moment a proxy
// injects one, and every alert worth writing is expressed over classes anyway.
func statusClass(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	case status >= 500:
		return "5xx"
	default:
		return strconv.Itoa(status)
	}
}
