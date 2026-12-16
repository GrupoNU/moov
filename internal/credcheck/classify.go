package credcheck

import (
	"errors"

	"github.com/GrupoNU/moov/internal/imap"
	"github.com/GrupoNU/moov/internal/sieve"
	"github.com/GrupoNU/moov/internal/submit"
)

// Protocol is the protocol on which a refusal was observed. The values are
// also the registry's scope names.
type Protocol string

// The protocols Moov speaks with an account's stored credential.
const (
	ProtocolIMAP  Protocol = "imap"
	ProtocolSMTP  Protocol = "smtp"
	ProtocolSieve Protocol = "sieve"
)

// Class is what a protocol failure says about the stored credential.
type Class string

// The classes.
const (
	// ClassNone: the failure says nothing about the credential (a network
	// error, a timeout, a refusal outside authentication) — or there was no
	// failure.
	ClassNone Class = "none"

	// ClassRejected: the server's verdict on the credential — IMAP
	// AUTHENTICATIONFAILED, SMTP 535, a plain ManageSieve NO. It is the only
	// class that triggers a diagnosis, and a diagnosis is still required:
	// Mailcow's passdb answers some backend failures this way too.
	ClassRejected Class = "rejected"

	// ClassUnavailable: the server answered but could not decide — IMAP
	// [UNAVAILABLE], SMTP 454, ManageSieve TRYLATER or BYE. Never a
	// rejection; retried by whoever owns the retry.
	ClassUnavailable Class = "unavailable"
)

// Classify is the single classifier of "Mailcow refused the stored
// credential", over the three protocols. Each protocol package names its own
// verdict (imap.ErrAuthRejected, sieve.ErrAuthFailed, submit.IsAuthRejected);
// this is the one place that maps them onto one vocabulary, so the sync
// engine, the write executor, the outbox and the Sieve surfaces cannot drift
// apart on what a rejection is.
func Classify(err error) Class {
	switch {
	case err == nil:
		return ClassNone
	case errors.Is(err, imap.ErrAuthRejected),
		errors.Is(err, sieve.ErrAuthFailed),
		submit.IsAuthRejected(err):
		return ClassRejected
	case errors.Is(err, imap.ErrAuthUnavailable),
		errors.Is(err, sieve.ErrAuthUnavailable),
		submit.IsAuthUnavailable(err):
		return ClassUnavailable
	default:
		return ClassNone
	}
}
