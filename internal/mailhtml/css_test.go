package mailhtml

import (
	"strings"
	"testing"
)

// sanitizeStyle is a port of sanitizeStyleValue (packages/core/src/mail/html/policy.ts).
// These cases are the client's own (policy.test.ts, "sanitizeStyleValue"),
// with the same expected outputs: the two layers must agree string for string,
// so the client's DOMPurify pass sees a style the server already normalized
// and leaves it exactly as it is.
func TestSanitizeStyleMatchesTheClientGrammar(t *testing.T) {
	cases := []struct{ in, want string }{
		// keeps the visual language of email
		{"color: #333; font-size: 14px", "color: #333; font-size: 14px"},
		{"background-color: rgb(240, 240, 240)", "background-color: rgb(240, 240, 240)"},
		{"width: calc(100% - 20px)", "width: calc(100% - 20px)"},
		{"border: 1px solid #ccc; text-align: center", "border: 1px solid #ccc; text-align: center"},
		// drops url() and every other fetching notation
		{"background: url(https://evil.example/p.gif)", ""},
		{"background: url('https://evil.example')", ""},
		{"background: image-set(url(x) 1x)", ""},
		{"color: env(--x)", ""},
		{"width: attr(data-x px)", ""},
		{"color: var(--indirect)", ""},
		// drops legacy execution notations
		{"width: expression(alert(1))", ""},
		{"behavior: url(#default#time2)", ""},
		{"-moz-binding: url(x)", ""},
		// drops escape and comment smuggling
		{`background: \75rl(https://evil.example)`, ""},
		{`background: u\rl(x)`, ""},
		{"background: u/**/rl(x)", ""},
		{"color: red/* url( */", ""},
		// drops overlay and scroll-jack properties
		{"position: fixed; top: 0", ""},
		{"position: absolute", ""},
		{"z-index: 99999", ""},
		{"transform: translateY(-100vh)", ""},
		// drops markup re-entry and control characters
		{`font-family: "</style><script>"`, ""},
		{"color: red<b>", ""},
		{"color: @import", ""},
		{"color: re\x00d", ""},
		// drops unbalanced or unattributed parentheses
		{"width: calc(100% - (20px)", ""},
		{"color: (red)", ""},
		{"width: rgb (1,2,3)", ""},
		// refuses oversized attributes whole
		{"color: red; " + strings.Repeat("a", 5000), ""},
		// keeps what it keeps, and only that
		{"COLOR: Red; position: fixed; margin:0", "color: Red; margin: 0"},
		{"width: 10px !important", "width: 10px !important"},
		{"-webkit-border-radius: 4px; border-radius: 4px", "border-radius: 4px"},
		{"color: rgb(1, 2, calc(3 + 4))", "color: rgb(1, 2, calc(3 + 4))"},
		{";;color:red;;", "color: red"},
		{"color", ""},
		{":red", ""},
	}
	for _, c := range cases {
		if got := sanitizeStyle(c.in); got != c.want {
			t.Errorf("sanitizeStyle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Idempotent, as the client test also requires: the client runs the same
// grammar on the server's output and must get the same string back.
func TestSanitizeStyleIsIdempotent(t *testing.T) {
	for _, in := range []string{
		"color: #333; font-size: 14px; position: fixed",
		"  margin :0 ; padding:  1px 2px  ",
		"background: #fff url(x); color: blue",
	} {
		once := sanitizeStyle(in)
		if twice := sanitizeStyle(once); twice != once {
			t.Errorf("not idempotent: %q -> %q -> %q", in, once, twice)
		}
	}
}

// The cap counts UTF-16 code units like JavaScript's String.length, so both
// layers cut at the same place even for non-ASCII styles.
func TestSanitizeStyleCapCountsLikeJavaScript(t *testing.T) {
	// 2000 "é" are 4000 UTF-8 bytes but 2000 UTF-16 units: under the cap.
	style := "font-family: " + strings.Repeat("é", 2000)
	if sanitizeStyle(style) == "" {
		t.Error("a style under the cap in UTF-16 units was refused")
	}
	if utf16Len("a😀") != 3 {
		t.Errorf("utf16Len counts an astral rune as %d units, want 2", utf16Len("😀"))
	}
}

func TestFilterStylesLeavesStyleFreeMarkupByteIdentical(t *testing.T) {
	in := `<p>a &amp; b</p><img src="https://x/y.png" alt="&#34;q&#34;">`
	if got := filterStyles(in); got != in {
		t.Errorf("filterStyles changed markup without a style attribute:\n in: %q\nout: %q", in, got)
	}
}

func TestFilterStylesRewritesAndDrops(t *testing.T) {
	in := `<td style="position:fixed">a</td><td style="color:red;top:0" width="1">b</td><br style="clear:both"/>`
	want := `<td>a</td><td style="color: red" width="1">b</td><br style="clear: both"/>`
	if got := filterStyles(in); got != want {
		t.Errorf("filterStyles(%q)\n got: %q\nwant: %q", in, got, want)
	}
}
