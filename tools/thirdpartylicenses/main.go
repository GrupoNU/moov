// Command thirdpartylicenses collects the license texts of every Go module
// linked into the given packages, for shipping next to the binaries.
//
// The moov image redistributes compiled third-party code, and most of those
// licenses (BSD, MIT, Apache-2.0) require their notice to travel with the
// binary. This tool asks the toolchain which modules are ACTUALLY linked
// (`go list -deps` over the main packages, for the target GOOS/GOARCH) rather
// than trusting vendor/modules.txt, which also lists test-only dependencies,
// and copies each module's license files out of vendor/. The Go standard
// library is linked too, so its LICENSE and PATENTS are included.
//
// It runs inside the image's build stage with -mod=vendor and needs no
// network. A linked module with no license file is an error: a notice set that
// is silently incomplete is worse than a failed build, because nobody would
// ever look again.
//
// Usage:
//
//	thirdpartylicenses -out DIR PACKAGE...
//
// Output: DIR/<module path>/<license files>, DIR/golang.org/go/ for the
// standard library, and DIR/MODULES.txt listing every module and version.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// module is one linked, non-main module.
type module struct {
	Path    string
	Version string
}

// licenseName matches the conventional names of license and notice files:
// LICENSE (either spelling), COPYING, NOTICE, PATENTS, optionally followed by an
// extension or a suffix such as "-MIT". Case-insensitive.
var licenseName = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([.-][a-z0-9.-]*)?$`)

func isLicenseFile(name string) bool {
	return licenseName.MatchString(name) && !strings.HasSuffix(strings.ToLower(name), ".go")
}

// parseModules reads `go list -deps` output of the form "path\tversion", one
// line per linked package, and returns each module once, sorted by path.
func parseModules(out string) ([]module, error) {
	seen := map[string]module{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		path, version, ok := strings.Cut(line, "\t")
		if !ok || path == "" {
			return nil, fmt.Errorf("unexpected go list line %q", line)
		}
		seen[path] = module{Path: path, Version: version}
	}
	mods := make([]module, 0, len(seen))
	for _, m := range seen {
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Path < mods[j].Path })
	return mods, nil
}

// copyLicenses copies the license files found directly in src to dst and
// returns how many there were.
func copyLicenses(src, dst string) (int, error) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !e.Type().IsRegular() || !isLicenseFile(e.Name()) {
			continue
		}
		if err := os.MkdirAll(dst, 0o755); err != nil { // #nosec G301 -- public notices, world-readable in the image
			return n, err
		}
		if err := copyFile(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- paths come from the vendored tree
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst) // #nosec G304 -- inside the chosen output directory
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// collect writes the license files of mods (read from vendorDir) and of the
// Go distribution at goroot into outDir, plus the MODULES.txt index.
func collect(vendorDir, goroot, goVersion string, mods []module, outDir string) error {
	var missing []string
	var index strings.Builder
	index.WriteString("# Go modules linked into the moov image's binaries, with the\n")
	index.WriteString("# license files shipped next to this file (one directory per module).\n")

	for _, m := range mods {
		n, err := copyLicenses(filepath.Join(vendorDir, filepath.FromSlash(m.Path)), filepath.Join(outDir, filepath.FromSlash(m.Path)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s: %w", m.Path, err)
		}
		if n == 0 {
			missing = append(missing, m.Path)
			continue
		}
		fmt.Fprintf(&index, "%s %s\n", m.Path, m.Version)
	}
	if len(missing) > 0 {
		return fmt.Errorf("no license file found in vendor/ for: %s", strings.Join(missing, ", "))
	}

	n, err := copyLicenses(goroot, filepath.Join(outDir, "golang.org", "go"))
	if err != nil {
		return fmt.Errorf("go distribution: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("no LICENSE found in GOROOT %s", goroot)
	}
	fmt.Fprintf(&index, "go (standard library) %s -> golang.org/go/\n", goVersion)

	return os.WriteFile(filepath.Join(outDir, "MODULES.txt"), []byte(index.String()), 0o644) // #nosec G306 -- public notices
}

func run(ctx context.Context, outDir string, pkgs []string) error {
	args := append([]string{"list", "-deps", "-f",
		"{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}{{end}}{{end}}"}, pkgs...)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "go", args...) // #nosec G204 -- fixed binary, package patterns from the build
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go list: %w: %s", err, stderr.String())
	}
	mods, err := parseModules(stdout.String())
	if err != nil {
		return err
	}

	// The toolchain that builds the binaries is the one whose standard library
	// they link, so its GOROOT is asked rather than this program's own.
	var env bytes.Buffer
	cmd = exec.CommandContext(ctx, "go", "env", "GOMOD", "GOROOT", "GOVERSION")
	cmd.Stdout = &env
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(env.String()), "\n")
	if len(lines) != 3 {
		return fmt.Errorf("go env: unexpected output %q", env.String())
	}
	gomod, goroot, goVersion := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), strings.TrimSpace(lines[2])
	vendorDir := filepath.Join(filepath.Dir(gomod), "vendor")

	return collect(vendorDir, goroot, goVersion, mods, outDir)
}

func main() {
	out := flag.String("out", "", "output directory (required)")
	flag.Parse()
	if *out == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: thirdpartylicenses -out DIR PACKAGE...")
		os.Exit(2)
	}
	if err := run(context.Background(), *out, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "thirdpartylicenses:", err)
		os.Exit(1)
	}
}
