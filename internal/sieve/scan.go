package sieve

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// deniedCapabilities are Sieve extensions a script uploaded through JMAP may
// not require, compared case-insensitively. Each one either hands the message
// to an administrator-defined program that can send it anywhere (pipe,
// execute, filter), mails a third party through a command the scanner does
// not model (vnd.dovecot.report), or is the pre-RFC notify draft whose
// recipients travel in :options (notify). Personal scripts never need them:
// Pigeonhole only offers the program extensions to administrator scripts, so
// refusing them costs a legitimate user nothing and closes the door on a
// misconfigured server.
var deniedCapabilities = map[string]bool{
	"vnd.dovecot.pipe":    true,
	"vnd.dovecot.execute": true,
	"vnd.dovecot.filter":  true,
	"vnd.dovecot.report":  true,
	"notify":              true,
}

// ScanForwardingTargets finds every destination a Sieve script can send mail
// to on its own: the targets of `redirect` (RFC 5228 §4.2, including
// RFC 6134's `redirect :list`, whose list name is returned as-is) and the
// recipients of `notify` with a mailto: method (RFC 5435 / RFC 5436).
//
// It exists for the raw-script policy gate: SieveScript/set accepts
// client-supplied Sieve, and the GC-4 security design says mail may only be
// forwarded to VERIFIED addresses — through the rule model AND through raw
// uploads, or the recipe surface would be a fence with an open gate next to
// it. The caller checks every returned string against the verified set
// literally, so anything that is not a plain verified address (a variable, an
// encoded character, a list name, a text: block) fails the gate.
//
// It is a real lexer over RFC 5228 §8.1 (comments, quoted strings with
// escapes, multi-line text: blocks with dot-stuffing) followed by a
// command-level pass, and it honors §8.1's rule that identifiers and tags
// are case-insensitive: REDIRECT is redirect. On anything it cannot tokenize
// or does not fully understand it returns an error, and the caller fails
// CLOSED — an unparseable script is refused rather than waved through.
//
// Commands deliberately NOT treated as forwarding:
//   - vacation (RFC 5230): the reply goes to the envelope sender of the
//     message being answered, never to an address the script chooses;
//     :addresses and :from only shape that reply.
//   - include (RFC 6609): :personal scripts were uploaded through this same
//     gate (or by the owner with the mailbox password, who can do anything
//     anyway) and :global scripts belong to the administrator.
func ScanForwardingTargets(content []byte) ([]string, error) {
	toks, err := lexSieve(string(content))
	if err != nil {
		return nil, err
	}
	var out []string
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokWord {
			continue
		}
		switch strings.ToLower(t.text) {
		case "require":
			args, err := commandArgs(toks, i, "require")
			if err != nil {
				return nil, err
			}
			for _, a := range args {
				if a.kind == tokString && deniedCapabilities[strings.ToLower(a.text)] {
					return nil, fmt.Errorf("sieve: the %q extension is not allowed in uploaded scripts", a.text)
				}
			}
		case "redirect":
			args, err := commandArgs(toks, i, "redirect")
			if err != nil {
				return nil, err
			}
			before := len(out)
			for _, a := range args {
				if a.kind == tokString {
					out = append(out, a.text)
				}
			}
			if len(out) == before {
				return nil, errors.New("sieve: redirect without a readable address")
			}
		case "notify":
			args, err := commandArgs(toks, i, "notify")
			if err != nil {
				return nil, err
			}
			rcpts, err := notifyRecipients(args)
			if err != nil {
				return nil, err
			}
			out = append(out, rcpts...)
		}
	}
	return out, nil
}

// commandArgs returns the tokens between the command word at toks[at] and
// its terminating ';'. A block or the end of the script before the ';' is an
// error: a forwarding command must be fully readable or the gate fails.
func commandArgs(toks []sieveTok, at int, name string) ([]sieveTok, error) {
	for j := at + 1; j < len(toks); j++ {
		if toks[j].kind == tokPunct {
			switch toks[j].text {
			case ";":
				return toks[at+1 : j], nil
			case "{", "}":
				return nil, fmt.Errorf("sieve: %s command not terminated", name)
			}
		}
	}
	return nil, fmt.Errorf("sieve: %s command not terminated", name)
}

// notifyRecipients reads an RFC 5435 notify command's arguments
// ([:from string] [:importance string] [:options string-list]
// [:message string] <method: string>) and returns the mailto: recipients.
// Any other tag (the pre-RFC draft's :method/:id/:low…) or method scheme is
// an error: only mailto: is modeled, and an unmodeled notification is an
// unverified destination.
func notifyRecipients(args []sieveTok) ([]string, error) {
	var methods []string
	for j := 0; j < len(args); j++ {
		a := args[j]
		switch a.kind {
		case tokTag:
			switch strings.ToLower(a.text) {
			case "from", "importance", "message":
				if j+1 >= len(args) || args[j+1].kind != tokString {
					return nil, fmt.Errorf("sieve: notify :%s without a string", a.text)
				}
				j++
			case "options":
				next, err := skipStringList(args, j+1)
				if err != nil {
					return nil, err
				}
				j = next - 1
			default:
				return nil, fmt.Errorf("sieve: notify :%s is not supported", a.text)
			}
		case tokString:
			methods = append(methods, a.text)
		default:
			return nil, fmt.Errorf("sieve: unexpected %q in notify", a.text)
		}
	}
	if len(methods) != 1 {
		return nil, errors.New("sieve: notify without exactly one method")
	}
	return mailtoRecipients(methods[0])
}

// skipStringList returns the index just past a string or a [ ... ] string
// list starting at args[at].
func skipStringList(args []sieveTok, at int) (int, error) {
	if at < len(args) && args[at].kind == tokString {
		return at + 1, nil
	}
	if at >= len(args) || args[at].kind != tokPunct || args[at].text != "[" {
		return 0, errors.New("sieve: expected a string list")
	}
	for j := at + 1; j < len(args); j++ {
		if args[j].kind == tokPunct && args[j].text == "]" {
			return j + 1, nil
		}
	}
	return 0, errors.New("sieve: unterminated string list")
}

// mailtoRecipients extracts every recipient of an RFC 6068 mailto: URI: the
// path's address list plus the to/cc/bcc header fields. Values are
// percent-decoded before splitting on ',', so an encoded comma cannot smuggle
// a second address past the comparison.
func mailtoRecipients(method string) ([]string, error) {
	const scheme = "mailto:"
	if len(method) < len(scheme) || !strings.EqualFold(method[:len(scheme)], scheme) {
		return nil, fmt.Errorf("sieve: notification method %q is not allowed (only mailto: is)", method)
	}
	path, query, _ := strings.Cut(method[len(scheme):], "?")
	var out []string
	add := func(enc string) error {
		dec, err := url.PathUnescape(enc)
		if err != nil {
			return fmt.Errorf("sieve: malformed mailto: URI: %w", err)
		}
		for _, a := range strings.Split(dec, ",") {
			if a = strings.TrimSpace(a); a != "" {
				out = append(out, a)
			}
		}
		return nil
	}
	if err := add(path); err != nil {
		return nil, err
	}
	if query != "" {
		for _, kv := range strings.Split(query, "&") {
			k, v, _ := strings.Cut(kv, "=")
			name, err := url.PathUnescape(k)
			if err != nil {
				return nil, fmt.Errorf("sieve: malformed mailto: URI: %w", err)
			}
			switch strings.ToLower(name) {
			case "to", "cc", "bcc":
				if err := add(v); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("sieve: mailto: notification without a recipient")
	}
	return out, nil
}

type tokKind int

const (
	tokWord   tokKind = iota // identifier or number
	tokTag                   // ":" identifier; text holds the identifier
	tokString                // quoted string or text: block, decoded
	tokPunct                 // ; , [ ] { } ( )
)

type sieveTok struct {
	kind tokKind
	text string
}

// lexSieve tokenizes a script per RFC 5228 §8.1. Bare LF is accepted as a
// line ending alongside CRLF (Pigeonhole accepts both).
func lexSieve(text string) ([]sieveTok, error) {
	var toks []sieveTok
	i, n := 0, len(text)
	for i < n {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '#':
			for i < n && text[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && text[i+1] == '*':
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return nil, errors.New("sieve: unterminated bracket comment")
			}
			i += 2 + end + 2
		case c == '"':
			s, next, err := lexQuoted(text, i+1)
			if err != nil {
				return nil, err
			}
			toks = append(toks, sieveTok{tokString, s})
			i = next
		case c == ':':
			start := i + 1
			j := start
			for j < n && isWordByte(text[j]) {
				j++
			}
			if j == start {
				return nil, errors.New("sieve: ':' not followed by a tag name")
			}
			toks = append(toks, sieveTok{tokTag, text[start:j]})
			i = j
		case isWordByte(c):
			start := i
			for i < n && isWordByte(text[i]) {
				i++
			}
			word := text[start:i]
			if strings.EqualFold(word, "text") && i < n && text[i] == ':' {
				s, next, err := lexMultiline(text, i+1)
				if err != nil {
					return nil, err
				}
				toks = append(toks, sieveTok{tokString, s})
				i = next
				continue
			}
			toks = append(toks, sieveTok{tokWord, word})
		case strings.IndexByte(";,[]{}()", c) >= 0:
			toks = append(toks, sieveTok{tokPunct, string(c)})
			i++
		default:
			return nil, fmt.Errorf("sieve: unexpected byte 0x%02x outside a string", c)
		}
	}
	return toks, nil
}

// lexQuoted decodes a quoted string whose opening quote precedes at. Per
// §2.4.2 a backslash makes the next character literal.
func lexQuoted(text string, at int) (string, int, error) {
	var b strings.Builder
	for i := at; i < len(text); i++ {
		switch c := text[i]; c {
		case '"':
			return b.String(), i + 1, nil
		case '\\':
			if i+1 >= len(text) {
				return "", 0, errors.New("sieve: unterminated escape in string")
			}
			i++
			b.WriteByte(text[i])
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, errors.New("sieve: unterminated string")
}

// lexMultiline decodes a text: block starting right after "text:":
// optional SP/HTAB, then a hash comment or a line break, then lines up to a
// line holding only "." (§8.1). A leading ".." loses one dot (dot-stuffing).
// The value keeps each line's CRLF, as Pigeonhole does.
func lexMultiline(text string, at int) (string, int, error) {
	i, n := at, len(text)
	for i < n && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	switch {
	case i < n && text[i] == '#':
	case i < n && (text[i] == '\r' || text[i] == '\n'):
	default:
		return "", 0, errors.New("sieve: malformed text: block")
	}
	nl := strings.IndexByte(text[i:], '\n')
	if nl < 0 {
		return "", 0, errors.New("sieve: unterminated text: block")
	}
	i += nl + 1
	var b strings.Builder
	for {
		if i >= n {
			return "", 0, errors.New("sieve: unterminated text: block")
		}
		end := strings.IndexByte(text[i:], '\n')
		var line string
		next := n
		if end < 0 {
			line = text[i:]
		} else {
			line = text[i : i+end]
			next = i + end + 1
		}
		line = strings.TrimSuffix(line, "\r")
		if line == "." {
			return b.String(), next, nil
		}
		if end < 0 {
			return "", 0, errors.New("sieve: unterminated text: block")
		}
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		b.WriteString(line)
		b.WriteString("\r\n")
		i = next
	}
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}
