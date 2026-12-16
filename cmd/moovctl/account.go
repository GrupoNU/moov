package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/GrupoNU/moov/internal/config"
	"github.com/GrupoNU/moov/internal/crypto"
	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/provision"
	"github.com/GrupoNU/moov/internal/store"
)

// Environment variables read by the account commands.
const (
	envDatabaseURL    = config.EnvDatabaseURL
	envIMAPHost       = "MOOV_IMAP_HOST"
	envIMAPPort       = "MOOV_IMAP_PORT"
	envIMAPServerName = "MOOV_IMAP_SERVER_NAME"

	// The ManageSieve endpoint, under the same names and defaults moovd uses
	// (internal/config): host = the IMAP host, port 4190, and the whole
	// Sieve proof skipped when the deployment turns Sieve off.
	envSieveHost    = "MOOV_SIEVE_HOST"
	envSievePort    = "MOOV_SIEVE_PORT"
	envSieveEnabled = "MOOV_SIEVE_ENABLED"

	// envAccountPassword names the variable a non-interactive run reads the
	// mailbox password from. The value below is the variable's NAME; no
	// password is compiled into this binary.
	//
	// #nosec G101 -- an environment variable name, not a credential.
	envAccountPassword = "MOOV_ACCOUNT_PASSWORD"

	// defaultIMAPHost is the Mailcow Dovecot container alias on the shared
	// Docker network, which is where Moov runs (ADR §4).
	defaultIMAPHost = "dovecot"
)

func accountCommand(ctx context.Context, e *env, args []string) error {
	const subcommands = "add, list, disable, manage, rotate-credential, migrate-credentials, retire-app-password"
	if len(args) == 0 {
		return usageErrorf("account needs a subcommand (%s)", subcommands)
	}
	switch args[0] {
	case "add":
		return accountAdd(ctx, e, args[1:])
	case "list":
		return accountList(ctx, e, args[1:])
	case "disable":
		return accountDisable(ctx, e, args[1:])
	case "manage":
		return accountManage(ctx, e, args[1:])
	case "rotate-credential":
		return accountRotateCredential(ctx, e, args[1:])
	case "migrate-credentials":
		return accountMigrateCredentials(ctx, e, args[1:])
	case "retire-app-password":
		return accountRetireAppPassword(ctx, e, args[1:])
	default:
		return usageErrorf("unknown account subcommand %q (want one of: %s)", args[0], subcommands)
	}
}

// accountAdd runs the ADR §4 provisioning flow for one mailbox.
func accountAdd(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account add", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	appPassword := fs.Bool("app-password", false,
		"manual mode: register an app password an operator created in Mailcow instead of minting "+
			"one through the Mailcow API (the value is prompted for, proven on IMAP, ManageSieve and "+
			"SMTP, and encrypted before storage; Moov records it as operator-made and cannot retire it)")
	replace := fs.Bool("replace", false,
		"replace the credential of an account that is already provisioned "+
			"(without it, adding an existing address is refused as a duplicate)")
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account add [-app-password] [-replace] <email>\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return usageErrorf("account add needs exactly one email address")
	}
	// One spelling per mailbox: lower case, as Mailcow stores it. `User@x`
	// and `user@x` are the same account from here on.
	email := provision.NormalizeAddress(fs.Arg(0))
	if email == "" || !strings.Contains(email, "@") {
		return usageErrorf("%q is not an email address", email)
	}

	// The master key first: without it nothing can be stored, and saying so
	// before a database connection is opened is the cheaper failure.
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		return err
	}

	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	// Before the password is asked for: a duplicate is refused without making
	// the operator type a secret for nothing.
	if err := refuseDuplicate(ctx, st, email, *replace); err != nil {
		return err
	}

	// --- the credential ---------------------------------------------------
	//
	// Never from a command-line argument.
	prompt := fmt.Sprintf("Mailbox password for %s: ", email)
	if *appPassword {
		prompt = fmt.Sprintf("Existing Mailcow app password for %s: ", email)
	}
	secret, err := readSecret(e, prompt, envAccountPassword)
	if err != nil {
		return err
	}
	if secret == "" {
		return errors.New("no password was given")
	}

	// --- dependencies -----------------------------------------------------
	//
	// In -app-password mode the Mailcow API is not used at all, so its
	// configuration is not required. Demanding an admin API key to register a
	// credential an operator already created by hand would be gratuitous —
	// and would put the broadest secret on the host for no reason.
	var api provision.MailcowAPI = unavailableMailcowAPI{}
	if !*appPassword {
		client, err := mailcowClient(ctx, e)
		if err != nil {
			return err
		}
		api = client
	}

	// Every credential is proven on every protocol it carries before it is
	// stored, minted or hand-made: an app password can open IMAP and be
	// refused by ManageSieve or by submission, and such an account syncs mail
	// while Filters or sending fail on every call.
	p, err := newProvisioner(e, api, keyring, st)
	if err != nil {
		return err
	}

	req := provision.Request{Email: email}
	if *appPassword {
		req.AppPassword = secret
	} else {
		req.Password = secret
	}

	res, err := p.Provision(ctx, req)
	if err != nil {
		return explainMintError(email, err)
	}

	// stdout carries the result; nothing here is a secret.
	outf(e.stdout, "Provisioned %s (account %d).\n", res.Account.Email, res.Account.ID)
	if res.AppPasswordID != 0 {
		outf(e.stdout, "  Mailcow app password: %s (id %d), %s, minted by Moov.\n",
			res.AppPasswordName, res.AppPasswordID, scopeList(res.Scopes))
	} else {
		outf(e.stdout, "  Registered an operator-made app password, proven on %s.\n",
			strings.Join(provision.ScopeNames(res.Scopes), "+"))
		outf(e.stdout, "  Moov did not mint it and will never delete it: "+
			"remove it in the Mailcow UI when this account is deleted.\n")
	}
	(&credentialOps{out: e.stdout}).reportSuperseded(res.Account.Email, res)
	outf(e.stdout, "  The mailbox password was not stored.\n")
	return nil
}

// errDuplicateAccount is returned when `account add` names an address that is
// already provisioned.
var errDuplicateAccount = errors.New("the account already exists")

// accountLookup is the one store method refuseDuplicate needs.
type accountLookup interface {
	GetAccountByEmailFold(ctx context.Context, email string) (store.Account, error)
}

// refuseDuplicate makes `account add` an ADD: an address that already has an
// account is refused (acceptance criterion 9), whatever case it was typed in.
//
// Re-provisioning used to be what `add` silently did on a second run, which is
// how a typo in the case of an address could create a second account, and how
// re-running a command replaced a working credential without saying so.
// Replacing is still possible and is now a decision: -replace, or
// `rotate-credential` when Moov holds a Mailcow write key.
//
// An account row that never received a credential (a provisioning that was
// interrupted) is not a duplicate: finishing it is what `add` is for.
func refuseDuplicate(ctx context.Context, st accountLookup, email string, replace bool) error {
	existing, err := st.GetAccountByEmailFold(ctx, email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	case replace, len(existing.IMAPAppPassword) == 0:
		return nil
	}
	return fmt.Errorf("%w: %s is already provisioned as %s (account %d). "+
		"To replace its credential use `moovctl account rotate-credential %s`, or `account add -replace`",
		errDuplicateAccount, email, existing.Email, existing.ID, email)
}

// accountList prints the provisioned accounts.
func accountList(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account list", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 0 {
		return usageErrorf("account list takes no arguments")
	}

	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	accounts, err := st.ListAccounts(ctx)
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		outln(e.stdout, "No accounts are provisioned.")
		return nil
	}
	creds, err := st.ActiveCredentials(ctx)
	if err != nil {
		return err
	}
	return writeAccountList(e.stdout, accounts, creds)
}

// accountDisable stops the engine from syncing an account without deleting
// anything.
func accountDisable(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account disable", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account disable <email>\n\n"+
			"Stops syncing the account. Its stored mail and credentials are kept,\n"+
			"and the Mailcow app password is NOT revoked.\n")
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return usageErrorf("account disable needs exactly one email address")
	}
	email := provision.NormalizeAddress(fs.Arg(0))

	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	account, err := st.GetAccountByEmailFold(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no account for %s", email)
		}
		return err
	}
	if account.State == store.AccountDisabled {
		outf(e.stdout, "%s is already disabled.\n", email)
		return nil
	}

	if err := st.SetAccountState(ctx, account.ID, store.AccountDisabled); err != nil {
		return err
	}

	outf(e.stdout, "Disabled %s (account %d). Its mail and credentials are kept.\n",
		email, account.ID)
	// Say the thing that is not obvious: disabling does not revoke.
	outf(e.stdout,
		"  The Mailcow app password is still valid; revoke it in the Mailcow UI to cut access.\n")
	return nil
}

// accountManage hands an account to the accounts API, or takes it back
// (security audit 2026-12-15, AUTHZ-6).
//
// A service-account key reaches only the mailboxes the API manages: the ones
// it created, and the ones an operator names here. Everything else in the
// key's domain - people's mailboxes - answers the key with the generic 404.
// This is the deliberate, audited-by-shell exception, e.g. for a portal
// mailbox that was provisioned by hand before the API existed.
func accountManage(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account manage", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	release := fs.Bool("release", false, "take the account back: the accounts API answers 404 for it again")
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account manage [-release] <email>\n\n"+
			"Lets a service-account key of the account's domain read, change, suspend,\n"+
			"export and delete this account. Mailboxes the accounts API created are\n"+
			"managed already; use this only for one it did not create.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return usageErrorf("account manage needs exactly one email address")
	}
	email := provision.NormalizeAddress(fs.Arg(0))

	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	account, err := st.GetAccountByEmailFold(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no account for %s", email)
		}
		return err
	}
	if account.APIManaged == !*release {
		if *release {
			outf(e.stdout, "%s is not managed by the accounts API.\n", email)
		} else {
			outf(e.stdout, "%s is already managed by the accounts API.\n", email)
		}
		return nil
	}
	if err := st.SetAccountAPIManaged(ctx, account.ID, !*release); err != nil {
		return err
	}
	if *release {
		outf(e.stdout, "Released %s: the accounts API answers 404 for it now.\n", email)
		return nil
	}
	outf(e.stdout, "%s is now managed by the accounts API: a key for its domain can\n", email)
	outf(e.stdout, "  read, change, suspend, export (all of its mail) and delete it.\n")
	return nil
}

// unavailableMailcowAPI stands in for the Mailcow client in -app-password
// mode, where no API key is configured.
//
// Every method fails loudly. It is not a silent no-op: reaching one of these
// would mean the direct path took a branch it should not have, and a
// provisioning flow that silently skipped creating a credential would be far
// worse than one that stops.
type unavailableMailcowAPI struct{}

var errMailcowNotConfigured = errors.New(
	"the Mailcow API is not configured (this command was run with -app-password)")

func (unavailableMailcowAPI) GetMailbox(context.Context, string) (mailcow.Mailbox, error) {
	return mailcow.Mailbox{}, errMailcowNotConfigured
}

func (unavailableMailcowAPI) CreateAppPassword(context.Context, mailcow.CreateAppPasswordRequest) (mailcow.AppPassword, error) {
	return mailcow.AppPassword{}, errMailcowNotConfigured
}

func (unavailableMailcowAPI) GetDomain(context.Context, string) (mailcow.Domain, error) {
	return mailcow.Domain{}, errMailcowNotConfigured
}

func (unavailableMailcowAPI) GetPasswordPolicy(context.Context) (mailcow.PasswordPolicy, error) {
	return mailcow.PasswordPolicy{}, errMailcowNotConfigured
}

func (unavailableMailcowAPI) DeleteAppPassword(context.Context, string, int64) error {
	return errMailcowNotConfigured
}

// openStore connects to the database described by the environment —
// MOOV_DATABASE_URL plus MOOV_DATABASE_PASSWORD_FILE, read by the same
// function moovd uses, so the CLI run inside moovd's container connects
// exactly as the daemon does.
func openStore(ctx context.Context) (*store.Store, error) {
	dsn, err := config.DatabaseURLFromEnv()
	if err != nil {
		return nil, err
	}
	if dsn == "" {
		return nil, fmt.Errorf("%s is not set", envDatabaseURL)
	}
	st, err := store.Open(ctx, store.Config{DSN: dsn})
	if err != nil {
		return nil, fmt.Errorf("connecting to the database: %w", err)
	}
	return st, nil
}

// imapConfigFromEnv builds the provisioning config for the validation login.
func imapConfigFromEnv() (provision.Config, error) {
	cfg := provision.Config{
		IMAPHost:       envOr(envIMAPHost, defaultIMAPHost),
		IMAPServerName: os.Getenv(envIMAPServerName),
	}
	if v := os.Getenv(envIMAPPort); v != "" {
		var port int
		if _, err := fmt.Sscanf(v, "%d", &port); err != nil {
			return provision.Config{}, fmt.Errorf("%s: %q is not a port number", envIMAPPort, v)
		}
		cfg.IMAPPort = port
	}
	if cfg.IMAPPort == 0 {
		cfg.IMAPPort = imap.DefaultPort
	}
	cfg.SMTPHost = envOr(envSMTPHost, config.DefaultSMTPHost)
	cfg.SMTPServerName = os.Getenv(envSMTPServerName)
	if v := os.Getenv(envSMTPPort); v != "" {
		var port int
		if _, err := fmt.Sscanf(v, "%d", &port); err != nil || port < 1 || port > 65535 {
			return provision.Config{}, fmt.Errorf("%s: %q is not a port number", envSMTPPort, v)
		}
		cfg.SMTPPort = port
	}
	cfg.SieveHost = os.Getenv(envSieveHost)
	if v := os.Getenv(envSievePort); v != "" {
		var port int
		if _, err := fmt.Sscanf(v, "%d", &port); err != nil || port < 1 || port > 65535 {
			return provision.Config{}, fmt.Errorf("%s: %q is not a port number", envSievePort, v)
		}
		cfg.SievePort = port
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
