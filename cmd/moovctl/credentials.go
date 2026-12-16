package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/GrupoNU/moov/internal/config"
	"github.com/GrupoNU/moov/internal/crypto"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/provision"
	"github.com/GrupoNU/moov/internal/store"
)

// The credential-lifecycle commands (docs/specs/L2-credential-lifecycle.md
// §4.4): rotate-credential, migrate-credentials, retire-app-password, and the
// registry columns of `account list`.
//
// Each command is a method on credentialOps, which reaches the store, the
// Mailcow API and the minting path through three narrow interfaces. That is
// what lets the acceptance criteria be tested as written - "migrate-credentials
// without -apply performs no write, to the store or to Mailcow" is asserted on
// doubles that count their writes - rather than inferred from reading the code.

// Environment variables read by the credential commands, under the names and
// defaults moovd uses (internal/config).
const (
	envSMTPHost       = "MOOV_SMTP_HOST"
	envSMTPPort       = "MOOV_SMTP_PORT"
	envSMTPServerName = "MOOV_SMTP_SERVER_NAME"
)

// defaultMinAge is how long an app password must have been deactivated before
// `retire-app-password -delete` removes it (decision A-4): long enough for a
// weekly job or a phone that was switched off to show up as "Login denied" in
// Mailcow's log.
const defaultMinAge = 7 * 24 * time.Hour

// credentialStore is the slice of internal/store these commands use.
type credentialStore interface {
	ListAccounts(ctx context.Context) ([]store.Account, error)
	GetAccountByEmailFold(ctx context.Context, email string) (store.Account, error)
	ActiveCredential(ctx context.Context, accountID int64) (store.CredentialRecord, error)
	ActiveCredentials(ctx context.Context) (map[int64]store.CredentialRecord, error)
	ResolveActiveCredential(ctx context.Context, accountID, appPasswordID int64, name string, scopes []string) error
	RecordRetirementStep(ctx context.Context, rec store.CredentialRecord) error
	CredentialStateSince(ctx context.Context, accountID, appPasswordID int64) (string, time.Time, error)
}

// credentialMailcow is the slice of internal/mailcow these commands use. The
// two writes both take the mailbox as well as the id: the client verifies the
// id belongs to it before writing (decision A-5).
type credentialMailcow interface {
	ListAppPasswords(ctx context.Context, mailbox string) ([]mailcow.AppPassword, error)
	SetAppPasswordActive(ctx context.Context, mailbox string, id int64, active bool) error
	DeleteAppPassword(ctx context.Context, mailbox string, id int64) error
}

// credentialMinter is the minting path (provision.Provisioner.Reissue).
type credentialMinter interface {
	Reissue(ctx context.Context, email string, opts provision.ReissueOptions) (provision.Result, error)
}

// credentialOpener decrypts an account's stored secret, so that it can be
// matched against Mailcow's hashes. The plaintext never leaves the function
// that asked for it.
type credentialOpener interface {
	Open(envelope, aad []byte) ([]byte, error)
}

// credentialOps carries the dependencies of the credential commands.
type credentialOps struct {
	st     credentialStore
	mc     credentialMailcow
	minter credentialMinter
	opener credentialOpener
	now    func() time.Time
	out    io.Writer
}

// --- list ---------------------------------------------------------------------

// writeAccountList prints the provisioned accounts with their credential's
// registry facts: who made it, which Mailcow app password it is, what it
// carries and when it was last proven (acceptance criterion 8).
func writeAccountList(w io.Writer, accounts []store.Account, creds map[int64]store.CredentialRecord) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	outln(tw, "ID\tEMAIL\tSTATE\tCREDENTIAL\tSOURCE\tMAILCOW-ID\tSCOPES\tVERIFIED\tKEY\tIMAP\tCREATED")
	for _, a := range accounts {
		// The KEY column is the credential's master key id, read from the
		// envelope header WITHOUT decrypting. It is what tells an operator
		// whether a rotation still has rows to re-seal.
		key := "-"
		if len(a.IMAPAppPassword) > 0 {
			if id, err := crypto.EnvelopeKeyID(a.IMAPAppPassword); err == nil {
				key = fmt.Sprintf("%d", id)
			} else {
				key = "invalid"
			}
		}

		source, mailcowID, scopes, verified := "-", "-", "-", "-"
		if c, ok := creds[a.ID]; ok {
			source = c.Source
			// "unknown" is not "-": the account HAS a credential, Moov just
			// cannot name it yet (an operator's, before migrate-credentials).
			mailcowID, scopes, verified = "unknown", "unknown", "never"
			if c.MailcowAppPasswordID != nil {
				mailcowID = strconv.FormatInt(*c.MailcowAppPasswordID, 10)
			}
			if len(c.Scopes) > 0 {
				scopes = strings.Join(c.Scopes, "+")
			}
			if c.VerifiedAt != nil {
				verified = c.VerifiedAt.UTC().Format("2006-01-02 15:04")
			}
		}

		outf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s:%d\t%s\n",
			a.ID, a.Email, accountStateLabel(a), a.CredentialState, source, mailcowID, scopes,
			verified, key, a.IMAPHost, a.IMAPPort, a.CreatedAt.UTC().Format("2006-01-02"))
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	// Addresses that differ only in case are two accounts for one mailbox.
	// The database refuses new ones; historical ones are reported here.
	seen := map[string]string{}
	for _, a := range accounts {
		folded := strings.ToLower(a.Email)
		if other, dup := seen[folded]; dup {
			outf(w, "\nWARNING: %s and %s differ only in case and are the same mailbox. Remove one.\n",
				other, a.Email)
			continue
		}
		seen[folded] = a.Email
	}
	return nil
}

// accountStateLabel is the account's state as the credential rules read it
// (decision A-2), most restrictive first.
func accountStateLabel(a store.Account) string {
	switch {
	case a.DeletingSince != nil:
		return "deleting"
	case a.Suspended:
		return "suspended"
	case a.State != store.AccountActive:
		return string(a.State)
	case a.ReadOnly:
		return "read-only"
	default:
		return string(a.State)
	}
}

// --- rotate-credential --------------------------------------------------------

// rotate replaces one account's credential through the minting path and
// prints old -> new.
func (o *credentialOps) rotate(ctx context.Context, email string) error {
	email = provision.NormalizeAddress(email)
	account, err := o.account(ctx, email)
	if err != nil {
		return err
	}
	before := "none"
	if prev, err := o.st.ActiveCredential(ctx, account.ID); err == nil {
		if prev.MailcowAppPasswordID == nil {
			prev = o.resolveOperatorCredential(ctx, account, prev)
		}
		before = describeCredential(prev)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}

	res, err := o.minter.Reissue(ctx, account.Email, provision.ReissueOptions{})
	if err != nil {
		return explainMintError(email, err)
	}

	outf(o.out, "Rotated the credential of %s (account %d).\n", account.Email, account.ID)
	outf(o.out, "  %s -> Mailcow app password %d (%s), %s, minted by Moov.\n",
		before, res.AppPasswordID, res.AppPasswordName, scopeList(res.Scopes))
	o.reportSuperseded(account.Email, res)
	outf(o.out, "  A running moovd uses the new credential from its next connection.\n")
	return nil
}

// resolveOperatorCredential identifies, by Mailcow's hashes, which app
// password an operator-made credential of unknown id is, and records the id on
// the active registry row BEFORE that row is superseded - the same step
// migrate-credentials takes - so the output can name it and
// retire-app-password recognizes it later.
//
// It is a report, not a precondition: if Mailcow cannot be read or nothing
// matches, the rotation goes on and the old credential stays "unknown id".
func (o *credentialOps) resolveOperatorCredential(ctx context.Context, a store.Account, prev store.CredentialRecord) store.CredentialRecord {
	if o.mc == nil {
		return prev
	}
	list, err := o.mc.ListAppPasswords(ctx, provision.NormalizeAddress(a.Email))
	if err != nil {
		return prev
	}
	inUse, _ := o.identify(a, list)
	if inUse == nil {
		return prev
	}
	scopes := provision.ScopeNames(inUse.Protocols())
	if err := o.st.ResolveActiveCredential(ctx, a.ID, inUse.ID, inUse.Name, scopes); err != nil {
		return prev
	}
	id := inUse.ID
	prev.MailcowAppPasswordID, prev.Name, prev.Scopes = &id, inUse.Name, scopes
	return prev
}

// reportSuperseded says what became of the credential that was replaced.
func (o *credentialOps) reportSuperseded(email string, res provision.Result) {
	prev := res.Superseded
	switch {
	case prev == nil:
	case res.SupersededRetired:
		outf(o.out, "  The previous app password (id %d) was deleted from Mailcow.\n", *prev.MailcowAppPasswordID)
	case res.RetireErr != nil:
		outf(o.out, "  WARNING: the previous app password (id %d) could NOT be deleted and is still live: %v\n",
			*prev.MailcowAppPasswordID, res.RetireErr)
		outf(o.out, "    moovctl account retire-app-password %s %d -deactivate\n", email, *prev.MailcowAppPasswordID)
	case prev.MailcowAppPasswordID != nil:
		outf(o.out, "  The previous app password (id %d) was made by an operator and was left in Mailcow.\n",
			*prev.MailcowAppPasswordID)
		outf(o.out, "  Once nobody signs in with it, start its retirement:\n")
		outf(o.out, "    moovctl account retire-app-password %s %d -deactivate\n", email, *prev.MailcowAppPasswordID)
	default:
		outf(o.out, "  The previous app password was made by an operator and was left in Mailcow.\n")
	}
}

// --- migrate-credentials ------------------------------------------------------

// migrate moves every account that runs on an operator-made app password onto
// one Moov minted.
//
// Without apply it is a DRY RUN: it reads the store and Mailcow and writes to
// neither (acceptance criterion 7). With apply it runs the minting path per
// account and then lists the operator-made app passwords left on the mailbox,
// with the commands that retire them. It deletes nothing itself: an operator's
// app password may be what a person types to sign in, or what their phone
// uses, and only a person can know that (spec §5 step 4).
func (o *credentialOps) migrate(ctx context.Context, apply bool) error {
	accounts, err := o.st.ListAccounts(ctx)
	if err != nil {
		return err
	}
	creds, err := o.st.ActiveCredentials(ctx)
	if err != nil {
		return err
	}

	if !apply {
		outln(o.out, "DRY RUN: nothing is written to Moov or to Mailcow. Re-run with -apply to migrate.")
		outln(o.out)
	}

	var candidates, migrated, failed, skipped int
	for _, a := range accounts {
		cred, has := creds[a.ID]
		if len(a.IMAPAppPassword) == 0 && !has {
			continue // never provisioned: nothing to migrate
		}
		if has && cred.Source == store.CredentialSourceMoov {
			continue
		}
		candidates++
		mailbox := provision.NormalizeAddress(a.Email)
		outf(o.out, "%s (account %d)\n", a.Email, a.ID)

		scopes, err := provision.DeriveScopes(a, false)
		if err != nil {
			skipped++
			outf(o.out, "  SKIPPED: %s account; a credential is never minted for it.\n\n", accountStateLabel(a))
			continue
		}

		list, err := o.mc.ListAppPasswords(ctx, mailbox)
		if err != nil {
			failed++
			outf(o.out, "  FAILED: could not list the mailbox's app passwords in Mailcow: %v\n\n", err)
			continue
		}
		inUse, known := o.identify(a, list)
		switch {
		case inUse != nil:
			outf(o.out, "  runs on: Mailcow app password %d (%s), made by an operator.\n", inUse.ID, describeAppPassword(*inUse))
		case known:
			outf(o.out, "  runs on: an app password that is NO LONGER in Mailcow (none of the %d listed matches the stored secret).\n", len(list))
		default:
			outf(o.out, "  runs on: unknown id (Mailcow returned no comparable hash; %d app passwords on the mailbox).\n", len(list))
		}

		if !apply {
			outf(o.out, "  would mint: a new app password with %s, and store it.\n", scopeList(scopes))
			o.listLeftovers(mailbox, list, 0, "would be left in Mailcow")
			outln(o.out)
			continue
		}

		// Record which app password the account ran on BEFORE replacing it, so
		// the superseded registry row carries the id and `retire-app-password`
		// can recognize it later.
		if inUse != nil && has && cred.MailcowAppPasswordID == nil {
			if err := o.st.ResolveActiveCredential(ctx, a.ID, inUse.ID, inUse.Name,
				provision.ScopeNames(inUse.Protocols())); err != nil && !errors.Is(err, store.ErrNotFound) {
				failed++
				outf(o.out, "  FAILED: could not record the current app password's id: %v\n\n", err)
				continue
			}
		}

		res, err := o.minter.Reissue(ctx, a.Email, provision.ReissueOptions{})
		if err != nil {
			failed++
			outf(o.out, "  FAILED: %v\n  The account still runs on its previous credential.\n\n", explainMintError(mailbox, err))
			continue
		}
		migrated++
		outf(o.out, "  migrated: now on Mailcow app password %d (%s), %s, minted by Moov.\n",
			res.AppPasswordID, res.AppPasswordName, scopeList(res.Scopes))

		after, err := o.mc.ListAppPasswords(ctx, mailbox)
		if err != nil {
			outf(o.out, "  could not list what is left on the mailbox: %v\n\n", err)
			continue
		}
		o.listLeftovers(mailbox, after, res.AppPasswordID, "left in Mailcow")
		outln(o.out)
	}

	switch {
	case candidates == 0:
		outln(o.out, "Every account already runs on a credential Moov minted. Nothing to migrate.")
	case !apply:
		outf(o.out, "%d account(s) would be migrated, %d skipped.\n", candidates-skipped-failed, skipped)
	default:
		outf(o.out, "%d migrated, %d failed, %d skipped.\n", migrated, failed, skipped)
		if migrated > 0 {
			outln(o.out, "Before retiring a leftover, confirm with each person how they sign in to Moov:")
			outln(o.out, "an operator-made app password may be the one they type.")
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d account(s) could not be migrated", failed)
	}
	return nil
}

// listLeftovers prints the app passwords on a mailbox other than the one Moov
// now runs on, each with the command that starts its retirement.
func (o *credentialOps) listLeftovers(mailbox string, list []mailcow.AppPassword, current int64, what string) {
	var rest []mailcow.AppPassword
	for _, ap := range list {
		if ap.ID != current {
			rest = append(rest, ap)
		}
	}
	if len(rest) == 0 {
		return
	}
	slices.SortFunc(rest, func(a, b mailcow.AppPassword) int { return int(a.ID - b.ID) })
	outf(o.out, "  %s (%d), not made by Moov:\n", what, len(rest))
	for _, ap := range rest {
		outf(o.out, "    id %d  %s\n", ap.ID, describeAppPassword(ap))
		outf(o.out, "      moovctl account retire-app-password %s %d -deactivate\n", mailbox, ap.ID)
	}
}

// identify finds which of a mailbox's app passwords is the one the account's
// stored secret belongs to, by Mailcow's own hashes.
//
// known is false when no answer is possible: the secret does not decrypt, or
// Mailcow returned hashes in a scheme Moov cannot verify. A nil result with
// known true is a definite "none of these".
func (o *credentialOps) identify(a store.Account, list []mailcow.AppPassword) (inUse *mailcow.AppPassword, known bool) {
	if len(a.IMAPAppPassword) == 0 || o.opener == nil {
		return nil, false
	}
	secret, err := o.opener.Open(a.IMAPAppPassword, crypto.AccountAAD(a.ID))
	if err != nil {
		return nil, false
	}
	known = true
	for i := range list {
		matched, verifiable := list[i].Matches(string(secret))
		if matched {
			return &list[i], true
		}
		if !verifiable {
			known = false
		}
	}
	return nil, known
}

// --- retire-app-password ------------------------------------------------------

// retireAction is which step of the two-step retirement was asked for.
type retireAction int

const (
	retireDeactivate retireAction = iota + 1
	retireReactivate
	retireDelete
)

// retire runs one step of the two-step retirement (decision A-4) on one app
// password of one mailbox.
//
// Three refusals come before any write (acceptance criterion 5):
//
//   - the id is not one of THIS mailbox's app passwords;
//   - the id is the credential the account runs on - by the registry, and,
//     when the registry does not know the id yet (an operator's credential
//     that was never migrated), by matching the stored secret against
//     Mailcow's hash. When that cannot be decided either way, the answer is
//     no: this is the mistake that nearly deleted a live credential on the
//     pilot;
//   - for -delete, the app password was not deactivated at least minAge ago.
//
// force lifts the last one, and the "cannot be decided" case of the second.
// Nothing lifts the first, and nothing lifts a positive identification as the
// active credential.
func (o *credentialOps) retire(ctx context.Context, email string, id int64, action retireAction, minAge time.Duration, force bool) error {
	email = provision.NormalizeAddress(email)
	account, err := o.account(ctx, email)
	if err != nil {
		return err
	}
	mailbox := provision.NormalizeAddress(account.Email)

	list, err := o.mc.ListAppPasswords(ctx, mailbox)
	if err != nil {
		return fmt.Errorf("listing the app passwords of %s in Mailcow: %w", mailbox, err)
	}
	var target *mailcow.AppPassword
	for i := range list {
		if list[i].ID == id && strings.EqualFold(list[i].Mailbox, mailbox) {
			target = &list[i]
		}
	}
	if target == nil {
		return fmt.Errorf("app password %d is not one of %s's: refusing to touch it (it does not exist, "+
			"or it belongs to another mailbox)", id, mailbox)
	}

	active, err := o.st.ActiveCredential(ctx, account.ID)
	hasActive := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	switch {
	case hasActive && active.MailcowAppPasswordID != nil && *active.MailcowAppPasswordID == id:
		return fmt.Errorf("app password %d is the credential %s runs on: refusing. "+
			"Rotate first (moovctl account rotate-credential %s), then retire the old one", id, mailbox, mailbox)
	case hasActive && active.MailcowAppPasswordID != nil:
		// The registry names another id as active: this one is not it.
	default:
		// The registry cannot name the active credential. Decide by the hash.
		matched, verifiable := false, false
		if secret, openErr := o.open(account); openErr == nil {
			matched, verifiable = target.Matches(secret)
		}
		switch {
		case matched:
			return fmt.Errorf("app password %d is the credential %s runs on (its hash matches the stored secret): "+
				"refusing. Rotate first (moovctl account rotate-credential %s)", id, mailbox, mailbox)
		case !verifiable && !force:
			return fmt.Errorf("cannot tell whether app password %d is the credential %s runs on "+
				"(the registry has no id for it and Mailcow's hash is not comparable): refusing. "+
				"Rotate first (moovctl account rotate-credential %s), or pass -force if you are certain",
				id, mailbox, mailbox)
		}
	}

	rec := store.CredentialRecord{
		AccountID:            account.ID,
		MailcowAppPasswordID: &id,
		Mailbox:              mailbox,
		Name:                 target.Name,
		Scopes:               provision.ScopeNames(target.Protocols()),
		// A row that already exists keeps its own source; this is only what a
		// NEW row is labeled, and an id the registry never held is by
		// definition not one Moov minted.
		Source: store.CredentialSourceOperator,
	}

	switch action {
	case retireDeactivate:
		if err := o.mc.SetAppPasswordActive(ctx, mailbox, id, false); err != nil {
			return fmt.Errorf("deactivating app password %d in Mailcow: %w", id, err)
		}
		rec.State = store.CredentialRowDeactivated
		if err := o.st.RecordRetirementStep(ctx, rec); err != nil {
			return fmt.Errorf("app password %d IS deactivated in Mailcow, but recording it failed: %w", id, err)
		}
		outf(o.out, "Deactivated app password %d (%s) of %s. It is NOT deleted.\n", id, target.Name, mailbox)
		outf(o.out, "  Anything still using it is now answered \"Login denied\" in Mailcow's log, without a ban.\n")
		outf(o.out, "  Watch for that for %s, then:\n", formatAge(minAge))
		outf(o.out, "    moovctl account retire-app-password %s %d -delete\n", mailbox, id)
		outf(o.out, "  To undo:\n    moovctl account retire-app-password %s %d -reactivate\n", mailbox, id)
		return nil

	case retireReactivate:
		if err := o.mc.SetAppPasswordActive(ctx, mailbox, id, true); err != nil {
			return fmt.Errorf("reactivating app password %d in Mailcow: %w", id, err)
		}
		rec.State = store.CredentialRowSuperseded
		if err := o.st.RecordRetirementStep(ctx, rec); err != nil {
			return fmt.Errorf("app password %d IS active again in Mailcow, but recording it failed: %w", id, err)
		}
		outf(o.out, "Reactivated app password %d (%s) of %s.\n", id, target.Name, mailbox)
		return nil

	case retireDelete:
		if !force {
			if target.IsActive() {
				return fmt.Errorf("app password %d is still active in Mailcow: deactivate it first "+
					"(moovctl account retire-app-password %s %d -deactivate) and observe it for %s, or pass -force",
					id, mailbox, id, formatAge(minAge))
			}
			state, since, err := o.st.CredentialStateSince(ctx, account.ID, id)
			switch {
			case errors.Is(err, store.ErrNotFound) || (err == nil && state != store.CredentialRowDeactivated):
				return fmt.Errorf("app password %d is inactive in Mailcow, but Moov did not deactivate it and "+
					"cannot tell for how long: run -deactivate to start the %s observation window, or pass -force",
					id, formatAge(minAge))
			case err != nil:
				return err
			}
			if age := o.now().Sub(since); age < minAge {
				return fmt.Errorf("app password %d was deactivated %s ago; -min-age is %s. "+
					"It can be deleted on %s, or now with -force",
					id, formatAge(age), formatAge(minAge), since.Add(minAge).UTC().Format("2006-01-02 15:04 UTC"))
			}
		}
		if err := o.mc.DeleteAppPassword(ctx, mailbox, id); err != nil {
			return fmt.Errorf("deleting app password %d in Mailcow: %w", id, err)
		}
		rec.State = store.CredentialRowRetired
		if err := o.st.RecordRetirementStep(ctx, rec); err != nil {
			return fmt.Errorf("app password %d IS deleted from Mailcow, but recording it failed: %w", id, err)
		}
		outf(o.out, "Deleted app password %d (%s) of %s from Mailcow.\n", id, target.Name, mailbox)
		return nil
	}
	return usageErrorf("retire-app-password needs one of -deactivate, -reactivate or -delete")
}

// --- shared helpers -----------------------------------------------------------

func (o *credentialOps) account(ctx context.Context, email string) (store.Account, error) {
	a, err := o.st.GetAccountByEmailFold(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Account{}, fmt.Errorf("no account for %s", email)
		}
		return store.Account{}, err
	}
	return a, nil
}

func (o *credentialOps) open(a store.Account) (string, error) {
	if len(a.IMAPAppPassword) == 0 || o.opener == nil {
		return "", errors.New("no stored secret")
	}
	secret, err := o.opener.Open(a.IMAPAppPassword, crypto.AccountAAD(a.ID))
	if err != nil {
		return "", err
	}
	return string(secret), nil
}

// explainMintError adds the operator's next step to the minting failures that
// have one.
func explainMintError(email string, err error) error {
	switch {
	case errors.Is(err, provision.ErrMintInProgress):
		return fmt.Errorf("%w. Another moovctl, or moovd, is minting for %s right now; nothing was changed. "+
			"Run the command again in a moment", err, email)
	case errors.Is(err, provision.ErrAccountNotMintable):
		return fmt.Errorf("%w. A credential is never minted for a suspended, disabled or deleting account", err)
	default:
		return err
	}
}

func describeCredential(c store.CredentialRecord) string {
	who := "made by an operator"
	if c.Source == store.CredentialSourceMoov {
		who = "minted by Moov"
	}
	if c.MailcowAppPasswordID == nil {
		return "an app password of unknown id, " + who
	}
	return fmt.Sprintf("Mailcow app password %d, %s", *c.MailcowAppPasswordID, who)
}

func describeAppPassword(ap mailcow.AppPassword) string {
	state := "active"
	if !ap.IsActive() {
		state = "INACTIVE"
	}
	scopes := provision.ScopeNames(ap.Protocols())
	scope := "no mail protocol"
	if len(scopes) > 0 {
		scope = strings.Join(scopes, "+")
	}
	return fmt.Sprintf("%q, %s, %s, created %s", ap.Name, scope, state, ap.Created)
}

func scopeList(scopes []mailcow.Protocol) string {
	return "scoped " + strings.Join(provision.ScopeNames(scopes), "+")
}

// formatAge renders a duration the way an operator thinks about a retirement
// window: in days when it is whole days, otherwise rounded to the minute.
func formatAge(d time.Duration) string {
	if d >= 24*time.Hour && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	}
	return d.Round(time.Minute).String()
}

// parseAge accepts Go durations ("36h") and whole days ("7d"), because the
// window is a number of days in every runbook and time.ParseDuration has no
// day unit.
func parseAge(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%q is not a number of days", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration (use e.g. 7d or 36h)", s)
	}
	return d, nil
}

// --- wiring -------------------------------------------------------------------

// openCredentialOps builds the production dependencies: the store, the Mailcow
// write client (key validated, so a `{}` can be trusted as "not there"), the
// keyring, and - when mint is set - the provisioner with every validator the
// deployment runs.
func openCredentialOps(ctx context.Context, e *env, mint bool) (*credentialOps, func(), error) {
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		return nil, nil, err
	}
	st, err := openStore(ctx)
	if err != nil {
		return nil, nil, err
	}
	client, err := mailcowClient(ctx, e)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	ops := &credentialOps{st: st, mc: client, opener: keyring, now: time.Now, out: e.stdout}
	if mint {
		p, err := newProvisioner(e, client, keyring, st)
		if err != nil {
			st.Close()
			return nil, nil, err
		}
		ops.minter = p
	}
	return ops, st.Close, nil
}

// mailcowClient builds the Mailcow client from the environment and proves the
// key works before anything is read with it.
func mailcowClient(ctx context.Context, e *env) (*mailcow.Client, error) {
	mcCfg, err := mailcow.LoadConfig()
	if err != nil {
		return nil, err
	}
	client, err := mailcow.New(mcCfg)
	if err != nil {
		return nil, err
	}
	e.logger.Debug("mailcow client configured", "config", mcCfg.String())
	if err := client.ValidateKey(ctx); err != nil {
		return nil, err
	}
	return client, nil
}

// newProvisioner builds the provisioner with the Sieve and SMTP validators the
// deployment runs, so every credential it stores is proven on every protocol
// it carries.
func newProvisioner(e *env, api provision.MailcowAPI, sealer provision.Sealer, st provision.AccountStore) (*provision.Provisioner, error) {
	cfg, err := imapConfigFromEnv()
	if err != nil {
		return nil, err
	}
	p, err := provision.New(cfg, provision.NewIMAPValidator(e.logger), api, sealer, st, e.logger)
	if err != nil {
		return nil, err
	}
	sieveEnabled, err := config.ParseBool(envSieveEnabled, true)
	if err != nil {
		return nil, err
	}
	if sieveEnabled {
		p.WithSieveValidator(provision.NewSieveValidator(e.logger))
	}
	p.WithSMTPValidator(provision.NewSMTPValidator())
	return p, nil
}

// --- the commands -------------------------------------------------------------

func accountRotateCredential(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account rotate-credential", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account rotate-credential <email>\n\n"+
			"Mints a new Mailcow app password for the account, proves it on IMAP, ManageSieve\n"+
			"and SMTP, stores it, and deletes the previous one if Moov had minted it. The\n"+
			"protocols are decided by the account's state: a read-only account never gets SMTP.\n")
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return usageErrorf("account rotate-credential needs exactly one email address")
	}
	ops, closeFn, err := openCredentialOps(ctx, e, true)
	if err != nil {
		return err
	}
	defer closeFn()
	return ops.rotate(ctx, fs.Arg(0))
}

func accountMigrateCredentials(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account migrate-credentials", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	apply := fs.Bool("apply", false, "actually migrate (without it: a dry run that writes nothing)")
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account migrate-credentials [-apply]\n\n"+
			"Moves every account that runs on an operator-made app password onto one Moov\n"+
			"mints, and lists the operator-made app passwords left on each mailbox with the\n"+
			"command that retires them. It deletes nothing.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return usageErrorf("account migrate-credentials takes no arguments")
	}
	// The dry run builds no provisioner: it has nothing to mint with, which
	// makes "the dry run cannot write" a property of the wiring as well as of
	// the code path.
	ops, closeFn, err := openCredentialOps(ctx, e, *apply)
	if err != nil {
		return err
	}
	defer closeFn()
	return ops.migrate(ctx, *apply)
}

func accountRetireAppPassword(ctx context.Context, e *env, args []string) error {
	fs := flag.NewFlagSet("account retire-app-password", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	deactivate := fs.Bool("deactivate", false, "switch the app password off in Mailcow (reversible)")
	reactivate := fs.Bool("reactivate", false, "switch a deactivated app password back on")
	del := fs.Bool("delete", false, "delete the app password from Mailcow (after -deactivate and -min-age)")
	minAge := fs.String("min-age", fmt.Sprintf("%dd", int(defaultMinAge/(24*time.Hour))), "how long an app password must have been deactivated before -delete (e.g. 7d, 36h)")
	force := fs.Bool("force", false, "skip the -min-age wait (never the ownership or in-use checks)")
	fs.Usage = func() {
		out(e.stderr, "Usage: moovctl account retire-app-password [flags] <email> <id>\n\n"+
			"Retires one Mailcow app password of a mailbox in two steps: -deactivate, then,\n"+
			"after watching Mailcow's log for \"Login denied\", -delete. Refuses an id that is\n"+
			"not the mailbox's, and the one the account runs on.\n\n")
		fs.PrintDefaults()
	}
	// Flags may come before or after the positional arguments: the spec writes
	// `retire-app-password <email> <id> -deactivate`.
	flags, positional := splitFlags(args)
	if err := fs.Parse(flags); err != nil {
		return errUsage
	}
	if len(positional) != 2 || fs.NArg() != 0 {
		fs.Usage()
		return usageErrorf("account retire-app-password needs an email address and an app password id")
	}
	id, err := strconv.ParseInt(positional[1], 10, 64)
	if err != nil || id <= 0 {
		return usageErrorf("%q is not an app password id", positional[1])
	}
	var action retireAction
	chosen := 0
	for flagSet, a := range map[*bool]retireAction{
		deactivate: retireDeactivate, reactivate: retireReactivate, del: retireDelete,
	} {
		if *flagSet {
			action = a
			chosen++
		}
	}
	if chosen != 1 {
		fs.Usage()
		return usageErrorf("retire-app-password needs exactly one of -deactivate, -reactivate or -delete")
	}
	age, err := parseAge(*minAge)
	if err != nil {
		return usageErrorf("-min-age: %v", err)
	}

	ops, closeFn, err := openCredentialOps(ctx, e, false)
	if err != nil {
		return err
	}
	defer closeFn()
	return ops.retire(ctx, positional[0], id, action, age, *force)
}

// splitFlags separates flag arguments from positional ones, so a command can
// accept them in either order. A flag that takes a value consumes the next
// argument unless it was written -name=value.
func splitFlags(args []string) (flags, positional []string) {
	valued := map[string]bool{"-min-age": true, "--min-age": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		if valued[a] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return flags, positional
}
