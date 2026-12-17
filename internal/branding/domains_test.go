package branding

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeDomainTable(t *testing.T) {
	ok := map[string]string{
		"acme.example":          "acme.example",
		" ACME.Example. ":       "acme.example",
		"mail.sub.acme.example": "mail.sub.acme.example",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
	}
	for in, want := range ok {
		if got, valid := NormalizeDomain(in); !valid || got != want {
			t.Errorf("NormalizeDomain(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{
		"", "   ", "*.acme.example", "*", "user@acme.example", "@acme.example",
		"acme example", "acme.example:25", "localhost", "bücher.example",
		"acme..example", "-acme.example", "acme/example", "acme\texample",
	} {
		if got, valid := NormalizeDomain(bad); valid {
			t.Errorf("NormalizeDomain(%q) = %q, accepted; want refused", bad, got)
		}
	}
}

func TestNormalizeDomainsSortsAndDedupes(t *testing.T) {
	got, err := NormalizeDomains([]string{"B.example", "a.example", "b.example."})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.example", "b.example"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got, err := NormalizeDomains(nil); err != nil || got != nil {
		t.Fatalf("empty list = %v, %v; want nil, nil", got, err)
	}
	if _, err := NormalizeDomains([]string{"a.example", "*.b.example"}); !errors.Is(err, ErrInvalidDomain) {
		t.Fatalf("a wildcard was accepted: %v", err)
	}
}

func bind(declared map[string][]string) Binding { return newBinding(declared) }

// Rule 4: no host declares anything → every mailbox on every host, exactly as
// before the field existed.
func TestBindingUnboundAdmitsEverything(t *testing.T) {
	b := bind(map[string][]string{"mail.acme.example": nil})
	if b.Bound() {
		t.Fatal("a table with no declared domains reports itself bound")
	}
	for _, host := range []string{"", "mail.acme.example", "demo.example", "anything"} {
		for _, mbox := range []string{"ana@acme.example", "bob@other.example", "garbage"} {
			if a := b.Admits(host, mbox); !a.OK {
				t.Errorf("Admits(%q, %q) = %+v; want OK", host, mbox, a)
			}
		}
	}
}

func TestBindingRules(t *testing.T) {
	b := bind(map[string][]string{
		"mail.acme.example":  {"acme.example", "acme-group.example"},
		"mail.other.example": {"other.example"},
		"demo.example":       nil, // a branded host with no binding: generic
	})
	cases := []struct {
		host, mailbox string
		want          Admission
	}{
		// Rule 2: a bound host admits only its own domains.
		{"mail.acme.example", "ana@acme.example", Admission{OK: true}},
		{"mail.acme.example", "ana@ACME-group.example", Admission{OK: true}},
		{"mail.acme.example", "bob@other.example", Admission{Reason: RefusalOtherHost, Owner: "mail.other.example"}},
		{"mail.acme.example", "zoe@free.example", Admission{Reason: RefusalUnbound}},
		// Rule 3: a generic host admits only what nobody claims.
		{"demo.example", "zoe@free.example", Admission{OK: true}},
		{"demo.example", "ana@acme.example", Admission{Reason: RefusalOtherHost, Owner: "mail.acme.example"}},
		{"", "ana@acme.example", Admission{Reason: RefusalOtherHost, Owner: "mail.acme.example"}},
		{"unconfigured.example", "zoe@free.example", Admission{OK: true}},
		{"mail.other.example", "bob@other.example", Admission{OK: true}},
	}
	for _, c := range cases {
		if got := b.Admits(c.host, c.mailbox); got != c.want {
			t.Errorf("Admits(%q, %q) = %+v; want %+v", c.host, c.mailbox, got, c.want)
		}
	}
}

// A domain two hosts claim fails closed: neither host, nor the generic one,
// admits it — and the conflict is reported with both hosts.
func TestBindingConflictFailsClosed(t *testing.T) {
	b := bind(map[string][]string{
		"mail.a.example": {"shared.example", "a.example"},
		"mail.b.example": {"shared.example"},
	})
	for _, host := range []string{"mail.a.example", "mail.b.example", "demo.example", ""} {
		if got := b.Admits(host, "x@shared.example"); got.OK || got.Reason != RefusalConflict || got.Owner != "" {
			t.Errorf("Admits(%q, shared) = %+v; want a conflict refusal with no owner", host, got)
		}
	}
	// The rest of a's binding is unaffected.
	if got := b.Admits("mail.a.example", "x@a.example"); !got.OK {
		t.Errorf("a's own domain refused: %+v", got)
	}
	// b declares only the conflicted domain: it is still a BOUND host, so it
	// does not fall back to admitting unclaimed domains.
	if got := b.Admits("mail.b.example", "x@free.example"); got.OK {
		t.Errorf("a host whose only domain is conflicted became generic: %+v", got)
	}
	want := []DomainConflict{{Domain: "shared.example", Hosts: []string{"mail.a.example", "mail.b.example"}}}
	if got := b.Conflicts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Conflicts() = %+v; want %+v", got, want)
	}
}

func writeHost(t *testing.T, root, host string, f File) {
	t.Helper()
	d, err := HostDir(root, host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write(f); err != nil {
		t.Fatalf("writing %s: %v", host, err)
	}
}

func TestLoadBindingReadsTheRoot(t *testing.T) {
	root := t.TempDir()
	writeHost(t, root, "mail.acme.example", File{Name: "Acme", Domains: []string{"Acme.Example"}})
	writeHost(t, root, "demo.example", File{Name: "Demo"})
	// A malformed document is reported, not fatal.
	bad := filepath.Join(root, "broken.example")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, ConfigFile), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, problems := LoadBinding(root)
	if !b.Bound() || b.OwnerOf("acme.example") != "mail.acme.example" {
		t.Fatalf("binding not read: %+v", b)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), "broken.example") {
		t.Fatalf("problems = %v; want the malformed host named", problems)
	}
	if b, problems := LoadBinding(filepath.Join(root, "missing")); b.Bound() || len(problems) != 0 {
		t.Fatalf("a missing root = %+v, %v; want an empty table and no problem", b, problems)
	}
	if b, _ := LoadBinding(""); b.Bound() {
		t.Fatal("no root is a binding")
	}
}

// The writer — shared by moovctl and the admin API — refuses a domain another
// host already declares, and the refusal names that host.
func TestWriteRefusesADomainAnotherHostClaims(t *testing.T) {
	root := t.TempDir()
	writeHost(t, root, "mail.acme.example", File{Domains: []string{"acme.example"}})

	d, _ := HostDir(root, "mail.evil.example")
	_, err := d.Write(File{Name: "Evil", Domains: []string{"evil.example", "ACME.example"}})
	var claimed *DomainClaimedError
	if !errors.As(err, &claimed) || claimed.Domain != "acme.example" || claimed.Host != "mail.acme.example" {
		t.Fatalf("err = %v; want a DomainClaimedError naming acme.example on mail.acme.example", err)
	}
	if d.Exists() {
		t.Fatal("a refused write left a document behind")
	}

	// Re-writing the owner with the same domain is not a conflict with itself.
	writeHost(t, root, "mail.acme.example", File{Name: "Acme", Domains: []string{"acme.example"}})
}

func TestWriteNormalizesAndValidatesDomains(t *testing.T) {
	root := t.TempDir()
	d, _ := HostDir(root, "mail.acme.example")
	if _, err := d.Write(File{Domains: []string{"*.acme.example"}}); !errors.Is(err, ErrInvalidDomain) {
		t.Fatalf("wildcard accepted: %v", err)
	}
	if _, err := d.Write(File{Domains: []string{"B.example", "a.example", "a.example"}}); err != nil {
		t.Fatal(err)
	}
	f, err := d.Read()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.example", "b.example"}; !reflect.DeepEqual(f.Domains, want) {
		t.Fatalf("stored %v; want %v", f.Domains, want)
	}
}

// A conflict that is ALREADY on disk (hand-edited) must not block an
// unrelated write to either host: only domains a write adds are checked.
func TestWriteToleratesAnExistingConflictItDoesNotAdd(t *testing.T) {
	root := t.TempDir()
	writeHost(t, root, "mail.a.example", File{Domains: []string{"shared.example"}})
	other := filepath.Join(root, "mail.b.example")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ConfigFile),
		[]byte(`{"domains":["shared.example"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d := DirAt(other)
	f, _ := d.Read()
	f.Name = "B"
	if _, err := d.Write(f); err != nil {
		t.Fatalf("an unrelated write was blocked by a pre-existing conflict: %v", err)
	}
}

// Reset is the panel's: it must not unbind the operator's domains.
func TestResetPreservesDomains(t *testing.T) {
	root := t.TempDir()
	writeHost(t, root, "mail.acme.example", File{Name: "Acme", Domains: []string{"acme.example"}})
	d, _ := HostDir(root, "mail.acme.example")
	kept, _, err := d.Reset()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(kept.Domains, []string{"acme.example"}) || kept.Name != "" {
		t.Fatalf("Reset kept %+v; want only the domains", kept)
	}
	if kept.HasBrand() {
		t.Fatal("a document holding only domains reports a visible brand")
	}
}

func TestMailboxDomain(t *testing.T) {
	for in, want := range map[string]string{
		"Ana@ACME.example": "acme.example",
		"a@b@c.example":    "c.example",
		"nodomain":         "",
		"x@":               "",
		"x@localhost":      "",
	} {
		if got := MailboxDomain(in); got != want {
			t.Errorf("MailboxDomain(%q) = %q; want %q", in, got, want)
		}
	}
}
