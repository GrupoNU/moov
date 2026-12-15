package mail

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/GrupoNU/moov/internal/jmap"
	"github.com/GrupoNU/moov/internal/mailhtml"
	"github.com/GrupoNU/moov/internal/parser"
)

// Deps is everything the mail methods read through.
//
// Every field is an interface, which is what makes the handlers testable with
// fakes and keeps this package's dependency on the store confined to
// adapter.go. Construct it with NewDeps for the real store-backed wiring, or
// literally in tests.
type Deps struct {
	Mailboxes MailboxReader
	Emails    EmailReader
	Threads   ThreadReader
	Blobs     BlobReader
	State     StateReader

	// Search answers Email/query (J3). It takes translated filters, so the
	// decisions about what this server can answer stay in query.go.
	Search SearchReader

	// Changes feeds Email/changes and Mailbox/changes (J3).
	Changes ChangesReader

	// ThreadChanges feeds Thread/changes (L3 epic E4). nil makes that method
	// answer the cannotCalculateChanges refusal it answered through J3, which
	// is the honest degradation for a deployment whose schema predates
	// migration 0009 — see handleThreadChanges.
	ThreadChanges ThreadChangeReader

	// Snippets answers SearchSnippet/get (RFC 8621 §5, L3 epic E3). Required
	// by RegisterQueryMethods: a search surface that cannot say WHY a message
	// matched is the half of E3 the plan calls exceeding both references, so
	// it is mounted with the query family rather than optionally.
	Snippets SnippetReader

	// Writer applies Email/set mutations (W1). It stays nil on a read-only
	// deployment, in which case RegisterSetMethods must not be called — the
	// session then keeps advertising the truth the old way.
	Writer EmailWriter

	// Mailboxer applies Mailbox/set mutations (W2). Same rule as Writer: nil
	// means the folder-mutation surface is not mounted.
	Mailboxer MailboxWriter

	// Creator applies Email/set creates (W3: assembled drafts, appended and
	// reflected). nil keeps create answering the honest refusal it answered
	// before W3, so a deployment that mounts W1/W2 writes without the append
	// path stays valid.
	Creator EmailCreator

	// Submissions is the EmailSubmission surface (W3): the outbox queue's
	// JMAP-facing reads and writes. Required by RegisterSubmissionMethods,
	// unused elsewhere.
	Submissions SubmissionStore

	// Identities is the RFC 8621 §6 surface. Required by
	// RegisterSubmissionMethods alongside Submissions: an identity is what a
	// submission sends AS, so the two are mounted together or not at all.
	Identities IdentityStore

	// Prefs is the per-account preference surface (L3 epic E0), served under
	// the vendor capability jmap.CapPrefs. Required by RegisterPrefsMethods.
	//
	// It is OPTIONAL for the submission path, which consults it for the
	// account's undo window and falls back to UndoWindow when it is nil: a
	// deployment may serve mail without the preference capability, and
	// submission.go's undoWindowFor documents why that fallback must degrade
	// rather than fail.
	Prefs PrefsStore

	// Triage is the snooze/mute surface (L3 epic E4), served under the vendor
	// capability jmap.CapTriage. Required by RegisterTriageMethods, unused
	// elsewhere: nothing in the standard mail surface consults it, which is
	// what keeps a deployment that does not mount the triage capability
	// completely unaffected by its existence.
	Triage TriageStore

	// UndoWindow is the undo-send window (W-A3): a submission's not_before is
	// its creation time plus this. RegisterSubmissionMethods clamps it to the
	// [5s, 30s] range the config contract states; zero means the 10s default.
	//
	// Since E0 it is the DEFAULT rather than the only value: an account with a
	// stored undoSendSeconds preference overrides it per submission
	// (undoWindowFor). It remains the value used by accounts that have never
	// chosen one, which is most of them.
	UndoWindow time.Duration

	// Sieve is the RFC 9661 SieveScript surface (L3 epic E6). Required by
	// RegisterSieveMethods, unused elsewhere.
	Sieve SieveStore

	// Vacation is the RFC 8621 §8 VacationResponse surface (E6). Required by
	// RegisterVacationMethods.
	Vacation VacationStore

	// Filters and Forwarding are the vendor rule-model surface (E6, GC-4)
	// under jmap.CapFilters. Required together by RegisterFilterMethods.
	Filters    FilterStore
	Forwarding ForwardingStore

	// Quota is the RFC 9425 surface (E6). Required by RegisterQuotaMethods.
	Quota QuotaReader

	// SubmissionObserver, when set, is told once per submission CANCELED here
	// (W4b metrics). The outbox reports its own terminal outcomes — sent and
	// failed — but a cancel never reaches it: the row is CAS'd out of 'queued'
	// before any executor can claim it, so this is the only place an undo is
	// observable. nil is valid and means "count nothing", which keeps every
	// existing test constructing Deps without a metrics registry.
	SubmissionObserver SubmissionObserver

	// MailboxDelimiter is the IMAP hierarchy separator this account's server
	// uses, which Mailbox/set composes full paths with. Empty means "/", which
	// is what our Dovecot reports (S1/S2) and what nearly every server uses.
	//
	// It is configuration rather than a value read per call because the reader
	// contract does not carry it: MailboxRow has no delimiter, deliberately —
	// JMAP expresses hierarchy with parentId, so the READ path never needs one
	// (contracts.go).
	MailboxDelimiter string

	// SearchWindow overrides how deep Email/query looks. The zero value means
	// DefaultSearchWindow, which is the store's own cap; tests set it smaller
	// to exercise the truncation paths without seeding 200 messages.
	//
	// It may never EXCEED the store's cap: the store would silently clamp, and
	// Email/query's "a short result set means the window was not filled, so
	// this total is exact" reasoning would then be wrong. RegisterQueryMethods
	// enforces that.
	SearchWindow int

	// Limits are the server's declared limits. The same struct the session
	// advertises must be passed here, because CheckObjectsInGet is the
	// enforcement point for maxObjectsInGet and declared == applied is an AC
	// (jmaphttp/server_test.go).
	Limits jmap.Limits

	// ParserLimits bound the on-demand re-parse that produces bodyValues. The
	// zero value means parser.DefaultLimits.
	ParserLimits parser.Limits

	// SanitizeHTML is layer 1 of ADR-001 §5's three: the server-side policy
	// every text/html bodyValue passes through before it leaves moovd
	// (bodyValuesFor). nil means mailhtml.Sanitize — the secure default, so a
	// Deps built without it can never serve raw HTML. A test that genuinely
	// needs the sender's bytes sets parser.NoSanitize, which is conspicuous by
	// name.
	SanitizeHTML parser.SanitizeHook

	// Log is where unclassified failures go (fault.go). nil falls back to
	// slog.Default() rather than to a discard handler, deliberately: a Deps
	// built without one must still be AUDIBLE, because silence is the defect
	// this field was added to fix.
	Log *slog.Logger
}

// StateReader supplies the "state" string each /get response carries.
//
// RFC 8620 §5.1 defines it as "A (preferably short) string representing the
// state on the server for all the data of this type in the account", and §5.2
// makes it the cursor a client passes to /changes. J3 owns /changes; this
// interface exists now so that the state strings J2 emits are already the ones
// J3 will have to honor, rather than a stub J3 must replace everywhere.
type StateReader interface {
	MailboxState(ctx context.Context, accountID int64) (string, error)
	EmailState(ctx context.Context, accountID int64) (string, error)
	ThreadState(ctx context.Context, accountID int64) (string, error)
}

// RegisterGetMethods registers the get-family mail methods (J2) on a registry.
//
// It is the single entry point cmd/moovd calls, so adding a method is a change
// here rather than in the daemon. J3's query/changes family gets its own
// RegisterQueryMethods alongside this one, sharing the same Deps.
//
// It panics on a nil dependency, matching Registry.Register's own contract:
// a missing reader is a wiring bug that must fail at startup, never at the
// first request that touches it.
func RegisterGetMethods(registry *jmap.Registry, deps *Deps) {
	if registry == nil || deps == nil {
		panic("mail: RegisterGetMethods requires a registry and deps")
	}
	if deps.Mailboxes == nil || deps.Emails == nil || deps.Threads == nil || deps.State == nil {
		panic("mail: RegisterGetMethods requires Mailboxes, Emails, Threads and State readers")
	}
	if deps.ParserLimits == (parser.Limits{}) {
		deps.ParserLimits = parser.DefaultLimits()
	}
	if deps.SanitizeHTML == nil {
		deps.SanitizeHTML = mailhtml.Sanitize
	}

	registry.Register("Mailbox/get", jmap.CapMail, deps.handleMailboxGet)
	registry.Register("Thread/get", jmap.CapMail, deps.handleThreadGet)
	registry.Register("Email/get", jmap.CapMail, deps.handleEmailGet)
}

// RegisterQueryMethods registers the query/changes mail methods (J3).
//
// It is separate from RegisterGetMethods because the two epics have disjoint
// scopes and either can be mounted without the other — which is also what lets
// J2's tests keep registering only the get family. cmd/moovd calls both.
//
// The /queryChanges methods are registered even though they only ever decline:
// a client that sees unknownMethod concludes the server is partial, whereas
// cannotCalculateChanges is a conforming answer it knows how to handle
// (changes.go documents the decision against RFC 8620 §5.6).
func RegisterQueryMethods(registry *jmap.Registry, deps *Deps) {
	if registry == nil || deps == nil {
		panic("mail: RegisterQueryMethods requires a registry and deps")
	}
	if deps.Search == nil || deps.Changes == nil || deps.State == nil {
		panic("mail: RegisterQueryMethods requires Search, Changes and State readers")
	}
	if deps.Snippets == nil {
		panic("mail: RegisterQueryMethods requires a Snippets reader for SearchSnippet/get")
	}
	// A window deeper than the store's own cap cannot be honored: the store
	// clamps, and Email/query would then believe an exhausted result set was a
	// truncated one. Failing at startup beats serving a wrong total.
	if deps.SearchWindow > DefaultSearchWindow {
		panic(fmt.Sprintf("mail: SearchWindow %d exceeds the store's cap of %d",
			deps.SearchWindow, DefaultSearchWindow))
	}

	registry.Register("Email/query", jmap.CapMail, deps.handleEmailQuery)
	registry.Register("Email/changes", jmap.CapMail, deps.handleEmailChanges)
	registry.Register("Mailbox/changes", jmap.CapMail, deps.handleMailboxChanges)
	registry.Register("Email/queryChanges", jmap.CapMail, deps.handleEmailQueryChanges)
	registry.Register("Mailbox/queryChanges", jmap.CapMail, deps.handleMailboxQueryChanges)

	// Mailbox/query (RFC 8621 §2.3), added in L3 epic E1. It needs the mailbox
	// reader rather than the search repertoire: a folder list is bounded by the
	// shape of the data, so it is filtered in memory out of the same single
	// query Mailbox/get already runs (mailbox_query.go).
	if deps.Mailboxes == nil {
		panic("mail: RegisterQueryMethods requires a Mailboxes reader for Mailbox/query")
	}
	registry.Register("Mailbox/query", jmap.CapMail, deps.handleMailboxQuery)

	// Thread/changes is registered even though it only ever declines, for the
	// same reason the /queryChanges pair is: a conforming refusal a client knows
	// how to recover from beats an unknownMethod it reads as a broken server.
	// The full decision — why it is declined rather than implemented, and what
	// would close it — is on handleThreadChanges.
	registry.Register("Thread/changes", jmap.CapMail, deps.handleThreadChanges)

	// SearchSnippet/get (RFC 8621 §5), added in L3 epic E3. It belongs to the
	// query family rather than the get family despite its name: it takes a
	// FILTER, it is meaningless without a search, and §5 defines it entirely in
	// terms of "the same filter as passed to Email/query".
	registry.Register("SearchSnippet/get", jmap.CapMail, deps.handleSearchSnippetGet)
}

// RegisterSetMethods registers the write-family mail methods (W1: Email/set;
// W2: Mailbox/set).
//
// Separate from the get and query families for the same reason those are
// separate from each other: disjoint epics, independently mountable, and a
// read-only deployment simply never calls this.
//
// It panics on a missing dependency, matching the other registrars: a /set
// surface with nothing to write through is a wiring bug that must fail at
// startup, never at the first click that tries to archive a message.
//
// Mailbox/set additionally needs Mailboxes (to read the tree it composes paths
// from) and Search (to enumerate a folder's messages for
// onDestroyRemoveEmails). Both are already required by the get and query
// families, so a deployment that mounts writes has them.
func RegisterSetMethods(registry *jmap.Registry, deps *Deps) {
	if registry == nil || deps == nil {
		panic("mail: RegisterSetMethods requires a registry and deps")
	}
	if deps.Writer == nil || deps.Emails == nil || deps.State == nil {
		panic("mail: RegisterSetMethods requires Writer, Emails and State")
	}
	if deps.Mailboxer == nil || deps.Mailboxes == nil || deps.Search == nil {
		panic("mail: RegisterSetMethods requires Mailboxer, Mailboxes and Search for Mailbox/set")
	}

	registry.Register("Email/set", jmap.CapMail, deps.handleEmailSet)
	registry.Register("Mailbox/set", jmap.CapMail, deps.handleMailboxSet)
}
