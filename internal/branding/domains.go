package branding

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Host-to-domain binding: "each mail domain has exactly one door".
//
// One moovd serves several hostnames, each with its own brand. Without a
// binding, any mailbox of the Mailcow could sign in through any of them: a
// customer's users could use another customer's branded host. A host's
// branding.json may therefore declare `domains`, the mail domains (the part
// after "@") whose mailboxes it serves, and the rule is:
//
//   - a host that DECLARES domains admits only mailboxes of those domains;
//   - a host that declares none (the generic host, an unbranded host, any
//     Host header nobody configured) admits only mailboxes whose domain NO
//     host claims;
//   - when no host declares anything, everything is admitted — exactly the
//     behavior before the field existed.
//
// A domain claimed by two hosts is a configuration error. The writer refuses
// to create one (Dir.Write); a table built from files that carry one anyway
// (hand-edited) grants the domain to NEITHER host and to no generic host
// either: it fails closed for that domain, and the conflict is reported so
// the server can log it naming both hosts.
//
// IDNA: there is no IDNA library in this module and the binding does not add
// one. A domain is stored in its ASCII (A-label, "xn--…") form, which is also
// the form Mailcow and Dovecot authenticate; a Unicode domain is refused with
// a message saying so.

// MaxDomains caps how many domains one host may declare. Generous for a real
// customer (a handful of brands and aliases), small enough that a hostile
// file cannot make every authenticated request scan a huge list.
const MaxDomains = 256

// ErrInvalidDomain is the refusal of something that is not a mail domain.
var ErrInvalidDomain = errors.New("not a mail domain (want the part after @, e.g. example.com; " +
	"ASCII only — write an internationalized domain in its xn-- form; no wildcards)")

// DomainClaimedError is the writer's refusal of a domain another host
// already declares.
type DomainClaimedError struct {
	Domain string
	Host   string
}

func (e *DomainClaimedError) Error() string {
	return fmt.Sprintf("the domain %s is already bound to the host %s; a mail domain has exactly one "+
		"host (remove it there first)", e.Domain, e.Host)
}

// NormalizeDomain lowercases and trims a mail domain and reports whether it is
// one: a plain hostname (NormalizeHost's alphabet) with at least one dot. A
// wildcard, an "@", whitespace inside, a port or a non-ASCII character is
// refused rather than repaired: a binding is a security boundary, and an
// operator who typed "*.acme.example" must learn now that it means nothing.
func NormalizeDomain(raw string) (string, bool) {
	d := strings.TrimSpace(raw)
	if d == "" || strings.ContainsAny(d, "@*: \t\r\n") {
		return "", false
	}
	d = strings.TrimSuffix(strings.ToLower(d), ".")
	if NormalizeHost(d) != d || !strings.Contains(d, ".") || len(d) > 253 {
		return "", false
	}
	return d, true
}

// NormalizeDomains normalizes a list: every entry must be a domain, the
// result is sorted and free of duplicates, and an empty result is nil.
func NormalizeDomains(raw []string) ([]string, error) {
	if len(raw) > MaxDomains {
		return nil, fmt.Errorf("%d domains; at most %d per host", len(raw), MaxDomains)
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, r := range raw {
		d, ok := NormalizeDomain(r)
		if !ok {
			return nil, fmt.Errorf("%q: %w", r, ErrInvalidDomain)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out, nil
}

// MailboxDomain returns the normalized domain of a mailbox address, or "".
func MailboxDomain(mailbox string) string {
	m := strings.ToLower(strings.TrimSpace(mailbox))
	at := strings.LastIndexByte(m, '@')
	if at < 0 || at == len(m)-1 {
		return ""
	}
	d, ok := NormalizeDomain(m[at+1:])
	if !ok {
		return ""
	}
	return d
}

// The reasons a binding refuses a mailbox on a host. They are the label
// values of the wrong-host metric and the words of the log, so they are few
// and stable.
const (
	// RefusalOtherHost: the domain belongs to another host.
	RefusalOtherHost = "other_host"
	// RefusalUnbound: this host declares domains and the mailbox's domain is
	// claimed by no host, so it signs in through the generic host.
	RefusalUnbound = "unbound"
	// RefusalConflict: two hosts claim the domain; nobody is admitted.
	RefusalConflict = "conflict"
)

// Admission is a binding's verdict on one mailbox at one host.
type Admission struct {
	// OK reports that the mailbox may authenticate through the host.
	OK bool
	// Reason is one of the Refusal* constants when !OK.
	Reason string
	// Owner is the host the mailbox's domain IS bound to, when exactly one
	// host claims it; "" otherwise (unbound, conflicted).
	Owner string
}

// DomainConflict is one domain claimed by more than one host.
type DomainConflict struct {
	Domain string
	Hosts  []string // sorted
}

// Binding is the host<->domain table read from a branding root.
type Binding struct {
	// owner maps a domain claimed by exactly one host to that host.
	owner map[string]string
	// conflicted are the domains claimed by two or more hosts.
	conflicted map[string][]string
	// declares records every host that declares at least one domain —
	// conflicted ones included: such a host is a bound host, it just has
	// nothing it may admit for that domain.
	declares map[string]bool
}

// Bound reports whether any host declares domains. A table where none does
// admits everything (backward compatibility).
func (b Binding) Bound() bool { return len(b.declares) > 0 }

// Conflicts lists the domains claimed by more than one host, sorted.
func (b Binding) Conflicts() []DomainConflict {
	out := make([]DomainConflict, 0, len(b.conflicted))
	for d, hosts := range b.conflicted {
		out = append(out, DomainConflict{Domain: d, Hosts: append([]string(nil), hosts...)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out
}

// Declares reports whether a host (normalized) declares mail domains, which
// makes it the one door for them.
func (b Binding) Declares(host string) bool { return b.declares[host] }

// OwnerOf returns the single host a domain is bound to, or "".
func (b Binding) OwnerOf(domain string) string { return b.owner[domain] }

// Admits applies the rule to a mailbox arriving through a host. host must be
// normalized (NormalizeHost); "" is any host nobody could configure, which is
// a generic host.
func (b Binding) Admits(host, mailbox string) Admission {
	if !b.Bound() {
		return Admission{OK: true}
	}
	domain := MailboxDomain(mailbox)
	if _, bad := b.conflicted[domain]; bad && domain != "" {
		return Admission{Reason: RefusalConflict}
	}
	owner := b.owner[domain]
	if b.declares[host] {
		if owner == host {
			return Admission{OK: true}
		}
		if owner == "" {
			return Admission{Reason: RefusalUnbound}
		}
		return Admission{Reason: RefusalOtherHost, Owner: owner}
	}
	// A generic host: only what nobody claims.
	if owner == "" {
		return Admission{OK: true}
	}
	return Admission{Reason: RefusalOtherHost, Owner: owner}
}

// newBinding builds a table from host -> declared domains (already
// normalized).
func newBinding(declared map[string][]string) Binding {
	b := Binding{
		owner:      make(map[string]string),
		conflicted: make(map[string][]string),
		declares:   make(map[string]bool),
	}
	claims := make(map[string][]string)
	for host, domains := range declared {
		if len(domains) == 0 {
			continue
		}
		b.declares[host] = true
		for _, d := range domains {
			claims[d] = append(claims[d], host)
		}
	}
	for d, hosts := range claims {
		if len(hosts) == 1 {
			b.owner[d] = hosts[0]
			continue
		}
		sort.Strings(hosts)
		b.conflicted[d] = hosts
	}
	return b
}

// LoadBinding reads every host directory under root and builds the table.
//
// It never fails as a whole: a host whose document is unreadable, malformed
// or carries an invalid domain contributes the domains it validly declares
// (none for an unreadable document) and the problem is returned in problems,
// for the caller to log. A missing root is an empty table — no binding, which
// is the behavior before this feature existed.
func LoadBinding(root string) (Binding, []error) {
	declared, problems := readDeclared(root)
	return newBinding(declared), problems
}

// readDeclared maps each configured host under root to its declared domains.
func readDeclared(root string) (map[string][]string, []error) {
	declared := make(map[string][]string)
	root = strings.TrimSpace(root)
	if root == "" {
		return declared, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return declared, nil
		}
		return declared, []error{fmt.Errorf("reading the branding root %s: %w", root, err)}
	}
	var problems []error
	for _, entry := range entries {
		host := entry.Name()
		// Only directories named exactly as NormalizeHost would name them can
		// be reached by a request; anything else is not a host.
		if !entry.IsDir() || NormalizeHost(host) != host {
			continue
		}
		d := Dir{path: filepath.Join(root, host)}
		if !d.Exists() {
			continue
		}
		f, err := d.Read()
		if err != nil {
			problems = append(problems, fmt.Errorf("host %s: %w", host, err))
			continue
		}
		if len(f.Domains) == 0 {
			continue
		}
		var valid []string
		for _, raw := range f.Domains {
			if dom, ok := NormalizeDomain(raw); ok {
				valid = append(valid, dom)
			} else {
				problems = append(problems, fmt.Errorf("host %s: domain %q: %w", host, raw, ErrInvalidDomain))
			}
		}
		if len(valid) > MaxDomains {
			problems = append(problems, fmt.Errorf("host %s declares %d domains; only the first %d are read",
				host, len(valid), MaxDomains))
			valid = valid[:MaxDomains]
		}
		declared[host] = valid
	}
	return declared, problems
}

// checkDomainClaims refuses a write that would bind a domain another host
// under the same root already declares. Only the domains being ADDED are
// checked: a conflict that already exists on disk (a hand-edited file) must
// not stop an unrelated write to the brand — the server fails closed on it
// and logs it, which is where it gets fixed.
func (d Dir) checkDomainClaims(added []string) error {
	if len(added) == 0 {
		return nil
	}
	root, self := filepath.Dir(d.path), filepath.Base(d.path)
	declared, _ := readDeclared(root)
	for _, dom := range added {
		var holders []string
		for host, domains := range declared {
			if host == self {
				continue
			}
			for _, have := range domains {
				if have == dom {
					holders = append(holders, host)
				}
			}
		}
		if len(holders) > 0 {
			sort.Strings(holders)
			return &DomainClaimedError{Domain: dom, Host: holders[0]}
		}
	}
	return nil
}
