package provision

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/GrupoNU/moov/internal/crypto"
	"github.com/GrupoNU/moov/internal/mailcow"
	"github.com/GrupoNU/moov/internal/store"
)

// The one minting path (docs/specs/L2-credential-lifecycle.md §4.2).
//
// Every credential Moov creates in Mailcow is created here: first
// provisioning (Provision), a rotation (Reissue, `moovctl account
// rotate-credential`, `migrate-credentials`), and the accounts API's read-only
// transition. There used to be two copies of this sequence with different
// guarantees - Provision checked the mailbox, Reissue did not; neither proved
// Sieve or SMTP; the id was recorded by a third party after the fact - and the
// differences were the defects. One path means one set of guarantees:
//
//	1. scopes derived from the account's state            (DeriveScopes, A-2)
//	2. the mailbox checked through the API                (checkMailbox)
//	3. single flight per account                          (the advisory lock)
//	4. a policy-proof password, then the app password
//	5. proven on every protocol it carries
//	6. ONE transaction: secret + registry row             (SwapCredential)
//	7. only then, the superseded one retired - if Moov minted it (A-5)
//	8. the daemon nudged
//
// A failure before step 6 deletes the app password just minted and leaves the
// account exactly as it was, on its old credential.

// supportedMailcow names the Mailcow release this path was verified against,
// for the error that explains a failed proof.
const supportedMailcow = "2026-11a or newer (tested: 2026-11b)"

// DeriveScopes is decision A-2: the protocols an account's credential carries
// are a function of the account's state, never a constant.
//
//	normal                           IMAP + SMTP + Sieve
//	read-only                        IMAP + Sieve
//	suspended, disabled or deleting  none - ErrAccountNotMintable
//
// withoutSMTP narrows a normal account to the read-only set. It exists for
// the transition INTO read-only, which mints the locked credential before it
// records the lock (so the flag never claims a lock the credential does not
// enforce). It can only ever remove SMTP: there is no argument that adds a
// protocol the state does not grant, which is what makes it impossible for a
// rotation, a migration or a repair to hand SMTP back to a read-only mailbox.
func DeriveScopes(a store.Account, withoutSMTP bool) ([]mailcow.Protocol, error) {
	switch {
	case a.DeletingSince != nil:
		return nil, fmt.Errorf("%w: %s is being deleted", ErrAccountNotMintable, a.Email)
	case a.Suspended:
		return nil, fmt.Errorf("%w: %s is suspended", ErrAccountNotMintable, a.Email)
	case a.State == store.AccountDisabled:
		return nil, fmt.Errorf("%w: %s is disabled", ErrAccountNotMintable, a.Email)
	}
	if a.ReadOnly || withoutSMTP {
		return []mailcow.Protocol{mailcow.ProtocolIMAP, mailcow.ProtocolSieve}, nil
	}
	return mailcow.MoovScopes(), nil
}

// ScopeNames renders Mailcow protocols in the registry's vocabulary
// ("imap", "smtp", "sieve"), in a stable order.
func ScopeNames(scopes []mailcow.Protocol) []string {
	out := make([]string, 0, len(scopes))
	for _, known := range []struct {
		p    mailcow.Protocol
		name string
	}{
		{mailcow.ProtocolIMAP, store.ScopeIMAP},
		{mailcow.ProtocolSMTP, store.ScopeSMTP},
		{mailcow.ProtocolSieve, store.ScopeSieve},
	} {
		if slices.Contains(scopes, known.p) {
			out = append(out, known.name)
		}
	}
	return out
}

// mint runs §4.2 for an account row that already exists.
func (p *Provisioner) mint(ctx context.Context, log *slog.Logger, account store.Account, withoutSMTP bool) (Result, error) {
	mailbox := NormalizeAddress(account.Email)

	// --- 1. the scopes, from the state --------------------------------------
	scopes, err := DeriveScopes(account, withoutSMTP)
	if err != nil {
		return Result{}, err
	}

	// --- 2. the mailbox, through the API ------------------------------------
	//
	// Exists, active, in an active domain. A credential minted for anything
	// else authenticates against nothing, and the failure would only surface
	// at the next sync.
	mb, err := p.checkMailbox(ctx, mailbox)
	if err != nil {
		return Result{}, err
	}

	// --- 3. single flight ----------------------------------------------------
	release, err := p.accounts.TryLockCredentialMint(ctx, account.ID)
	if err != nil {
		if errors.Is(err, store.ErrCredentialMintBusy) {
			return Result{}, fmt.Errorf("%w: %s", ErrMintInProgress, mailbox)
		}
		return Result{}, fmt.Errorf("taking the minting lock: %w", err)
	}
	defer release()

	// --- 4. the app password -------------------------------------------------
	//
	// The policy is read when Mailcow exposes it and only its length is used:
	// the generator satisfies every other rule by construction. An API that
	// cannot answer is not fatal for the same reason.
	policy, err := p.api.GetPasswordPolicy(ctx)
	if err != nil {
		log.Debug("could not read Mailcow's password policy; using the policy-proof default", "error", err)
		policy = mailcow.PasswordPolicy{}
	}
	generated, err := mailcow.GeneratePasswordFor(policy)
	if err != nil {
		return Result{}, fmt.Errorf("generating the app password: %w", err)
	}

	created, err := p.api.CreateAppPassword(ctx, mailcow.CreateAppPasswordRequest{
		Mailbox:  mailbox,
		Password: generated,
		Scopes:   scopes,
	})
	if err != nil {
		return Result{}, fmt.Errorf("creating the app password: %w", err)
	}
	log.Info("app password created", "app_password_id", created.ID,
		"app_password_name", created.Name, "scopes", ScopeNames(scopes))

	// From here until the swap commits, a failure must not leave the
	// Mailcow-side credential behind.
	cleanup := func(cause error) error {
		if delErr := p.api.DeleteAppPassword(context.WithoutCancel(ctx), mailbox, created.ID); delErr != nil {
			log.Error("could not remove the app password after a failed mint; "+
				"it must be deleted by hand in the Mailcow UI",
				"app_password_id", created.ID, "app_password_name", created.Name,
				"delete_error", delErr)
			return fmt.Errorf("%w: id %d, name %q, on mailbox %s (delete it in the Mailcow UI): "+
				"minting failed with: %w",
				ErrOrphanedAppPassword, created.ID, created.Name, mailbox, cause)
		}
		log.Info("rolled back the app password after a failed mint", "app_password_id", created.ID)
		return cause
	}

	// --- 5. proven on every protocol it carries ------------------------------
	if err := p.prove(ctx, log, mailbox, generated, scopes); err != nil {
		if denied := mb.DeniedProtocols(scopes); len(denied) > 0 && isRefusal(err) {
			// Mailcow accepted the app password and the server refused it on a
			// protocol the MAILBOX switches off: the pre-2026-11a rule.
			err = fmt.Errorf("%w: mailbox %s switches off %v and this Mailcow lets that limit app passwords "+
				"(Moov supports Mailcow %s): %w", ErrMailboxUnusable, mailbox, ScopeNames(denied),
				supportedMailcow, err)
		}
		return Result{}, cleanup(fmt.Errorf("proving the new credential: %w", err))
	}
	verified := time.Now().UTC()

	// --- 6. one transaction: the secret and its registry row -----------------
	sealed, err := p.sealer.Seal([]byte(generated), crypto.AccountAAD(account.ID))
	if err != nil {
		return Result{}, cleanup(fmt.Errorf("sealing the app password: %w", err))
	}
	id := created.ID
	previous, err := p.accounts.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: account.ID,
		Username:  mailbox,
		Sealed:    sealed,
		Record: store.CredentialRecord{
			MailcowAppPasswordID: &id,
			Mailbox:              mailbox,
			Name:                 created.Name,
			Scopes:               ScopeNames(scopes),
			Source:               store.CredentialSourceMoov,
			VerifiedAt:           &verified,
		},
	})
	if err != nil {
		if errors.Is(err, store.ErrCredentialRefused) {
			// The account's state changed between step 1 and here (a read-only
			// or suspend transition raced this mint). The store refused; the
			// account keeps what it had.
			err = fmt.Errorf("%w: %w", ErrAccountNotMintable, err)
		}
		return Result{}, cleanup(fmt.Errorf("storing the sealed app password: %w", err))
	}

	account.IMAPUsername = mailbox
	account.IMAPAppPassword = sealed
	account.CredentialState = store.CredentialActive
	account.MailcowAppPasswordID = &id

	res := Result{
		Account:         account,
		AppPasswordID:   created.ID,
		AppPasswordName: created.Name,
		Scopes:          scopes,
		Source:          store.CredentialSourceMoov,
		Superseded:      previous,
	}

	// --- 7. only now, the superseded credential ------------------------------
	//
	// After the commit, never before: deleting first is how a failure to
	// record the new id used to leave the registry pointing at a credential
	// that no longer existed, and the live one with no recorded owner. And
	// only what Moov minted (A-5): an operator's app password may be the one
	// a person types to sign in, or the one their phone uses.
	p.retireSuperseded(ctx, log, account.ID, mailbox, &res)

	// --- 8. the daemon -------------------------------------------------------
	if p.nudger != nil {
		p.nudger.Nudge()
	}
	return res, nil
}

// retireSuperseded is step 7. Its failure does NOT fail the mint: the account
// is already on the new, proven credential, and undoing that because a
// clean-up failed would be the worse outcome. It is reported on the Result and
// logged at error level, because a superseded credential that still exists may
// carry a protocol the new one was minted to withhold.
func (p *Provisioner) retireSuperseded(ctx context.Context, log *slog.Logger, accountID int64, mailbox string, res *Result) {
	prev := res.Superseded
	if prev == nil {
		return
	}
	if prev.Source != store.CredentialSourceMoov || prev.MailcowAppPasswordID == nil {
		log.Warn("the previous credential was not minted by Moov and was left in Mailcow; "+
			"retire it with `moovctl account retire-app-password` once nothing else uses it",
			"previous_source", prev.Source, "previous_app_password_id", prev.MailcowAppPasswordID)
		return
	}
	oldID := *prev.MailcowAppPasswordID
	if oldID == res.AppPasswordID {
		return
	}

	ctx = context.WithoutCancel(ctx)
	err := p.api.DeleteAppPassword(ctx, mailbox, oldID)
	switch {
	case err == nil:
	case errors.Is(err, mailcow.ErrAppPasswordNotOfMailbox):
		// Already gone from this mailbox (deleted by hand, or with the
		// mailbox). There is nothing left to retire, which is the goal.
		log.Info("the superseded app password is no longer on the mailbox", "app_password_id", oldID)
	default:
		res.RetireErr = err
		log.Error("the superseded app password could not be deleted; it is still live in Mailcow "+
			"and recorded as superseded. Retire it with `moovctl account retire-app-password`",
			"app_password_id", oldID, "scopes", prev.Scopes, "error", err)
		return
	}
	res.SupersededRetired = true
	if err := p.accounts.SetCredentialState(ctx, accountID, oldID, store.CredentialRowRetired); err != nil {
		// The credential IS gone; only the bookkeeping lags. The row stays
		// `superseded`, which is the conservative reading.
		log.Warn("the superseded app password was deleted but the registry could not record it",
			"app_password_id", oldID, "error", err)
	}
}

// checkMailbox is step 2: the mailbox exists, is active, and so is its domain.
func (p *Provisioner) checkMailbox(ctx context.Context, mailbox string) (mailcow.Mailbox, error) {
	mb, err := p.api.GetMailbox(ctx, mailbox)
	if err != nil {
		if errors.Is(err, mailcow.ErrNotFound) {
			return mailcow.Mailbox{}, fmt.Errorf("%w: mailbox %s does not exist in Mailcow: %w",
				ErrMailboxUnusable, mailbox, err)
		}
		return mailcow.Mailbox{}, fmt.Errorf("reading the mailbox from Mailcow: %w", err)
	}
	if !mb.IsActive() {
		return mailcow.Mailbox{}, fmt.Errorf("%w: mailbox %s is disabled", ErrMailboxUnusable, mailbox)
	}
	domain := mb.Domain
	if domain == "" {
		domain = mailbox[strings.LastIndexByte(mailbox, '@')+1:]
	}
	d, err := p.api.GetDomain(ctx, domain)
	if err != nil {
		return mailcow.Mailbox{}, fmt.Errorf("reading domain %s from Mailcow: %w", domain, err)
	}
	if !d.IsActive() {
		return mailcow.Mailbox{}, fmt.Errorf("%w: domain %s of mailbox %s is disabled",
			ErrMailboxUnusable, domain, mailbox)
	}
	return mb, nil
}

// prove is step 5: a real login on every protocol the credential carries.
//
// IMAP is always proven. Sieve and SMTP are proven when the credential carries
// them AND the deployment installed a validator; a missing validator is logged
// rather than fatal, because a deployment may legitimately not run that
// protocol through Moov (MOOV_SIEVE_ENABLED=0).
func (p *Provisioner) prove(ctx context.Context, log *slog.Logger, mailbox, secret string, scopes []mailcow.Protocol) error {
	if err := p.validate.Validate(ctx, p.imapConfig(mailbox, secret)); err != nil {
		return fmt.Errorf("IMAP: %w", err)
	}
	if slices.Contains(scopes, mailcow.ProtocolSieve) {
		if p.sieve == nil {
			log.Warn("the credential carries Sieve but no ManageSieve validator is installed; not proven")
		} else if err := p.sieve.ValidateSieve(ctx, p.sieveConfig(mailbox, secret)); err != nil {
			return fmt.Errorf("ManageSieve: %w", err)
		}
	}
	if slices.Contains(scopes, mailcow.ProtocolSMTP) {
		if p.smtp == nil {
			log.Warn("the credential carries SMTP but no submission validator is installed; not proven")
		} else {
			if p.cfg.SMTPHost == "" {
				return fmt.Errorf("%w: SMTPHost is required to prove SMTP", ErrInvalidRequest)
			}
			if err := p.smtp.ValidateSMTP(ctx, p.smtpConfig(mailbox, secret)); err != nil {
				return fmt.Errorf("SMTP: %w", err)
			}
		}
	}
	return nil
}

// isRefusal reports whether a proof failed because the server REFUSED the
// credential, as opposed to being unreachable.
func isRefusal(err error) bool {
	return errors.Is(err, ErrInvalidCredentials) ||
		errors.Is(err, ErrSieveAccessMissing) ||
		errors.Is(err, ErrSMTPAccessMissing)
}

// registerOperatorCredential is manual mode (decision A-7): the operator
// typed an app password they created in Mailcow, and Moov proves and stores
// it without ever calling the Mailcow API.
//
// It shares everything with mint that does not need the API: the scopes the
// account's state allows, the single-flight lock, the proof on every
// protocol, and the one transaction that stores the secret with its registry
// row. The row is labeled source = operator, with no Mailcow id - Moov did
// not mint it, cannot name it, and will never delete it on its own.
//
// What the credential may carry is checked BOTH ways. A normal account's must
// open SMTP (or the user cannot send); a read-only account's must NOT, because
// that account's lock is the absence of SMTP, and an operator registering a
// full-scope app password on it would undo the lock as surely as a bad
// re-issue would.
func (p *Provisioner) registerOperatorCredential(ctx context.Context, log *slog.Logger, account store.Account, secret string) (Result, error) {
	mailbox := NormalizeAddress(account.Email)

	want, err := DeriveScopes(account, false)
	if err != nil {
		return Result{}, err
	}

	release, err := p.accounts.TryLockCredentialMint(ctx, account.ID)
	if err != nil {
		if errors.Is(err, store.ErrCredentialMintBusy) {
			return Result{}, fmt.Errorf("%w: %s", ErrMintInProgress, mailbox)
		}
		return Result{}, fmt.Errorf("taking the minting lock: %w", err)
	}
	defer release()

	// IMAP was proven by the caller, with this same secret.
	proven := []mailcow.Protocol{mailcow.ProtocolIMAP}

	if p.sieve != nil {
		if err := p.sieve.ValidateSieve(ctx, p.sieveConfig(mailbox, secret)); err != nil {
			return Result{}, fmt.Errorf("validating the app password against ManageSieve: %w", err)
		}
		proven = append(proven, mailcow.ProtocolSieve)
		log.Info("credential validated against managesieve")
	}

	wantSMTP := slices.Contains(want, mailcow.ProtocolSMTP)
	switch {
	case p.smtp != nil:
		if p.cfg.SMTPHost == "" {
			return Result{}, fmt.Errorf("%w: SMTPHost is required to prove SMTP", ErrInvalidRequest)
		}
		err := p.smtp.ValidateSMTP(ctx, p.smtpConfig(mailbox, secret))
		switch {
		case err == nil && !wantSMTP:
			return Result{}, ErrCredentialTooBroad
		case err == nil:
			proven = append(proven, mailcow.ProtocolSMTP)
			log.Info("credential validated against submission")
		case errors.Is(err, ErrSMTPAccessMissing) && !wantSMTP:
			// Refused, as a read-only account's credential must be.
		default:
			return Result{}, fmt.Errorf("validating the app password against submission: %w", err)
		}
	case !wantSMTP:
		// Nothing can prove the credential does NOT send, and on a read-only
		// account that absence is the whole lock.
		return Result{}, fmt.Errorf("%w: the account is read-only and no submission validator is installed "+
			"to prove the app password cannot send", ErrInvalidRequest)
	default:
		log.Warn("no submission validator is installed; SMTP was not proven for this app password")
	}

	sealed, err := p.sealer.Seal([]byte(secret), crypto.AccountAAD(account.ID))
	if err != nil {
		return Result{}, fmt.Errorf("sealing the app password: %w", err)
	}
	verified := time.Now().UTC()
	previous, err := p.accounts.SwapCredential(ctx, store.SwapCredentialParams{
		AccountID: account.ID,
		Username:  mailbox,
		Sealed:    sealed,
		Record: store.CredentialRecord{
			Mailbox:    mailbox,
			Scopes:     ScopeNames(proven),
			Source:     store.CredentialSourceOperator,
			VerifiedAt: &verified,
		},
	})
	if err != nil {
		if errors.Is(err, store.ErrCredentialRefused) {
			err = fmt.Errorf("%w: %w", ErrAccountNotMintable, err)
		}
		return Result{}, fmt.Errorf("storing the sealed app password: %w", err)
	}

	account.IMAPUsername = mailbox
	account.IMAPAppPassword = sealed
	account.CredentialState = store.CredentialActive
	account.MailcowAppPasswordID = nil

	if previous != nil {
		// Manual mode has no API to retire anything with; say what was left.
		log.Warn("the previous credential was left in Mailcow; remove it there once nothing else uses it",
			"previous_source", previous.Source, "previous_app_password_id", previous.MailcowAppPasswordID)
	}
	if p.nudger != nil {
		p.nudger.Nudge()
	}
	return Result{
		Account:    account,
		Scopes:     proven,
		Source:     store.CredentialSourceOperator,
		Superseded: previous,
	}, nil
}
