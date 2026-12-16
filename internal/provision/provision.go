package provision

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/sieve"
	"github.com/GrupoNU/moov/internal/store"
	"github.com/GrupoNU/moov/internal/submit"
)

// Errors this package returns.
var (
	// ErrInvalidCredentials is returned when the user's password does not
	// authenticate against Dovecot. It is deliberately distinguishable from
	// every other failure: it is the only one the END USER can fix, and the
	// only one that is not an operational problem.
	ErrInvalidCredentials = errors.New("provision: the mailbox password was rejected by the mail server")

	// ErrMailboxUnusable is returned when the mailbox exists but cannot serve
	// Moov — it is disabled, or it denies one of imap/smtp/sieve, so an app
	// password would authenticate against nothing.
	ErrMailboxUnusable = errors.New("provision: the mailbox does not permit the access Moov needs")

	// ErrOrphanedAppPassword is returned when provisioning failed AND the app
	// password it created could not be removed. It is the one error an
	// operator must act on by hand; its message carries the name and id.
	ErrOrphanedAppPassword = errors.New("provision: an app password was left behind on Mailcow")

	// ErrInvalidRequest is returned for a request this package will not act
	// on, such as an empty password.
	ErrInvalidRequest = errors.New("provision: invalid request")

	// ErrSieveAccessMissing is returned when a credential opens IMAP but
	// ManageSieve refuses it: it was created without the Sieve protocol.
	// Registering it would give an account whose mail syncs while Filters,
	// Forwarding and Vacation fail on every call — which is what 12 of 14
	// pilot accounts did.
	ErrSieveAccessMissing = errors.New("provision: the app password does not allow Sieve " +
		"(Mailcow sieve_access); edit it in Mailcow and tick Sieve next to IMAP and SMTP, then register it again")

	// ErrSMTPAccessMissing is returned when a credential that must be able to
	// send is refused by submission AUTH: it was created without SMTP.
	ErrSMTPAccessMissing = errors.New("provision: the app password does not allow SMTP " +
		"(Mailcow smtp_access); edit it in Mailcow and tick SMTP next to IMAP and Sieve, then register it again")

	// ErrCredentialTooBroad is returned when an operator-supplied app password
	// can send but the account's state forbids sending (it is read-only).
	// Storing it would put SMTP back on a mailbox whose lock IS the absence of
	// SMTP (decision A-2).
	ErrCredentialTooBroad = errors.New("provision: the app password allows SMTP but the account is read-only; " +
		"untick SMTP on it in Mailcow, or create one with IMAP and Sieve only")

	// ErrAccountNotMintable is returned when the account's state forbids
	// holding a credential at all: it is suspended, disabled, or being
	// deleted (decision A-2). Nothing is minted and Mailcow is not called.
	ErrAccountNotMintable = errors.New("provision: the account's state does not permit a credential")

	// ErrMintInProgress is returned when another process is minting a
	// credential for the same account (§4.2 step 3). Nothing was changed;
	// running the operation again once the other one finished is safe.
	ErrMintInProgress = errors.New("provision: a credential is already being minted for this account")

	// ErrNotProvisioned is returned by Reissue for an address Moov holds no
	// account for.
	ErrNotProvisioned = errors.New("provision: no account is provisioned for this address")
)

// SieveValidator proves a credential opens ManageSieve.
//
// It returns ErrSieveAccessMissing when the server refuses the credential,
// and any other error for a problem that is not about the credential.
type SieveValidator interface {
	ValidateSieve(ctx context.Context, cfg sieve.Config) error
}

// IMAPValidator performs step 1 of the flow: proving a password works by
// logging in with it.
//
// It is an interface over internal/imap rather than a direct dependency so
// that the flow — and specifically the proof that the password is not
// persisted — is testable without a Dovecot.
type IMAPValidator interface {
	// Validate attempts an IMAP LOGIN with cfg and closes the connection.
	//
	// It returns ErrInvalidCredentials for a rejected password, and any other
	// error for a problem that is not the user's fault.
	Validate(ctx context.Context, cfg imap.Config) error
}

// SMTPValidator proves a credential opens submission.
//
// It returns ErrSMTPAccessMissing when the server refuses the credential at
// AUTH, and any other error for a problem that is not about the credential.
type SMTPValidator interface {
	ValidateSMTP(ctx context.Context, cfg submit.Config) error
}

// Nudger tells the running daemon that a credential changed. It is the same
// seam the accounts API uses for a freshly provisioned mailbox
// (accounts.SyncNudger); see that type for why it is an accelerator and never
// the mechanism.
type Nudger interface {
	Nudge()
}

// MailcowAPI is the slice of internal/mailcow this flow uses.
type MailcowAPI interface {
	GetMailbox(ctx context.Context, mailbox string) (mailcow.Mailbox, error)
	GetDomain(ctx context.Context, domain string) (mailcow.Domain, error)
	GetPasswordPolicy(ctx context.Context) (mailcow.PasswordPolicy, error)
	CreateAppPassword(ctx context.Context, req mailcow.CreateAppPasswordRequest) (mailcow.AppPassword, error)
	// DeleteAppPassword deletes an app password OF THE NAMED MAILBOX: the
	// implementation verifies the id belongs to it before writing (A-5).
	DeleteAppPassword(ctx context.Context, mailbox string, id int64) error
}

// AccountStore is the slice of internal/store this flow uses.
//
// Note what is absent: there is no method here that takes a user password, in
// any form. The narrowness is the point — the interface makes storing one
// impossible rather than merely discouraged.
//
// Note also what replaced SetAccountCredentials: SwapCredential, which writes
// the sealed secret AND its registry row in one transaction. There is no
// longer a way to store a secret without recording which credential it is.
type AccountStore interface {
	GetAccountByEmailFold(ctx context.Context, email string) (store.Account, error)
	CreateAccount(ctx context.Context, a store.Account) (store.Account, error)
	DeleteAccount(ctx context.Context, accountID int64) error

	TryLockCredentialMint(ctx context.Context, accountID int64) (release func(), err error)
	SwapCredential(ctx context.Context, p store.SwapCredentialParams) (*store.CredentialRecord, error)
	SetCredentialState(ctx context.Context, accountID, appPasswordID int64, state string) error
}

// Sealer is the slice of internal/crypto this flow uses.
type Sealer interface {
	Seal(plaintext, aad []byte) ([]byte, error)
}

// Config is the non-secret configuration of a Provisioner: how to reach
// Dovecot for the validation login.
type Config struct {
	// IMAPHost is the Dovecot hostname. Required. Inside the Moov deployment
	// this is the Mailcow container alias "dovecot".
	IMAPHost string

	// IMAPPort defaults to imap.DefaultPort (143, STARTTLS).
	IMAPPort int

	// IMAPServerName is the name Dovecot's certificate is verified against,
	// which is legitimately different from IMAPHost inside Docker (S1 H2).
	IMAPServerName string

	// IMAPInsecureSkipVerify disables certificate verification for the
	// validation login. DEVELOPMENT ONLY; see imap.Config.
	IMAPInsecureSkipVerify bool

	// SieveHost and SievePort locate ManageSieve for the Sieve proof. They
	// default to IMAPHost and sieve.DefaultPort (4190), the same defaults
	// moovd uses; the certificate name and the verification setting are the
	// IMAP ones, because it is the same Dovecot.
	SieveHost string
	SievePort int

	// SMTPHost, SMTPPort and SMTPServerName locate submission for the SMTP
	// proof. SMTPPort defaults to 587 and SMTPServerName to IMAPServerName
	// (one certificate serves the whole mail host). SMTPHost has no default:
	// it is required only when an SMTP validator is installed.
	SMTPHost       string
	SMTPPort       int
	SMTPServerName string
}

// Normalize fills in defaults and validates.
func (c Config) Normalize() (Config, error) {
	if c.IMAPHost == "" {
		return c, fmt.Errorf("%w: IMAPHost is required", ErrInvalidRequest)
	}
	if c.IMAPPort == 0 {
		c.IMAPPort = imap.DefaultPort
	}
	if c.SieveHost == "" {
		c.SieveHost = c.IMAPHost
	}
	if c.SievePort == 0 {
		c.SievePort = sieve.DefaultPort
	}
	if c.SMTPPort == 0 {
		c.SMTPPort = 587
	}
	if c.SMTPServerName == "" {
		c.SMTPServerName = c.IMAPServerName
	}
	return c, nil
}

// Provisioner runs the ADR §4 flow.
type Provisioner struct {
	cfg      Config
	validate IMAPValidator
	api      MailcowAPI
	sealer   Sealer
	accounts AccountStore
	log      *slog.Logger

	// sieve and smtp, when set, prove a credential on those protocols before
	// it replaces anything. See WithSieveValidator and WithSMTPValidator.
	sieve SieveValidator
	smtp  SMTPValidator

	// nudger, when set, is told after a credential was swapped.
	nudger Nudger
}

// WithSieveValidator makes every credential that carries Sieve be proven
// against ManageSieve before it is stored - minted or operator-supplied - and
// refused with ErrSieveAccessMissing when Sieve is not granted. It returns p.
//
// A deployment that does not run Sieve through Moov (MOOV_SIEVE_ENABLED=0)
// installs none, and the proof is skipped with a log line that says so.
func (p *Provisioner) WithSieveValidator(v SieveValidator) *Provisioner {
	p.sieve = v
	return p
}

// WithSMTPValidator makes every credential that carries SMTP be proven by a
// submission AUTH before it is stored. Config.SMTPHost must be set. It
// returns p.
func (p *Provisioner) WithSMTPValidator(v SMTPValidator) *Provisioner {
	p.smtp = v
	return p
}

// WithNudger installs the daemon nudge of §4.2 step 8. It returns p.
func (p *Provisioner) WithNudger(n Nudger) *Provisioner {
	p.nudger = n
	return p
}

// New builds a Provisioner. Every dependency is required; logger may be nil,
// in which case slog's default is used.
func New(cfg Config, v IMAPValidator, api MailcowAPI, sealer Sealer, accounts AccountStore, logger *slog.Logger) (*Provisioner, error) {
	cfg, err := cfg.Normalize()
	if err != nil {
		return nil, err
	}
	if v == nil || api == nil || sealer == nil || accounts == nil {
		return nil, fmt.Errorf("%w: validator, api, sealer and accounts are all required", ErrInvalidRequest)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Provisioner{
		cfg: cfg, validate: v, api: api, sealer: sealer, accounts: accounts,
		log: logger.With("component", "provision"),
	}, nil
}

// Request is one provisioning request.
//
// Password is the user's own mailbox password. It is used for the validation
// login and then discarded: it is not stored on the Provisioner, not copied
// into any struct that outlives Provision, and never logged. The field is a
// string rather than a []byte because that is what imap.Config takes; the
// package makes no attempt to pretend it can be reliably zeroed in Go.
type Request struct {
	// Email is the mailbox address. Required.
	Email string

	// Password is the user's mailbox password. Required unless AppPassword is
	// set.
	Password string

	// AppPassword bypasses Mailcow and registers a pre-existing app password:
	// manual mode (decision A-7), for an installation that will not give Moov
	// a Mailcow write key.
	//
	// The value is proven on IMAP, ManageSieve and submission, sealed, and
	// recorded in the registry as source = operator. No Mailcow API call is
	// made and no Mailcow id is recorded, so Moov cannot retire it later.
	//
	// When it is set, Password is not used and need not be supplied: the app
	// password IS the credential being validated.
	AppPassword string
}

// Result is what a successful provisioning produced.
//
// It carries no secret: not the user's password, not the app password, not the
// ciphertext. A caller that wants to report success has everything it needs,
// and a caller that logs the whole struct leaks nothing.
type Result struct {
	// Account is the persisted account row.
	Account store.Account

	// AppPasswordID is the Mailcow row id of the minted app password. Zero
	// when Request.AppPassword was used, because no Mailcow row was created
	// by us.
	AppPasswordID int64

	// AppPasswordName is the Mailcow app_name, for an operator looking at the
	// Mailcow UI. Empty in the AppPassword case.
	AppPasswordName string

	// Scopes is what the stored credential was proven to carry.
	Scopes []mailcow.Protocol

	// Source is store.CredentialSourceMoov or store.CredentialSourceOperator.
	Source string

	// Superseded is the registry row of the credential this one replaced, or
	// nil when the account had none.
	Superseded *store.CredentialRecord

	// SupersededRetired reports that the superseded credential was deleted
	// from Mailcow. It is false when there was none, when it was an
	// operator's (Moov never deletes those, A-5), or when the delete failed -
	// in which case RetireErr says why and the credential is still live in
	// Mailcow, recorded as superseded.
	SupersededRetired bool
	RetireErr         error
}

// Provision runs the full flow and returns the provisioned account.
//
// It starts from a HUMAN proof - the mailbox password, or an app password an
// operator typed - validates it with a real IMAP LOGIN, and then either mints
// a credential through the one minting path (mint.go, §4.2) or, in direct
// mode, proves and registers the operator's.
//
// The address is lower-cased first, so `User@x` and `user@x` are one account
// on every path that can create one.
//
// On any failure after an app password was created, it is deleted again
// before returning; if that deletion fails too, the error wraps
// ErrOrphanedAppPassword and names what was left behind.
func (p *Provisioner) Provision(ctx context.Context, req Request) (Result, error) {
	req.Email = NormalizeAddress(req.Email)
	if req.Email == "" {
		return Result{}, fmt.Errorf("%w: Email is required", ErrInvalidRequest)
	}
	if req.Password == "" && req.AppPassword == "" {
		return Result{}, fmt.Errorf("%w: either Password or AppPassword is required", ErrInvalidRequest)
	}

	// The logger is bound to the mailbox and NOTHING else. Every log line in
	// this function inherits it, so there is no path by which a later "just
	// add the credential for debugging" edit lands in a line that already
	// carries an address.
	log := p.log.With("mailbox", req.Email)
	log.Info("provisioning account")

	// --- the human proof: a real IMAP LOGIN --------------------------------
	//
	// The credential under test is the app password in direct mode, and the
	// user's own password otherwise. Either way this is a real authenticated
	// session against the Dovecot Moov will sync.
	credential := req.Password
	direct := req.AppPassword != ""
	if direct {
		credential = req.AppPassword
	}

	if err := p.validate.Validate(ctx, p.imapConfig(req.Email, credential)); err != nil {
		// The error from the IMAP layer is already redacted of the password;
		// it is wrapped rather than replaced so the operator keeps the
		// server's own diagnostic.
		return Result{}, fmt.Errorf("validating the mailbox credential: %w", err)
	}
	log.Info("credential validated against dovecot", "direct_app_password", direct)

	// --- the account row ----------------------------------------------------
	//
	// It must exist before anything else: the minting lock is keyed on its id
	// and the seal is bound to it (crypto.AccountAAD), which is what stops a
	// ciphertext from being moved between accounts. A new row is created with
	// credential_state 'pending' — a state the sync engine explicitly does not
	// act on — and removed again if this call does not complete, so a failed
	// provisioning leaves nothing behind in either system.
	account, created, err := p.upsertAccount(ctx, req.Email)
	if err != nil {
		return Result{}, err
	}
	undo := func(cause error) error {
		if !created {
			return cause
		}
		if delErr := p.accounts.DeleteAccount(context.WithoutCancel(ctx), account.ID); delErr != nil {
			log.Error("could not remove the pending account row after a failed provisioning",
				"account_id", account.ID, "error", delErr)
		}
		return cause
	}

	var res Result
	if direct {
		res, err = p.registerOperatorCredential(ctx, log, account, credential)
	} else {
		res, err = p.mint(ctx, log, account, false)
	}
	if err != nil {
		return Result{}, undo(err)
	}

	// --- the user's password is discarded -----------------------------------
	//
	// There is nothing to do here, and that is the point: it was never written
	// to the store, never put in a log line, and never copied anywhere that
	// outlives this call. `credential` is a local of a function that is about
	// to return.
	log.Info("account provisioned",
		"account_id", res.Account.ID, "app_password_id", res.AppPasswordID, "source", res.Source)
	return res, nil
}

// NormalizeAddress is the one spelling of a mailbox address Moov stores:
// trimmed and lower case. Mailcow lower-cases its usernames, so this is also
// the spelling Mailcow knows the mailbox by.
func NormalizeAddress(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// upsertAccount returns the existing account row for an address, or creates
// one, and says which.
//
// Re-provisioning an existing account is a supported operation — it is what an
// expired or revoked credential requires — so an existing row is reused rather
// than being an error. Its credential is simply replaced by the caller.
//
// The lookup ignores case, so a row created before addresses were normalized
// is found rather than duplicated.
func (p *Provisioner) upsertAccount(ctx context.Context, email string) (store.Account, bool, error) {
	existing, err := p.accounts.GetAccountByEmailFold(ctx, email)
	switch {
	case err == nil:
		return existing, false, nil
	case errors.Is(err, store.ErrNotFound):
		// Fall through to creation.
	default:
		return store.Account{}, false, fmt.Errorf("looking up account %q: %w", email, err)
	}

	created, err := p.accounts.CreateAccount(ctx, store.Account{
		Email:          email,
		IMAPHost:       p.cfg.IMAPHost,
		IMAPPort:       p.cfg.IMAPPort,
		IMAPServerName: p.cfg.IMAPServerName,
		IMAPUsername:   email,
		// No credential yet: 'pending' is a state the sync engine does not act
		// on, so a crash between here and the swap leaves an inert row rather
		// than a half-configured account.
		CredentialState: store.CredentialPending,
		State:           store.AccountActive,
	})
	if err != nil {
		return store.Account{}, false, fmt.Errorf("creating account %q: %w", email, err)
	}
	return created, true, nil
}

func (p *Provisioner) imapConfig(username, password string) imap.Config {
	return imap.Config{
		Host:               p.cfg.IMAPHost,
		Port:               p.cfg.IMAPPort,
		Username:           username,
		Password:           password,
		TLSServerName:      p.cfg.IMAPServerName,
		InsecureSkipVerify: p.cfg.IMAPInsecureSkipVerify,
	}
}

func (p *Provisioner) sieveConfig(username, password string) sieve.Config {
	return sieve.Config{
		Host:               p.cfg.SieveHost,
		Port:               p.cfg.SievePort,
		Username:           username,
		Password:           password,
		TLSServerName:      p.cfg.IMAPServerName,
		InsecureSkipVerify: p.cfg.IMAPInsecureSkipVerify,
	}
}

func (p *Provisioner) smtpConfig(username, password string) submit.Config {
	return submit.Config{
		Host:               p.cfg.SMTPHost,
		Port:               p.cfg.SMTPPort,
		Username:           username,
		Password:           password,
		TLSServerName:      p.cfg.SMTPServerName,
		InsecureSkipVerify: p.cfg.IMAPInsecureSkipVerify,
	}
}
