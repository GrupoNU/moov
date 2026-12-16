// Package credcheck decides what to do when Mailcow refuses the credential
// Moov stored for an account (docs/specs/L2-credential-lifecycle.md §4.3,
// decision A-3: diagnose, do not self-heal).
//
// # Why a protocol refusal is never enough
//
// Every protocol Moov speaks with the stored app password — IMAP for sync and
// writes, SMTP for the outbox, ManageSieve for filters — can answer "no". The
// answer is weak evidence: Mailcow's Lua passdb
// (data/conf/dovecot/auth/passwd-verify.lua) turns most backend failures (an
// nginx 4xx, a non-JSON body while php-fpm restarts) into "password
// mismatch", so during a Mailcow maintenance every account looks rejected at
// once. A daemon that re-minted credentials on that signal would re-mint all
// of them, would give SMTP back to read-only mailboxes, and would undo an
// administrator who deliberately revoked one.
//
// So the package does two separate things:
//
//   - Classify is the ONE classifier of a protocol failure: a verdict on the
//     credential (ClassRejected), a server that could not decide
//     (ClassUnavailable: Dovecot's tempfail, a 454, a ManageSieve TRYLATER),
//     or anything else (ClassNone: the network, a timeout).
//   - A Diagnoser, given a rejection, asks the Mailcow API why, and records
//     the answer in accounts.credential_state. It NEVER mints:
//     registered app password gone or deactivated → revoked (the sessions
//     end; it was an administrator's revocation); a scope missing →
//     needs-scope (the fix is `moovctl account rotate-credential`); the
//     mailbox disabled → mailbox-inactive; the API unreachable → unknown,
//     and nothing changes. A credential the API says is fine is left alone.
//
// Diagnoses are throttled per account (Config.Interval), so a rejection
// storm costs Mailcow one API round per account per interval, and a Sweep
// re-checks the diagnosed accounts so an administrator's fix upstream
// (re-enabling the mailbox, restoring a scope, reactivating the app
// password) brings the account back without an operator command.
//
// The Gate is the other half: dialers ask it before they log in, so an
// account Moov already knows to be revoked stops logging in — the account
// stops syncing and Mailcow's fail2ban is not fed one refused login per
// reconnect.
package credcheck
