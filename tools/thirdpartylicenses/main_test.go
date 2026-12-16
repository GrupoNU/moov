package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsLicenseFile(t *testing.T) {
	for name, want := range map[string]bool{
		"LICENSE":        true,
		"LICENSE.md":     true,
		"LICENSE.txt":    true,
		"License":        true,
		"LICENCE":        true, //nolint:misspell // the British spelling is a real license file name
		"LICENSE-MIT":    true,
		"COPYING":        true,
		"NOTICE":         true,
		"NOTICE.txt":     true,
		"PATENTS":        true,
		"README.md":      false,
		"license.go":     false,
		"licenses":       false,
		"LICENSEE.md":    false,
		"go.mod":         false,
		"notice_test.go": false,
	} {
		if got := isLicenseFile(name); got != want {
			t.Errorf("isLicenseFile(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParseModules(t *testing.T) {
	out := "golang.org/x/text\tv0.45.0\n" +
		"github.com/jackc/pgx/v5\tv5.13.0\n" +
		"golang.org/x/text\tv0.45.0\n" + // one line per package: deduplicated
		"\n"
	mods, err := parseModules(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 2 {
		t.Fatalf("got %d modules, want 2: %v", len(mods), mods)
	}
	// Sorted by path, so the generated index is stable across builds.
	if mods[0].Path != "github.com/jackc/pgx/v5" || mods[1].Version != "v0.45.0" {
		t.Errorf("unexpected modules: %v", mods)
	}

	if _, err := parseModules("only-a-path\n"); err == nil {
		t.Error("a malformed line must be an error, not a silently skipped module")
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectCopiesEveryModuleLicense(t *testing.T) {
	root := t.TempDir()
	vendor := filepath.Join(root, "vendor")
	write(t, filepath.Join(vendor, "example.com/a/LICENSE"), "MIT a")
	write(t, filepath.Join(vendor, "example.com/a/NOTICE"), "notice a")
	write(t, filepath.Join(vendor, "example.com/a/a.go"), "package a")
	write(t, filepath.Join(vendor, "example.com/b/v2/LICENSE.md"), "BSD b")
	goroot := filepath.Join(root, "goroot")
	write(t, filepath.Join(goroot, "LICENSE"), "Go BSD")
	write(t, filepath.Join(goroot, "PATENTS"), "Go patents")

	out := filepath.Join(root, "out")
	mods := []module{{Path: "example.com/a", Version: "v1.0.0"}, {Path: "example.com/b/v2", Version: "v2.1.0"}}
	if err := collect(vendor, goroot, "go1.27.5", mods, out); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		"example.com/a/LICENSE":       "MIT a",
		"example.com/a/NOTICE":        "notice a",
		"example.com/b/v2/LICENSE.md": "BSD b",
		"golang.org/go/LICENSE":       "Go BSD",
		"golang.org/go/PATENTS":       "Go patents",
	} {
		got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "example.com/a/a.go")); !os.IsNotExist(err) {
		t.Error("source files must not be copied, only license texts")
	}

	index, err := os.ReadFile(filepath.Join(out, "MODULES.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"example.com/a v1.0.0", "example.com/b/v2 v2.1.0", "go (standard library) go1.27.5"} {
		if !strings.Contains(string(index), line) {
			t.Errorf("MODULES.txt lacks %q:\n%s", line, index)
		}
	}
}

func TestCollectFailsOnAModuleWithoutALicense(t *testing.T) {
	// The notice set must never be silently incomplete: a linked module with
	// no license text is a question for a human, so the build stops.
	root := t.TempDir()
	vendor := filepath.Join(root, "vendor")
	write(t, filepath.Join(vendor, "example.com/nolicense/x.go"), "package x")
	goroot := filepath.Join(root, "goroot")
	write(t, filepath.Join(goroot, "LICENSE"), "Go BSD")

	err := collect(vendor, goroot, "go1.27.5", []module{{Path: "example.com/nolicense", Version: "v0.1.0"}}, filepath.Join(root, "out"))
	if err == nil || !strings.Contains(err.Error(), "example.com/nolicense") {
		t.Fatalf("want an error naming the module, got %v", err)
	}
}
