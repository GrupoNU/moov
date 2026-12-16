#!/bin/sh
# Entrypoint of the moov-web image: refuse to start a half-configured edge.
#
# The generic Caddyfile (deploy/Caddyfile) takes its site addresses, ACME
# contact and upstream from the environment. Caddy substitutes {$VAR} textually
# BEFORE parsing, so an unset MOOV_DOMAINS does not produce an error that names
# it: the site block silently loses its address and Caddy fails on something
# else entirely, or — worse — a stray character in a value rewrites the
# configuration. This script names the problem instead, and restricts each
# value to the characters it can legitimately contain.
#
# Checks run only for `caddy run` (the default command), so `docker run IMAGE
# caddy version` and friends keep working without any variable set.

set -eu

die() {
	echo "moov-web: $*" >&2
	exit 64
}

if [ "${1:-}" = "caddy" ] && [ "${2:-}" = "run" ]; then
	domains=${MOOV_DOMAINS:-}
	email=${MOOV_ACME_EMAIL:-}
	upstream=${MOOV_UPSTREAM:-}

	[ -n "$domains" ] || die "MOOV_DOMAINS is required: the domain(s) this front serves, space- or comma-separated (e.g. mail.example.org)."
	case $domains in
		*[!A-Za-z0-9.,:\ *_/-]*) die "MOOV_DOMAINS contains a character that is not valid in a site address: '$domains'." ;;
	esac

	[ -n "$email" ] || die "MOOV_ACME_EMAIL is required: the contact address of the ACME (Let's Encrypt) account."
	case $email in
		*[!A-Za-z0-9.@+_-]* | *@*@* | @* | *@) die "MOOV_ACME_EMAIL is not a plain email address: '$email'." ;;
		*@*.*) ;;
		*) die "MOOV_ACME_EMAIL is not a plain email address: '$email'." ;;
	esac

	# `]` right after `!` and `[` anywhere are literal inside a POSIX bracket
	# expression: the brackets are for IPv6 literals ([::1]:8620).
	if [ -n "$upstream" ]; then
		case $upstream in
			*[!]A-Za-z0-9.:_[-]*) die "MOOV_UPSTREAM must be host:port (e.g. moovd:8620), got '$upstream'." ;;
		esac
	fi
fi

exec "$@"
