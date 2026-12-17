package main

import (
	"reflect"
	"strings"
	"testing"
)

// Tests for `moovctl branding set -domains` and the host binding's effect on
// show and grant.

func TestBrandingSetDomains(t *testing.T) {
	root := t.TempDir()
	code, stdout, stderr := runCLI(t, "", "branding", "set", "-dir", root, "-host", "mail.acme.test",
		"-domains", " Acme.test, acme-group.test ,acme.test")
	if code != exitOK {
		t.Fatalf("set -domains: %d\n%s", code, stderr)
	}
	if !strings.Contains(stdout, "acme-group.test, acme.test") || !strings.Contains(stdout, "no other host") {
		t.Fatalf("set did not explain the binding:\n%s", stdout)
	}
	if got := readDoc(t, root, "mail.acme.test").Domains; !reflect.DeepEqual(got, []string{"acme-group.test", "acme.test"}) {
		t.Fatalf("stored domains = %v", got)
	}

	// show prints them and the rule.
	_, stdout, _ = runCLI(t, "", "branding", "show", "-dir", root, "-host", "mail.acme.test")
	if !strings.Contains(stdout, "DOMAINS") || !strings.Contains(stdout, "acme-group.test, acme.test") ||
		!strings.Contains(stdout, "sign in through no other host") {
		t.Fatalf("show:\n%s", stdout)
	}

	// Another field leaves them alone (set is incremental).
	if code, _, stderr = runCLI(t, "", "branding", "set", "-dir", root, "-host", "mail.acme.test", "-name", "Acme"); code != exitOK {
		t.Fatalf("set -name: %d\n%s", code, stderr)
	}
	if got := readDoc(t, root, "mail.acme.test").Domains; len(got) != 2 {
		t.Fatalf("an unrelated set dropped the domains: %v", got)
	}

	// A second host cannot claim one of them; the refusal names the owner.
	code, _, stderr = runCLI(t, "", "branding", "set", "-dir", root, "-host", "mail.evil.test", "-domains", "evil.test,acme.test")
	if code != exitUsage || !strings.Contains(stderr, "acme.test") || !strings.Contains(stderr, "mail.acme.test") {
		t.Fatalf("duplicate claim: exit %d\n%s", code, stderr)
	}

	// Invalid domains are usage errors.
	for _, bad := range []string{"*.acme.test", "ana@acme.test", "acme", "bücher.test"} {
		if code, _, _ := runCLI(t, "", "branding", "set", "-dir", root, "-host", "mail.x.test", "-domains", bad); code != exitUsage {
			t.Errorf("-domains %q: exit %d, want usage", bad, code)
		}
	}

	// -domains "" unbinds.
	code, stdout, stderr = runCLI(t, "", "branding", "set", "-dir", root, "-host", "mail.acme.test", "-domains", "")
	if code != exitOK || !strings.Contains(stdout, "declares no domains") {
		t.Fatalf("unbind: %d\n%s%s", code, stdout, stderr)
	}
	if got := readDoc(t, root, "mail.acme.test").Domains; got != nil {
		t.Fatalf("after unbind: %v", got)
	}
	_, stdout, _ = runCLI(t, "", "branding", "show", "-dir", root, "-host", "mail.acme.test")
	if !strings.Contains(stdout, "declares no domains") {
		t.Fatalf("show of an unbound host does not explain the rule:\n%s", stdout)
	}
}

// grant refuses a mailbox that could never sign in through the host.
func TestBrandingGrantRefusesAMailboxOfAnotherHost(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"branding", "set", "-dir", root, "-host", "mail.acme.test", "-domains", "acme.test"},
		{"branding", "set", "-dir", root, "-host", "demo.test", "-name", "Demo"},
	} {
		if code, _, stderr := runCLI(t, "", args...); code != exitOK {
			t.Fatalf("%v: %s", args, stderr)
		}
	}
	cases := []struct {
		host, user string
		ok         bool
		mention    string
	}{
		{"mail.acme.test", "ana@acme.test", true, ""},
		{"demo.test", "zoe@free.test", true, ""},
		{"demo.test", "ana@acme.test", false, "mail.acme.test"},
		{"mail.acme.test", "zoe@free.test", false, "declares no domains"},
	}
	for _, c := range cases {
		code, _, stderr := runCLI(t, "", "branding", "grant", "-dir", root, "-host", c.host, "-user", c.user)
		if c.ok {
			if code != exitOK {
				t.Errorf("grant %s on %s: %d\n%s", c.user, c.host, code, stderr)
			}
			continue
		}
		if code != exitUsage || !strings.Contains(stderr, c.mention) {
			t.Errorf("grant %s on %s: exit %d, want a usage refusal mentioning %q\n%s", c.user, c.host, code, c.mention, stderr)
		}
	}
	if admins := readDoc(t, root, "demo.test").BrandAdmins; len(admins) != 1 || admins[0] != "zoe@free.test" {
		t.Fatalf("a refused grant was written: %v", admins)
	}
}
