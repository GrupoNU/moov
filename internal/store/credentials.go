package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The credential registry (migration 0015, L2-credential-lifecycle §4.1).
//
// It answers the one question nothing else in Moov could: WHICH Mailcow app
// password does this account run on, who made it, and what is it allowed to
// do. Every decision about deleting a credential in Mailcow is taken from
// these rows and never from a name (decision A-1).

// The sources of a credential.
const (
	// CredentialSourceMoov marks a credential Moov minted through the Mailcow
	// API. It is the only kind Moov retires on its own (A-5).
	CredentialSourceMoov = "moov"
	// CredentialSourceOperator marks a credential a person created in
	// Mailcow and handed to Moov. Moov never deletes it unasked.
	CredentialSourceOperator = "operator"
)

// The registry states. They match the CHECK constraint in migration 0015.
const (
	// CredentialRowActive is the credential the account runs on. At most one
	// per account.
	CredentialRowActive = "active"
	// CredentialRowSuperseded was replaced and is not yet removed from Mailcow.
	CredentialRowSuperseded = "superseded"
	// CredentialRowDeactivated was switched off in Mailcow, reversibly (A-4).
	CredentialRowDeactivated = "deactivated"
	// CredentialRowRetired was deleted from Mailcow.
	CredentialRowRetired = "retired"
)

// The protocol scopes a registry row names. They are Moov's own vocabulary,
// deliberately not Mailcow's ("imap_access"): the registry outlives any one
// upstream's spelling.
const (
	ScopeIMAP  = "imap"
	ScopeSMTP  = "smtp"
	ScopeSieve = "sieve"
)

// ErrCredentialMintBusy is returned by TryLockCredentialMint when another
// session - a second moovctl, or the daemon - is minting for the same account.
var ErrCredentialMintBusy = errors.New("store: a credential is already being minted for this account")

// ErrCredentialRefused is returned by SwapCredential when the account's state
// forbids the credential offered: the account is suspended, disabled or
// deleting, or it is read-only and the credential carries SMTP (A-2).
var ErrCredentialRefused = errors.New("store: the account's state does not permit this credential")

// CredentialRecord is one registry row.
type CredentialRecord struct {
	AccountID            int64
	MailcowAppPasswordID *int64
	Mailbox, Name        string
	Scopes               []string // "imap","smtp","sieve"
	Source, State        string   // source: moov|operator ; state: active|superseded|deactivated|retired
	CreatedAt            time.Time
	VerifiedAt           *time.Time
}

const credentialColumns = `account_id, mailcow_app_password_id, mailbox, name, scopes,
	source, state, created_at, verified_at`

func scanCredential(row scanner) (CredentialRecord, error) {
	var r CredentialRecord
	err := row.Scan(&r.AccountID, &r.MailcowAppPasswordID, &r.Mailbox, &r.Name, &r.Scopes,
		&r.Source, &r.State, &r.CreatedAt, &r.VerifiedAt)
	return r, err
}

// ActiveCredential returns the registry row of the credential an account runs
// on, or ErrNotFound when it has none (an account that was never provisioned,
// or one whose only credential was retired).
func (s *Store) ActiveCredential(ctx context.Context, accountID int64) (CredentialRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+credentialColumns+` FROM account_credentials
		 WHERE account_id = $1 AND state = 'active'`, accountID)
	r, err := scanCredential(row)
	if err != nil {
		return CredentialRecord{}, notFound(err, fmt.Sprintf("active credential of account %d", accountID))
	}
	return r, nil
}

// ActiveCredentials returns every active registry row keyed by account id, in
// one query. It is what `moovctl account list` joins against.
func (s *Store) ActiveCredentials(ctx context.Context) (map[int64]CredentialRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+credentialColumns+` FROM account_credentials WHERE state = 'active'`)
	if err != nil {
		return nil, fmt.Errorf("listing active credentials: %w", err)
	}
	defer rows.Close()
	out := map[int64]CredentialRecord{}
	for rows.Next() {
		r, err := scanCredential(rows)
		if err != nil {
			return nil, fmt.Errorf("listing active credentials: %w", err)
		}
		out[r.AccountID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing active credentials: %w", err)
	}
	return out, nil
}

// ListCredentials returns every registry row of one account, newest first:
// its history as well as its present.
func (s *Store) ListCredentials(ctx context.Context, accountID int64) ([]CredentialRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+credentialColumns+` FROM account_credentials
		 WHERE account_id = $1 ORDER BY id DESC`, accountID)
	if err != nil {
		return nil, fmt.Errorf("listing credentials of account %d: %w", accountID, err)
	}
	defer rows.Close()
	var out []CredentialRecord
	for rows.Next() {
		r, err := scanCredential(rows)
		if err != nil {
			return nil, fmt.Errorf("listing credentials of account %d: %w", accountID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing credentials of account %d: %w", accountID, err)
	}
	return out, nil
}

// SwapCredentialParams is the input of SwapCredential.
type SwapCredentialParams struct {
	AccountID int64
	// Username is the IMAP login the secret authenticates as.
	Username string
	// Sealed is the AES-256-GCM envelope of the new secret, bound to the
	// account by its AAD. This package never sees the plaintext.
	Sealed []byte
	// Record describes the new credential. AccountID and State are set by
	// SwapCredential; Mailbox, Scopes and Source are required.
	Record CredentialRecord
}

// SwapCredential replaces an account's stored secret and records the new
// credential, in ONE transaction (§4.2 step 6).
//
// Inside it: the account row is locked and its state checked against the
// scopes offered; the current active registry row, if any, becomes
// `superseded`; the new row is inserted `active`; the sealed secret and
// `accounts.mailcow_app_password_id` are written. Either all of it is visible
// or none of it is, so the registry can never point at a credential the
// account does not run on, nor the account run on a credential the registry
// does not know - which is the window the previous two-statement sequence
// (SetAccountCredentials, then SetAccountAppPasswordID) left open.
//
// The state check is the LAST line of decision A-2, not the first: the caller
// derives the scopes from the state before it mints anything. It is repeated
// here, under the row lock, because the account can change between that read
// and this write (a read-only transition racing a rotation), and a credential
// with SMTP landing on a read-only account is the exact regression the rule
// exists to prevent.
//
// It returns the superseded row, or nil when the account had no active
// credential. The caller retires it in Mailcow AFTER this returns (step 7).
func (s *Store) SwapCredential(ctx context.Context, p SwapCredentialParams) (*CredentialRecord, error) {
	rec := p.Record
	rec.Mailbox = strings.ToLower(rec.Mailbox)
	switch {
	case len(p.Sealed) == 0:
		return nil, errors.New("swapping credential: the sealed secret is empty")
	case rec.Mailbox == "":
		return nil, errors.New("swapping credential: the mailbox is required")
	case rec.Source != CredentialSourceMoov && rec.Source != CredentialSourceOperator:
		return nil, fmt.Errorf("swapping credential: unknown source %q", rec.Source)
	case rec.Source == CredentialSourceMoov && rec.MailcowAppPasswordID == nil:
		return nil, errors.New("swapping credential: a credential Moov minted must carry its Mailcow id")
	}
	if rec.Scopes == nil {
		rec.Scopes = []string{}
	}

	var previous *CredentialRecord
	err := s.InTx(ctx, func(tx pgx.Tx) error {
		var (
			state     AccountState
			suspended bool
			deleting  *time.Time
			readOnly  bool
		)
		err := tx.QueryRow(ctx, `
			SELECT state, suspended, deleting_since, read_only
			  FROM accounts WHERE id = $1 FOR UPDATE`, p.AccountID).
			Scan(&state, &suspended, &deleting, &readOnly)
		if err != nil {
			return notFound(err, fmt.Sprintf("account %d", p.AccountID))
		}
		switch {
		case deleting != nil:
			return fmt.Errorf("%w: account %d is being deleted", ErrCredentialRefused, p.AccountID)
		case suspended:
			return fmt.Errorf("%w: account %d is suspended", ErrCredentialRefused, p.AccountID)
		case state == AccountDisabled:
			return fmt.Errorf("%w: account %d is disabled", ErrCredentialRefused, p.AccountID)
		case readOnly && slices.Contains(rec.Scopes, ScopeSMTP):
			return fmt.Errorf("%w: account %d is read-only and the credential carries SMTP",
				ErrCredentialRefused, p.AccountID)
		}

		row := tx.QueryRow(ctx, `
			UPDATE account_credentials
			   SET state = 'superseded', state_changed_at = now()
			 WHERE account_id = $1 AND state = 'active'
			RETURNING `+credentialColumns, p.AccountID)
		prev, err := scanCredential(row)
		switch {
		case err == nil:
			previous = &prev
		case !isNoRows(err):
			return fmt.Errorf("superseding the active credential: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO account_credentials
			    (account_id, mailcow_app_password_id, mailbox, name, scopes, source, state, verified_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'active', $7)`,
			p.AccountID, rec.MailcowAppPasswordID, rec.Mailbox, rec.Name, rec.Scopes,
			rec.Source, rec.VerifiedAt); err != nil {
			return fmt.Errorf("recording the new credential: %w", err)
		}

		// accounts.mailcow_app_password_id keeps its 0012 meaning - "the id of
		// the app password MOOV minted" - so it is NULL for an operator's.
		var minted *int64
		if rec.Source == CredentialSourceMoov {
			minted = rec.MailcowAppPasswordID
		}
		if _, err := tx.Exec(ctx, `
			UPDATE accounts
			   SET imap_username = $2, imap_app_password = $3, credential_state = 'active',
			       mailcow_app_password_id = $4, updated_at = now()
			 WHERE id = $1`, p.AccountID, p.Username, p.Sealed, minted); err != nil {
			return fmt.Errorf("storing the sealed secret: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("swapping the credential of account %d: %w", p.AccountID, err)
	}
	return previous, nil
}

// SetCredentialState moves the live registry row of one Mailcow id to a new
// state. It is how a superseded credential becomes `retired` once Mailcow
// confirmed the delete, and how the two-step retirement records each step.
//
// The active row is never touched here: the only way an active credential
// stops being active is to be replaced (SwapCredential). ErrNotFound means the
// registry holds no live, non-active row for that id.
func (s *Store) SetCredentialState(ctx context.Context, accountID, appPasswordID int64, state string) error {
	switch state {
	case CredentialRowSuperseded, CredentialRowDeactivated, CredentialRowRetired:
	default:
		return fmt.Errorf("setting credential state: %q is not a state a credential can be moved to", state)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE account_credentials
		   SET state = $3, state_changed_at = now()
		 WHERE account_id = $1 AND mailcow_app_password_id = $2
		   AND state NOT IN ('active', 'retired')`, accountID, appPasswordID, state)
	if err != nil {
		return fmt.Errorf("setting state of credential %d of account %d: %w", appPasswordID, accountID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("credential %d of account %d: %w", appPasswordID, accountID, ErrNotFound)
	}
	return nil
}

// RecordRetirementStep records a step of the two-step retirement (A-4) for an
// app password that may not be in the registry yet - the operator-made
// leftovers on a mailbox, which Moov never held and so never recorded.
//
// An existing live row for the id is moved to the state; otherwise a row is
// inserted with the facts given. The active row is refused with
// ErrCredentialRefused: a retirement must never be able to describe the
// credential the account runs on.
func (s *Store) RecordRetirementStep(ctx context.Context, rec CredentialRecord) error {
	if rec.MailcowAppPasswordID == nil {
		return errors.New("recording a retirement step: the Mailcow id is required")
	}
	if rec.State != CredentialRowDeactivated && rec.State != CredentialRowRetired &&
		rec.State != CredentialRowSuperseded {
		return fmt.Errorf("recording a retirement step: %q is not a retirement state", rec.State)
	}
	rec.Mailbox = strings.ToLower(rec.Mailbox)
	if rec.Scopes == nil {
		rec.Scopes = []string{}
	}
	return s.InTx(ctx, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx, `
			SELECT state FROM account_credentials
			 WHERE account_id = $1 AND mailcow_app_password_id = $2 AND state <> 'retired'
			 FOR UPDATE`, rec.AccountID, *rec.MailcowAppPasswordID).Scan(&current)
		switch {
		case isNoRows(err):
			_, err := tx.Exec(ctx, `
				INSERT INTO account_credentials
				    (account_id, mailcow_app_password_id, mailbox, name, scopes, source, state)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				rec.AccountID, *rec.MailcowAppPasswordID, rec.Mailbox, rec.Name, rec.Scopes,
				rec.Source, rec.State)
			if err != nil {
				return fmt.Errorf("recording credential %d: %w", *rec.MailcowAppPasswordID, err)
			}
			return nil
		case err != nil:
			return fmt.Errorf("reading credential %d: %w", *rec.MailcowAppPasswordID, err)
		case current == CredentialRowActive:
			return fmt.Errorf("%w: app password %d is the account's active credential",
				ErrCredentialRefused, *rec.MailcowAppPasswordID)
		}
		if current == rec.State {
			// Idempotent, and the clock is NOT restarted: deactivating twice
			// must not push the earliest safe delete further away.
			return nil
		}
		_, err = tx.Exec(ctx, `
			UPDATE account_credentials SET state = $3, state_changed_at = now()
			 WHERE account_id = $1 AND mailcow_app_password_id = $2 AND state <> 'retired'`,
			rec.AccountID, *rec.MailcowAppPasswordID, rec.State)
		if err != nil {
			return fmt.Errorf("moving credential %d to %s: %w", *rec.MailcowAppPasswordID, rec.State, err)
		}
		return nil
	})
}

// CredentialStateSince reports the state of the live registry row of one
// Mailcow id and since when it has been in it. `-delete` reads it to enforce
// the observation window. ErrNotFound when the registry has no live row.
func (s *Store) CredentialStateSince(ctx context.Context, accountID, appPasswordID int64) (string, time.Time, error) {
	var (
		state string
		since time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT state, state_changed_at FROM account_credentials
		 WHERE account_id = $1 AND mailcow_app_password_id = $2 AND state <> 'retired'`,
		accountID, appPasswordID).Scan(&state, &since)
	if err != nil {
		return "", time.Time{}, notFound(err, fmt.Sprintf("credential %d of account %d", appPasswordID, accountID))
	}
	return state, since, nil
}

// ResolveActiveCredential fills in what the backfill could not know about an
// operator credential: its Mailcow id, name and scopes, once
// `migrate-credentials` matched the stored secret against Mailcow's list.
//
// It only ever COMPLETES an active row whose id is still unknown. It cannot
// change the id of a row that has one, and it cannot change the source: a
// resolved operator credential is still an operator's.
func (s *Store) ResolveActiveCredential(ctx context.Context, accountID, appPasswordID int64, name string, scopes []string) error {
	if scopes == nil {
		scopes = []string{}
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE account_credentials
		   SET mailcow_app_password_id = $2, name = $3, scopes = $4
		 WHERE account_id = $1 AND state = 'active' AND mailcow_app_password_id IS NULL`,
		accountID, appPasswordID, name, scopes)
	if err != nil {
		return fmt.Errorf("resolving the active credential of account %d: %w", accountID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("unresolved active credential of account %d: %w", accountID, ErrNotFound)
	}
	return nil
}

// GetAccountByEmailFold looks an account up by address, ignoring case.
//
// Every write path lower-cases addresses now, but a row created before that
// rule may hold the case an operator typed. The paths that DECIDE whether an
// account already exists (provisioning, the CLI) read through this, so
// `User@x` is found when `user@x` is asked for and cannot become a second
// account. Two rows differing only in case is reported as an error rather
// than resolved by picking one.
func (s *Store) GetAccountByEmailFold(ctx context.Context, email string) (Account, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+accountColumns+` FROM accounts WHERE lower(email) = lower($1) ORDER BY id LIMIT 2`, email)
	if err != nil {
		return Account{}, fmt.Errorf("account %q: %w", email, err)
	}
	defer rows.Close()
	var found []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return Account{}, fmt.Errorf("account %q: %w", email, err)
		}
		found = append(found, a)
	}
	if err := rows.Err(); err != nil {
		return Account{}, fmt.Errorf("account %q: %w", email, err)
	}
	switch len(found) {
	case 0:
		return Account{}, fmt.Errorf("account %q: %w", email, ErrNotFound)
	case 1:
		return found[0], nil
	default:
		return Account{}, fmt.Errorf("account %q: two accounts differ only in the case of their address (%q and %q); "+
			"resolve them before changing either", email, found[0].Email, found[1].Email)
	}
}

// TryLockCredentialMint takes the per-account minting lock (§4.2 step 3) and
// returns the function that releases it.
//
// It is a PostgreSQL SESSION advisory lock, which is what makes it hold across
// processes: two `moovctl` runs, or `moovctl` racing the daemon, contend on the
// same key in the same database, where an in-process mutex would see nothing.
// It is taken with pg_try_advisory_lock, so the loser gets ErrCredentialMintBusy
// at once instead of queueing behind a mint and then minting a second
// credential the moment the first one finished.
//
// The lock lives on one pooled connection, held until release. Being a session
// lock, it dies with that connection: a process killed mid-mint cannot leave
// the account locked. release is idempotent and must be called.
func (s *Store) TryLockCredentialMint(ctx context.Context, accountID int64) (release func(), err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("locking the credential of account %d: %w", accountID, err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(`+credentialLockKey+`)`, accountID).Scan(&got); err != nil {
		conn.Release()
		return nil, fmt.Errorf("locking the credential of account %d: %w", accountID, err)
	}
	if !got {
		conn.Release()
		return nil, fmt.Errorf("account %d: %w", accountID, ErrCredentialMintBusy)
	}

	released := false
	return func() {
		if released {
			return
		}
		released = true
		// Not the caller's context: the lock must be released even when the
		// mint ended because that context was canceled.
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var ok bool
		err := conn.QueryRow(unlockCtx, `SELECT pg_advisory_unlock(`+credentialLockKey+`)`, accountID).Scan(&ok)
		if err != nil || !ok {
			// The unlock did not happen. Closing the session is the one thing
			// guaranteed to drop a session lock, so the connection is destroyed
			// rather than returned to the pool still holding it.
			_ = conn.Conn().Close(unlockCtx)
		}
		conn.Release()
	}, nil
}

// credentialLockKey derives the advisory-lock key from the account id ($1).
// The text prefix namespaces it away from any other advisory lock this
// database may ever hold; hashtextextended gives the full 64-bit key space,
// so account ids are not truncated to 32 bits.
const credentialLockKey = `hashtextextended('moov.credential_mint.' || $1::bigint::text, 0)`
