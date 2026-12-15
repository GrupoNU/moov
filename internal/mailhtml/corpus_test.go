package mailhtml

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/GrupoNU/moov/internal/parser"
)

// The MIME corpus (testdata/mime-corpus, manifest-as-spec) run through the
// production path: the real parser cascade decodes each case, and every text
// part it produces goes through Sanitize the way bodyValuesFor sends it.
//
// What "no case breaks" means here, concretely:
//
//   - no panic (the test would crash) and no hang: each call is timed against
//     a generous per-part budget;
//   - the output satisfies the policy when re-parsed (assertInert);
//   - the VISIBLE TEXT a browser would render is the same before and after
//     sanitization — the policy removes capability, never the sender's words.
//
// Every text/* part is checked AS IF it were HTML, text/plain included: only a
// handful of corpus cases carry text/html, but all of them carry hostile byte
// sequences (charset lies, NULs, broken encodings, stray angle brackets), and
// the sanitizer must survive — and preserve the text of — arbitrary content,
// not just well-meant HTML.

type corpusEntry struct {
	ID       string `yaml:"id"`
	File     string `yaml:"file"`
	External bool   `yaml:"external"`
}

// perPartBudget bounds one Sanitize call on corpus content. It is a hang
// detector, not the performance bar — BenchmarkSanitize* measures that — so it
// is set far above any expected cost to stay stable under -race on a loaded
// CI machine.
const perPartBudget = 2 * time.Second

func TestCorpusSanitizesWithoutLoss(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "mime-corpus")
	data, err := os.ReadFile(filepath.Join(dir, "manifest.yaml")) //nolint:gosec // fixed test-data path
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	var m struct {
		Cases []corpusEntry `yaml:"cases"`
	}
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	if len(m.Cases) < 110 {
		t.Fatalf("manifest has %d cases; the corpus is at least the 110 of S4", len(m.Cases))
	}

	var htmlParts, textParts int
	var slowest time.Duration
	var slowestCase string
	for _, c := range m.Cases {
		t.Run(c.ID, func(t *testing.T) {
			if c.External {
				t.Skip("external case, not committed to the repository")
			}
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.File))) //nolint:gosec // fixed test-data path
			if err != nil {
				t.Fatalf("reading case: %v", err)
			}
			msg := parser.ParseBytes(raw, parser.DefaultLimits())
			for _, p := range msg.Parts {
				if !strings.HasPrefix(p.MediaType, "text/") {
					continue
				}
				in := string(p.Content)

				start := time.Now()
				out := Sanitize(in)
				took := time.Since(start)
				if took > perPartBudget {
					t.Errorf("part %d: Sanitize took %v (budget %v)", p.Index, took, perPartBudget)
				}
				if took > slowest {
					slowest, slowestCase = took, c.ID
				}
				assertInert(t, out)

				if p.MediaType == "text/html" {
					htmlParts++
				} else {
					textParts++
				}
				before := visibleText(parseDoc(t, in))
				after := visibleText(parseDoc(t, out))
				if before != after {
					t.Errorf("part %d: visible text changed\nbefore: %q\nafter:  %q", p.Index, clip(before), clip(after))
				}
			}
		})
	}
	t.Logf("corpus: visible text preserved in %d text/html and %d other text parts; slowest call %v (%s)",
		htmlParts, textParts, slowest, slowestCase)
	if htmlParts == 0 {
		t.Error("no text/html part was exercised; the corpus or the parser changed shape")
	}
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}

// corpusHTMLParts returns every text/html part's content in the corpus, for
// the benchmark. Sorted by size so runs are comparable.
func corpusHTMLParts(tb testing.TB) []string {
	tb.Helper()
	dir := filepath.Join("..", "..", "testdata", "mime-corpus")
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".eml") {
			return err
		}
		raw, err := os.ReadFile(path) //nolint:gosec // test-data walk
		if err != nil {
			return err
		}
		for _, p := range parser.ParseBytes(raw, parser.DefaultLimits()).Parts {
			if p.MediaType == "text/html" {
				out = append(out, string(p.Content))
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatalf("walking corpus: %v", err)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) < len(out[j]) })
	return out
}
