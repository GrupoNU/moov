package mailhtml

import (
	"strings"
	"testing"
)

// The cost of layer 1, measured against the "<100 ms perceived" bar of rule 1.
// Sanitize runs once per text/html part per Email/get with bodies, i.e. on
// message open — so the number that matters is the per-message latency of a
// real newsletter and of the worst realistic one, not throughput.
//
//	go test -run '^$' -bench Sanitize -benchmem ./internal/mailhtml/

func BenchmarkSanitizeNewsletter(b *testing.B) {
	in := readFixture(b, "newsletter.html")
	b.SetBytes(int64(len(in)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Sanitize(in)
	}
}

// A heavy newsletter: the product grid repeated until the body is ~500 KB,
// well past what bulk senders ship (Gmail clips at 102 KB) — the upper bound
// a reader will realistically open.
func BenchmarkSanitizeHeavyNewsletter(b *testing.B) {
	in := heavyNewsletter(b, 500<<10)
	b.SetBytes(int64(len(in)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Sanitize(in)
	}
}

// Every text/html part of the MIME corpus, sanitized once per iteration.
func BenchmarkSanitizeCorpus(b *testing.B) {
	parts := corpusHTMLParts(b)
	var total int64
	for _, p := range parts {
		total += int64(len(p))
	}
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range parts {
			_ = Sanitize(p)
		}
	}
}

func heavyNewsletter(tb testing.TB, size int) string {
	tb.Helper()
	base := readFixture(tb, "newsletter.html")
	start := strings.Index(base, `<table role="presentation" width="100%" border="0" cellpadding="0" cellspacing="0">`)
	end := strings.Index(base[start:], "</table>")
	if start < 0 || end < 0 {
		tb.Fatal("newsletter fixture changed shape")
	}
	grid := base[start : start+end+len("</table>")]
	var b strings.Builder
	cut := strings.Index(base, "</body>")
	b.WriteString(base[:cut])
	for b.Len() < size {
		b.WriteString(grid)
	}
	b.WriteString(base[cut:])
	return b.String()
}
